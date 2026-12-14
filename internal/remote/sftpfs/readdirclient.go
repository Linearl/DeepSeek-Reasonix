package sftpfs

// tl2188r5 S1 (策略面): the UGREEN NAS sftp-server kills the whole session
// 0.2-0.3s into a sustained READDIR burst on a 74K-entry directory (NAS 双路
// 取证定谳 20261214). pkg/sftp v1.13.13 has no public incremental readdir API
// (Client.ReadDirContext = opendir + unbounded READDIR loop; opendir/close are
// private), so the only strategy that stops issuing the killer burst is a
// self-owned minimal readdir wire client over its own SFTP subsystem session:
// OPENDIR once, READDIR paced by the caller (one page = a 1-4 request burst,
// user-paced by the frontend 加载更多), CLOSE on completion. The handle stays
// open across pages, so no prefix is ever re-read (re-list+skip would itself
// re-create the killer burst at depth).
//
// Scope guard (SSOT, 设计原则): this file speaks ONLY the readdir subset of
// SFTPv3 (INIT/OPENDIR/READDIR/CLOSE). Stat/read/write/rename keep flowing
// through the shared pkg/sftp client — two protocol stacks for the same
// operations would be a second source of truth, which is exactly what we are
// not building. Errors classify through the SAME connection-lost family
// (IsConnLost) so the existing heal/storm vocabulary treats a killed pager
// session like any other dead SFTP session.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// SFTPv3 packet types (draft-ietf-secsh-filexfer-02 §4).
const (
	fxpInit    = 1
	fxpVersion = 2
	fxpClose   = 4
	fxpOpenDir = 11
	fxpReadDir = 12
	fxpStatus  = 101
	fxpHandle  = 102
	fxpName    = 104
)

// SFTPv3 status codes (§7).
const (
	fxOK              = 0
	fxEOF             = 1
	fxNoSuchFile      = 2
	fxPermissionDenid = 3
	fxFailure         = 4
)

// SFTPv3 attribute flags (§5). EXTENDED is the high bit in v3.
const (
	attrSize        = 0x00000001
	attrUIDGID      = 0x00000002
	attrPermissions = 0x00000004
	attrACmodTime   = 0x00000008
	attrExtended    = 0x80000000
)

// POSIX mode bits as they travel in SFTPv3 permissions (§5, "perm").
const (
	modeType    = 0xF000
	modeRegular = 0x8000
	modeDir     = 0x4000
	modeSymlink = 0xA000
)

// sftpProtocolVersion is the client-requested protocol version. v3 is the
// lowest common denominator every known server (OpenSSH, UGREEN custom)
// speaks; the attribute encoding below is v3-only by design.
const sftpProtocolVersion = 3

// sftpWireTimeout bounds a single wire round trip. A page burst is 1-4
// requests on a LAN; a server that stalls a readdir reply longer than this
// is wedged and the pager reports connection-lost so the caller can rebuild.
const sftpWireTimeout = 30 * time.Second

// ErrPagerClosed marks operations on an already-closed pager (handle
// released, session torn down). Callers treat it like any other dead handle:
// drop the pager and restart the listing.
var ErrPagerClosed = errors.New("sftpfs: directory pager closed")

// DirPager is a paged directory listing bound to its own SFTP subsystem
// session. One pager lists ONE directory: OPENDIR happens lazily on the
// first Next, READDIR batches arrive paced by each Next call, and the handle
// closes when the listing completes (done) or Close runs. Next calls are
// serialized (a page is a short burst; concurrent Next on one handle has no
// meaning — the second caller waits for the first's page).
type DirPager struct {
	dir string

	mu      sync.Mutex
	pr      io.Reader
	pw      io.WriteCloser
	session *ssh.Session
	handle  string
	open    bool   // remote dir handle acquired
	eof     bool   // server reported EOF (listing complete)
	closed  bool   // Close ran
	nextID  uint32 // wire request id
	// pending holds entries already received from the server but not yet
	// delivered to the caller (a NAME reply can carry more than `max` when
	// max is smaller than the server's batch size — the handle cursor has
	// already advanced, so dropping them would silently lose entries).
	pending []Entry
}

// NewDirPager opens the SFTP subsystem session for a pager (transport only —
// the OPENDIR goes out on the first Next). The returned pager must be closed;
// Close is idempotent.
func NewDirPager(cl *ssh.Client, dir string) (*DirPager, error) {
	session, err := cl.NewSession()
	if err != nil {
		return nil, fmt.Errorf("sftpfs: pager session: %w", err)
	}
	pw, err := session.StdinPipe()
	if err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("sftpfs: pager stdin: %w", err)
	}
	pr, err := session.StdoutPipe()
	if err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("sftpfs: pager stdout: %w", err)
	}
	if err := session.RequestSubsystem("sftp"); err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("sftpfs: pager subsystem: %w", err)
	}
	p := &DirPager{dir: dir, pr: pr, pw: pw, session: session}
	if err := p.handshake(); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

// handshake exchanges INIT/VERSION. A server that cannot agree on v3 is not
// usable for this pager (attribute parsing below is v3-only).
func (p *DirPager) handshake() error {
	if err := p.writePacket([]byte{fxpInit}, binary.BigEndian.AppendUint32(nil, sftpProtocolVersion)); err != nil {
		return err
	}
	typ, payload, err := p.readPacket()
	if err != nil {
		return err
	}
	if typ != fxpVersion {
		return fmt.Errorf("sftpfs: pager init: unexpected packet type %d", typ)
	}
	if len(payload) < 4 {
		return fmt.Errorf("sftpfs: pager init: truncated version reply")
	}
	return nil
}

// Next returns the next page of up to max entries. done=true means the
// listing is complete (server EOF seen); the returned entries are the final
// batch. Errors are classified: transport/session death maps into the
// connection-lost family (IsConnLost), server-side readdir failures (e.g.
// permission denied) come back as plain errors. After an error the pager is
// dead — drop it and restart the listing.
func (p *DirPager) Next(ctx context.Context, max int) ([]Entry, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, true, ErrPagerClosed
	}
	if p.eof {
		out := p.takePending(max)
		return out, true, nil
	}
	if !p.open {
		if err := p.opendir(ctx); err != nil {
			p.markDead()
			return nil, true, err
		}
	}
	out := p.takePending(max)
	for len(out) < max {
		if err := ctx.Err(); err != nil {
			// Caller canceled mid-page: the entries fetched so far are still
			// a valid page tail (same partial semantics as awaitList).
			if len(out) > 0 {
				return out, false, fmt.Errorf("%w: %w", ErrPartial, err)
			}
			return nil, false, err
		}
		n, entries, done, err := p.readdirBatch(ctx, max-len(out))
		if err != nil {
			p.markDead()
			return out, true, err
		}
		out = append(out, entries...)
		if done {
			p.eof = true
			_ = p.closeHandle(ctx)
			// Serve any buffered remainder as the tail of this final page.
			out = append(out, p.takePending(max-len(out))...)
			return out, true, nil
		}
		if n == 0 {
			// Server answered NAME with zero entries and no EOF: treat as EOF
			// to avoid a spin loop on a misbehaving server.
			p.eof = true
			_ = p.closeHandle(ctx)
			return out, true, nil
		}
	}
	return out, false, nil
}

// takePending moves up to max buffered entries to the caller (caller holds
// p.mu).
func (p *DirPager) takePending(max int) []Entry {
	if len(p.pending) == 0 || max <= 0 {
		return nil
	}
	n := min(max, len(p.pending))
	out := p.pending[:n]
	p.pending = p.pending[n:]
	return out
}

// Close releases the remote handle (best effort) and tears the session down.
// Idempotent.
func (p *DirPager) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	if p.open {
		// Best-effort release: a dead transport makes the CLOSE fail — the
		// session teardown below reaps the channel regardless.
		ctx, cancel := context.WithTimeout(context.Background(), sftpWireTimeout)
		_ = p.closeHandle(ctx)
		cancel()
	}
	return p.closeSession()
}

// markDead drops wire state after an error; the session teardown happens in
// Close (the supervisor owns the transport lifetime).
func (p *DirPager) markDead() {
	p.handle = ""
	p.open = false
}

// --- wire layer below: length-framed packets over the subsystem pipes ---

// writePacket frames one payload (type byte + body) and writes it.
func (p *DirPager) writePacket(typ []byte, body []byte) error {
	buf := make([]byte, 0, 5+len(body))
	buf = binary.BigEndian.AppendUint32(buf, uint32(1+len(body)))
	buf = append(buf, typ...)
	buf = append(buf, body...)
	// One deadline for the whole write; the wire is a LAN burst in production
	// (hundreds of bytes), the timeout only catches a wedged transport.
	if t, ok := p.pw.(interface{ SetWriteDeadline(time.Time) bool }); ok {
		_ = t.SetWriteDeadline(time.Now().Add(sftpWireTimeout))
	}
	_, err := p.pw.Write(buf)
	if t, ok := p.pw.(interface{ SetWriteDeadline(time.Time) bool }); ok {
		_ = t.SetWriteDeadline(time.Time{})
	}
	if err != nil {
		return p.connLostf("write: %w", err)
	}
	return nil
}

// readPacket reads one length-framed reply. The deadline covers a full
// packet (header + body); it only catches a wedged transport — the ssh
// session pipes may not forward deadlines, in which case a wedged read
// surfaces when the transport itself is torn down.
func (p *DirPager) readPacket() (byte, []byte, error) {
	rd, _ := p.pr.(interface{ SetReadDeadline(time.Time) bool })
	if rd != nil {
		_ = rd.SetReadDeadline(time.Now().Add(sftpWireTimeout))
	}
	var head [4]byte
	if _, err := io.ReadFull(p.pr, head[:]); err != nil {
		p.clearReadDeadline(rd)
		return 0, nil, p.connLostf("read header: %w", err)
	}
	n := binary.BigEndian.Uint32(head[:])
	if n < 1 || n > 1<<24 {
		p.clearReadDeadline(rd)
		return 0, nil, p.connLostf("packet size %d out of range", n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(p.pr, body); err != nil {
		p.clearReadDeadline(rd)
		return 0, nil, p.connLostf("read body: %w", err)
	}
	p.clearReadDeadline(rd)
	return body[0], body[1:], nil
}

func (p *DirPager) clearReadDeadline(rd interface{ SetReadDeadline(time.Time) bool }) {
	if rd != nil {
		_ = rd.SetReadDeadline(time.Time{})
	}
}

func (p *DirPager) connLostf(format string, args ...any) error {
	return fmt.Errorf("%w: %w", sftp.ErrSSHFxConnectionLost, fmt.Errorf(format, args...))
}

// nextReqID reserves a wire request id (caller holds p.mu).
func (p *DirPager) nextReqID() uint32 {
	p.nextID++
	return p.nextID
}

// roundTrip performs one request→reply exchange honoring ctx. Cancel mid-round-trip
// abandons the exchange (the late reply keeps draining in the background) — the
// caller must treat the pager as dead after a canceled round trip because the
// stale reply would corrupt the next exchange's id matching (same abandon
// posture as the generic run() wrapper, which pkg/sftp backs with its
// in-flight map and we back with pager death).
func (p *DirPager) roundTrip(ctx context.Context, send func() error, recv func() (byte, []byte, error)) (byte, []byte, error) {
	type result struct {
		typ byte
		b   []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		if err := send(); err != nil {
			ch <- result{err: err}
			return
		}
		t, payload, rerr := recv()
		ch <- result{typ: t, b: payload, err: rerr}
	}()
	select {
	case r := <-ch:
		return r.typ, r.b, r.err
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

// opendir sends OPENDIR and stores the handle.
func (p *DirPager) opendir(ctx context.Context) error {
	id := p.nextReqID()
	body := binary.BigEndian.AppendUint32(nil, id)
	body = appendSSHString(body, p.dir)
	typ, payload, err := p.roundTrip(ctx,
		func() error { return p.writePacket([]byte{fxpOpenDir}, body) },
		p.readPacket,
	)
	if err != nil {
		return err
	}
	switch typ {
	case fxpHandle:
		gotID, rest, derr := readUint32(payload)
		if derr != nil {
			return fmt.Errorf("sftpfs: opendir reply: %w", derr)
		}
		if gotID != id {
			return fmt.Errorf("sftpfs: opendir reply id mismatch")
		}
		h, _, herr := readSSHString(rest)
		if herr != nil {
			return fmt.Errorf("sftpfs: opendir handle: %w", herr)
		}
		p.handle = string(h)
		p.open = true
		return nil
	case fxpStatus:
		return p.statusError("opendir", id, payload)
	default:
		return fmt.Errorf("sftpfs: opendir: unexpected packet type %d", typ)
	}
}

// readdirBatch sends one READDIR and parses the NAME reply. Entries beyond
// the caller's `want` are buffered in p.pending (the handle cursor has
// already advanced past them). done=true when the server reported EOF (no
// more entries).
func (p *DirPager) readdirBatch(ctx context.Context, want int) (int, []Entry, bool, error) {
	id := p.nextReqID()
	body := binary.BigEndian.AppendUint32(nil, id)
	body = appendSSHString(body, p.handle)
	typ, payload, err := p.roundTrip(ctx,
		func() error { return p.writePacket([]byte{fxpReadDir}, body) },
		p.readPacket,
	)
	if err != nil {
		return 0, nil, false, err
	}
	switch typ {
	case fxpName:
		gotID, rest, rerr := readUint32(payload)
		if rerr != nil {
			return 0, nil, false, fmt.Errorf("sftpfs: readdir reply: %w", rerr)
		}
		if gotID != id {
			return 0, nil, false, fmt.Errorf("sftpfs: readdir reply id mismatch")
		}
		count, rest, rerr := readUint32(rest)
		if rerr != nil {
			return 0, nil, false, fmt.Errorf("sftpfs: readdir count: %w", rerr)
		}
		var out []Entry
		// name/attrs/err are loop-external on purpose: a `:=` inside the body
		// would SHADOW rest (new scope per iteration) and re-parse entry #1
		// count times (caught by TestDirPagerPagesMatchFullListing — all
		// entries came back as the first name).
		var (
			name  []byte
			attrs wireAttrs
			derr  error
		)
		for i := uint32(0); i < count; i++ {
			name, rest, derr = readSSHString(rest)
			if derr != nil {
				return len(out), out, false, fmt.Errorf("sftpfs: readdir name: %w", derr)
			}
			// longname: informational (ls -l style), discarded — attrs carry
			// everything (same posture as ReadDirContext).
			_, rest, derr = readSSHString(rest)
			if derr != nil {
				return len(out), out, false, fmt.Errorf("sftpfs: readdir longname: %w", derr)
			}
			attrs, rest, derr = readAttrs(rest)
			if derr != nil {
				return len(out), out, false, fmt.Errorf("sftpfs: readdir attrs: %w", derr)
			}
			base := path.Base(string(name))
			if base == "." || base == ".." {
				continue
			}
			e := Entry{
				Name:    base,
				Path:    path.Join(p.dir, base),
				Size:    attrs.size,
				Mode:    attrs.mode,
				ModTime: attrs.modTime,
				IsDir:   attrs.mode&fs.ModeDir != 0,
				Symlink: attrs.mode&fs.ModeSymlink != 0,
			}
			if len(out) < want {
				out = append(out, e)
			} else {
				p.pending = append(p.pending, e)
			}
		}
		return len(out), out, false, nil
	case fxpStatus:
		done, err := p.statusDone("readdir", id, payload)
		return 0, nil, done, err
	default:
		return 0, nil, false, fmt.Errorf("sftpfs: readdir: unexpected packet type %d", typ)
	}
}

// closeHandle sends CLOSE for the stored handle (caller holds p.mu). Best
// effort: on a dead session the session teardown in Close cleans up anyway.
func (p *DirPager) closeHandle(ctx context.Context) error {
	if !p.open {
		return nil
	}
	id := p.nextReqID()
	body := binary.BigEndian.AppendUint32(nil, id)
	body = appendSSHString(body, p.handle)
	p.handle = ""
	p.open = false
	typ, payload, err := p.roundTrip(ctx,
		func() error { return p.writePacket([]byte{fxpClose}, body) },
		p.readPacket,
	)
	if err != nil {
		return err
	}
	if typ == fxpStatus {
		_, err := p.statusDone("close", id, payload)
		return err
	}
	return fmt.Errorf("sftpfs: close: unexpected packet type %d", typ)
}

// statusError parses a STATUS reply into a non-nil error.
func (p *DirPager) statusError(op string, id uint32, payload []byte) error {
	gotID, rest, derr := readUint32(payload)
	if derr != nil {
		return fmt.Errorf("sftpfs: %s status: %w", op, derr)
	}
	if gotID != id {
		return fmt.Errorf("sftpfs: %s status id mismatch", op)
	}
	code, rest, derr := readUint32(rest)
	if derr != nil {
		return fmt.Errorf("sftpfs: %s status code: %w", op, derr)
	}
	msg, _, _ := readSSHString(rest)
	switch code {
	case fxNoSuchFile:
		return fmt.Errorf("sftpfs: %s: no such file: %s", op, p.dir)
	case fxPermissionDenid:
		return fmt.Errorf("sftpfs: %s: permission denied: %s", op, p.dir)
	default:
		if len(msg) > 0 {
			return fmt.Errorf("sftpfs: %s: server status %d: %s", op, code, string(msg))
		}
		return fmt.Errorf("sftpfs: %s: server status %d", op, code)
	}
}

// statusDone parses a STATUS reply into (done=true, nil) on EOF/OK — the
// "listing finished" signal — and (false, err) on real failures.
func (p *DirPager) statusDone(op string, id uint32, payload []byte) (bool, error) {
	gotID, rest, derr := readUint32(payload)
	if derr != nil {
		return false, fmt.Errorf("sftpfs: %s status: %w", op, derr)
	}
	if gotID != id {
		return false, fmt.Errorf("sftpfs: %s status id mismatch", op)
	}
	code, _, derr := readUint32(rest)
	if derr != nil {
		return false, fmt.Errorf("sftpfs: %s status code: %w", op, derr)
	}
	switch code {
	case fxEOF, fxOK:
		return true, nil
	default:
		return false, p.statusError(op, id, payload)
	}
}

// closeSession tears the SSH session down (final step of Close; caller holds
// p.mu).
func (p *DirPager) closeSession() error {
	_ = p.pw.Close()
	if p.session != nil {
		return p.session.Close()
	}
	return nil
}

// --- attribute / string decoding (SFTPv3, §5) ---

type wireAttrs struct {
	size    int64
	mode    fs.FileMode
	modTime int64 // unix seconds
}

func readAttrs(b []byte) (wireAttrs, []byte, error) {
	var a wireAttrs
	flags, rest, err := readUint32(b)
	if err != nil {
		return a, nil, err
	}
	if flags&attrSize != 0 {
		if len(rest) < 8 {
			return a, nil, io.ErrUnexpectedEOF
		}
		a.size = int64(binary.BigEndian.Uint64(rest))
		rest = rest[8:]
	}
	if flags&attrUIDGID != 0 {
		if len(rest) < 8 {
			return a, nil, io.ErrUnexpectedEOF
		}
		rest = rest[8:] // uid + gid: not consumed by Entry
	}
	if flags&attrPermissions != 0 {
		if len(rest) < 4 {
			return a, nil, io.ErrUnexpectedEOF
		}
		a.mode = modeFromFilePermissions(binary.BigEndian.Uint32(rest))
		rest = rest[4:]
	}
	if flags&attrACmodTime != 0 {
		if len(rest) < 8 {
			return a, nil, io.ErrUnexpectedEOF
		}
		atime := binary.BigEndian.Uint32(rest)
		mtime := binary.BigEndian.Uint32(rest[4:])
		rest = rest[8:]
		_ = atime
		a.modTime = int64(mtime)
	}
	if flags&attrExtended != 0 {
		count, rest2, err := readUint32(rest)
		if err != nil {
			return a, nil, err
		}
		for i := uint32(0); i < count; i++ {
			var s []byte
			s, rest2, err = readSSHString(rest2)
			if err != nil {
				return a, nil, err
			}
			_ = s
			s, rest2, err = readSSHString(rest2)
			if err != nil {
				return a, nil, err
			}
			_ = s
		}
		rest = rest2
	}
	return a, rest, nil
}

// modeFromFilePermissions converts SFTPv3 permission bits to os.FileMode
// (same mapping shape as pkg/sftp stat.go toFileMode: perm bits pass through,
// type bits map to the corresponding Mode* flags).
func modeFromFilePermissions(perm uint32) fs.FileMode {
	fm := fs.FileMode(perm & 0777)
	switch perm & modeType {
	case modeDir:
		fm |= fs.ModeDir
	case modeSymlink:
		fm |= fs.ModeSymlink
	case 0x2000: // character device
		fm |= fs.ModeDevice | fs.ModeCharDevice
	case 0x6000: // block device
		fm |= fs.ModeDevice
	case 0x1000: // named pipe
		fm |= fs.ModeNamedPipe
	case 0xC000: // socket
		fm |= fs.ModeSocket
	case modeRegular:
		// nothing to add
	}
	if perm&0o4000 != 0 {
		fm |= fs.ModeSetuid
	}
	if perm&0o2000 != 0 {
		fm |= fs.ModeSetgid
	}
	if perm&0o1000 != 0 {
		fm |= fs.ModeSticky
	}
	return fm
}

func appendSSHString(b []byte, s string) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(s)))
	return append(b, s...)
}

func readSSHString(b []byte) ([]byte, []byte, error) {
	if len(b) < 4 {
		return nil, nil, io.ErrUnexpectedEOF
	}
	n := binary.BigEndian.Uint32(b)
	if uint64(len(b)) < 4+uint64(n) {
		return nil, nil, io.ErrUnexpectedEOF
	}
	return b[4 : 4+n], b[4+n:], nil
}

func readUint32(b []byte) (uint32, []byte, error) {
	if len(b) < 4 {
		return 0, nil, io.ErrUnexpectedEOF
	}
	return binary.BigEndian.Uint32(b), b[4:], nil
}
