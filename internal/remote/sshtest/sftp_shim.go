package sshtest

// SFTP channel shims for tl2188r3 tests: request counting (pins that listing
// issues no Stat requests) and readdir slowing (simulates a slow NAS so the
// extended list deadline and partial delivery are exercised against real
// wire behavior). Test-only.

import (
	"encoding/binary"
	"time"

	"golang.org/x/crypto/ssh"
)

// SFTP packet request types (client → server) the counter tracks.
const (
	fxpLSTAT    = 7
	fxpSTAT     = 17
	fxpREADLINK = 19
)

// countingChannel counts client→server SFTP request packets flowing into the
// server, calling onPacket with each packet's type byte. Bytes pass through
// unmodified; the SFTP wire format (4-byte big-endian length + 1-byte type +
// payload, concatenated) is parsed incrementally.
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

// delayingChannel delays server→client SSH_FXP_NAME replies (the READDIR
// response), simulating a NAS that is slow to produce directory entries
// while every other exchange stays fast (opendir, probe requests). The
// header write is always exactly 5 bytes (4-byte length + 1-byte type —
// pkg/sftp sendPacket writes header and payload separately, packet.go:350).
type delayingChannel struct {
	ssh.Channel
	delay time.Duration
}

func (d *delayingChannel) Write(p []byte) (int, error) {
	if len(p) == 5 && p[4] == fxpNAME {
		time.Sleep(d.delay)
	}
	return d.Channel.Write(p)
}

// fxpName is the SSH_FXP_NAME reply type (readdir entries).
const fxpNAME = 104

// wrapSFTPChannel applies the configured shims to the server-side SFTP
// channel before the sftp server takes it over.
func (s *Server) wrapSFTPChannel(ch ssh.Channel) ssh.Channel {
	if s.slowReaddir > 0 {
		ch = &delayingChannel{Channel: ch, delay: s.slowReaddir}
	}
	if s.onSFTPRequest != nil {
		ch = &countingChannel{Channel: ch, typer: &packetTyper{onPacket: s.onSFTPRequest}}
	}
	return ch
}
