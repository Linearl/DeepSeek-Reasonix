package sshtest

// SFTP channel shims for tl2188r3 tests: request counting (pins that listing
// issues no Stat requests) and readdir slowing (simulates a slow NAS so the
// extended list deadline and partial delivery are exercised against real
// wire behavior). Test-only.
//
// Wire facts these shims rely on (pkg/sftp v1.13.13 packet.go): every packet
// travels as one 4-byte big-endian length, then the 1-byte type, then the
// rest; the server writes each reply as TWO channel writes — the header
// ([length][type][id...] — size varies by reply kind, type always at byte
// offset 4) followed by the payload write (sendPacket, packet.go:350-358).

import (
	"encoding/binary"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

// SFTP packet type bytes (v3 numbering) — exported so request-counting test
// assertions reference one source of truth next to the shims.
const (
	FxpInit     = 1
	FxpClose    = 4
	FxpLstat    = 7
	FxpOpendir  = 11
	FxpReaddir  = 12
	FxpStat     = 17
	FxpReadlink = 19
	FxpName     = 104
)

// countingChannel counts client→server SFTP request packets flowing into the
// server, calling onPacket with each packet's type byte. Bytes pass through
// unmodified; the SFTP byte stream (concatenated length-prefixed packets) is
// parsed incrementally.
type countingChannel struct {
	ssh.Channel
	typer *packetTyper
}

func (c *countingChannel) Read(p []byte) (int, error) {
	n, err := c.Channel.Read(p)
	if n > 0 {
		c.typer.feed(p[:n])
	}
	return n, err
}

// packetTyper incrementally parses the SFTP byte stream and reports packet
// type bytes. It never consumes the bytes themselves — only observes them.
type packetTyper struct {
	onPacket func(typ byte)
	buf      []byte
}

func (t *packetTyper) feed(p []byte) {
	if t.onPacket == nil {
		return
	}
	t.buf = append(t.buf, p...)
	for {
		if len(t.buf) < 5 {
			return
		}
		length := int(binary.BigEndian.Uint32(t.buf[:4]))
		if length < 1 || 4+length > len(t.buf) {
			return // wait for the rest of the packet
		}
		t.onPacket(t.buf[4])
		t.buf = t.buf[4+length:]
	}
}

// delayingChannel delays server→client SSH_FXP_NAME replies (readdir
// entries), simulating a NAS that is slow to produce directory entries while
// every other exchange stays fast (init, opendir, probes). The reply header
// write carries the type at byte offset 4 (sendPacket writes header then
// payload as two writes; header size varies — NAME headers are 13 bytes
// [len][type][id][count]); the pending flag pairs the delayed header with
// its payload write so payload bytes are never sniffed as headers.
type delayingChannel struct {
	ssh.Channel
	delay   time.Duration
	pending bool // next Write is the payload of the just-delayed NAME header
}

func (d *delayingChannel) Write(p []byte) (int, error) {
	if d.pending {
		d.pending = false
	} else if len(p) >= 5 && p[4] == FxpName {
		time.Sleep(d.delay)
		d.pending = true
	}
	return d.Channel.Write(p)
}

// wrapSFTPChannel applies the configured shims to the server-side SFTP
// channel before the sftp server takes it over.
func (s *Server) wrapSFTPChannel(ch ssh.Channel) ssh.Channel {
	if s.slowReaddir > 0 {
		ch = &delayingChannel{Channel: ch, delay: s.slowReaddir}
	}
	// tl2188r6 KillSFTPOnFirstReaddir: close the channel the moment the
	// first READDIR request is read off the wire. The sftp server never
	// answers it; the client sees the channel EOF while waiting for the
	// reply header — the production "read header: EOF" shape. Own typer
	// (independent buffer) so the observer shim below stays untouched.
	if s.killSFTPOnFirstReaddir {
		var killed atomic.Bool
		killCh := ch
		ch = &countingChannel{Channel: ch, typer: &packetTyper{onPacket: func(typ byte) {
			if typ == FxpReaddir && killed.CompareAndSwap(false, true) {
				_ = killCh.Close()
			}
		}}}
	}
	if s.onSFTPRequest != nil {
		ch = &countingChannel{Channel: ch, typer: &packetTyper{onPacket: s.onSFTPRequest}}
	}
	return ch
}
