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
	"strings"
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

// packetTyper incrementally parses the SFTP byte stream and reports each
// packet's type byte together with its body (everything after the type byte).
// It never consumes the bytes themselves — only observes them. The body slice
// aliases the typer's buffer and is only valid during the callback.
type packetTyper struct {
	onPacket func(typ byte, body []byte)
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
		t.onPacket(t.buf[4], t.buf[5:4+length])
		t.buf = t.buf[4+length:]
	}
}

// openDirPath extracts the path string of an SSH_FXP_OPENDIR body
// ([id u32][path string]) — ok=false when body is not a well-formed OPENDIR.
func openDirPath(body []byte) (string, bool) {
	if len(body) < 8 {
		return "", false
	}
	n := int(binary.BigEndian.Uint32(body[4:8]))
	if 8+n > len(body) {
		return "", false
	}
	return string(body[8 : 8+n]), true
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
	// tl2188r6 KillSFTPOnOpenDir: close the channel the moment an OPENDIR for
	// the configured path is read off the wire — the NAS production shape
	// (NAS 取证 20261215: a specific set of paths makes the UGREEN
	// sftp-server process die on ANY request touching them — STAT, REALPATH,
	// OPENDIR — while the transport and every other channel stay up). The
	// sftp server never answers; the client sees channel EOF while waiting
	// for the reply header ("read header: EOF"). Own typer (independent
	// buffer) so the observer shim below stays untouched.
	if s.killSFTPOnOpenDir != "" {
		var killed atomic.Bool
		killCh := ch
		want := s.killSFTPOnOpenDir
		ch = &countingChannel{Channel: ch, typer: &packetTyper{onPacket: func(typ byte, body []byte) {
			if typ != FxpOpendir || killed.Load() {
				return
			}
			if got, ok := openDirPath(body); ok && got == want {
				killed.Store(true)
				_ = killCh.Close()
			}
		}}}
	}
	// tl2188r9 KillSFTPOnOpenDirBare: kill only the BARE path form (exact
	// match AND no trailing slash) — the 20261216 NAS shape pinned by the
	// same-window triple (bare OPENDIR dies, trailing-slash OPENDIR on the
	// SAME directory lives, bare dies again 22s apart). The trailing-slash
	// form of the same directory deliberately passes, so the client's
	// equivalent-form fallback can succeed. Per-channel one-shot like
	// KillSFTPOnOpenDir. "" disables.
	if s.killSFTPOnOpenDirBare != "" {
		var killed atomic.Bool
		killCh := ch
		want := s.killSFTPOnOpenDirBare
		ch = &countingChannel{Channel: ch, typer: &packetTyper{onPacket: func(typ byte, body []byte) {
			if typ != FxpOpendir || killed.Load() {
				return
			}
			got, ok := openDirPath(body)
			if ok && got == want && !strings.HasSuffix(got, "/") {
				killed.Store(true)
				_ = killCh.Close()
			}
		}}}
	}
	// tl2188r8 KillSFTPOnOpenDirFirst: kill on each of the first k OPENDIRs
	// seen across ALL channels, then stop — the intermittent-relapse shape
	// (a burst of fresh-session kills right after a restore that then
	// settles). Global counter on the Server because each pager rebuild runs
	// on its own channel; per-channel state would never exhaust the budget.
	if s.killSFTPOnOpenDirFirst > 0 {
		killCh := ch
		ch = &countingChannel{Channel: ch, typer: &packetTyper{onPacket: func(typ byte, _ []byte) {
			if typ != FxpOpendir {
				return
			}
			if s.openDirSeen.Add(1) <= int32(s.killSFTPOnOpenDirFirst) {
				_ = killCh.Close()
			}
		}}}
	}
	// tl2188r8 KillSFTPOnReadDirNth: kill the channel carrying the Nth
	// READDIR across all channels (the continuation-page EOF shape — page 1
	// delivered, page 2's READDIR dies). One-shot: later READDIRs pass so a
	// rebuilt pager can succeed.
	if s.killSFTPOnReadDirNth > 0 {
		killCh := ch
		ch = &countingChannel{Channel: ch, typer: &packetTyper{onPacket: func(typ byte, _ []byte) {
			if typ != FxpReaddir {
				return
			}
			if s.readDirSeen.Add(1) == int32(s.killSFTPOnReadDirNth) {
				_ = killCh.Close()
			}
		}}}
	}
	if observe := s.onSFTPRequestSnapshot(); observe != nil {
		ch = &countingChannel{Channel: ch, typer: &packetTyper{onPacket: func(typ byte, _ []byte) {
			observe(typ)
		}}}
	}
	return ch
}
