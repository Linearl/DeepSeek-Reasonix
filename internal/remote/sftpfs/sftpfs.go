// Package sftpfs is the SFTP file layer for the remote module: directory
// listing, stat, capped reads with text/binary detection, atomic writes, and
// the usual mkdir/rename/remove. It quarantines the github.com/pkg/sftp
// dependency — no other Reasonix package imports it directly. One *FS is shared
// per SSH connection; the underlying pkg/sftp client is safe for concurrent
// use.
package sftpfs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// IsConnLost reports whether err belongs to the pkg/sftp connection-lost
// family. When the SFTP session channel dies — the server killed the sftp
// subsystem, or the transport underneath dropped — pkg/sftp's recv loop
// broadcasts this error once and then fails every later request instantly
// with the same wrapped value (tl2188 production shape: "connection lost:
// EOF" at elapsed_ms=0). Callers use it to decide that the connection must
// be rebuilt and the operation retried on a fresh session, rather than
// surfacing the stale-session error to the user.
//
// Send-time failures are normalized into this family by normalizeConnLost
// (applied at the run boundary), so every error an op returns classifies
// through this predicate.
func IsConnLost(err error) bool {
	return err != nil && errors.Is(err, sftp.ErrSSHFxConnectionLost)
}

// sendPacketFailureMark matches pkg/sftp's send-time failure wrappers
// (packet.go: "failed to send packet: %w" / "failed to send packet payload:
// %w"). These wrap the raw channel-write error WITHOUT the
// ErrSSHFxConnectionLost sentinel.
const sendPacketFailureMark = "failed to send packet"

// normalizeConnLost folds pkg/sftp send-time failures into the
// connection-lost family while preserving the original error chain.
//
// Mechanism (pkg/sftp v1.13.13 conn.go dispatchRequest): a request first
// registers in-flight via putChannel (which returns the cached family error
// only after the recv loop's broadcastErr ran), then writes the packet to
// the SSH channel. In the window between the server closing the channel and
// the client recv loop broadcasting — sub-millisecond, but the first request
// after a subsystem kill can land in it when the recv goroutine is scheduled
// late — the write fails and the RAW error ("failed to send packet: EOF",
// packet.go:351) is delivered, escaping the family classification. Every
// cause of a send failure is a broken channel or transport, so both mean the
// connection must be rebuilt: classify as the family (tl2188r2: the heal
// path and the tl2167 failure-log vocabulary then treat the first-op-after-
// kill form exactly like the cached form instead of surfacing a bare
// "failed to send packet: EOF" that no consumer could act on).
func normalizeConnLost(err error) error {
	if err == nil || IsConnLost(err) {
		return err
	}
	if strings.Contains(err.Error(), sendPacketFailureMark) {
		return fmt.Errorf("%w: %w", sftp.ErrSSHFxConnectionLost, err)
	}
	return err
}

// ErrPartial marks a directory listing that is a received prefix of the
// directory, not the complete listing: the transfer was interrupted (caller
// canceled, deadline fired) after some entries had already arrived. Callers
// that can render a partial listing should prefer the returned entries and
// treat this error as advisory (tl2188r3: a 74K-entry NAS listing that is
// canceled or times out still delivers the thousands of entries already paid
// for, instead of dropping them for an error card). Errors.Is also matches
// the interrupt cause (context.Canceled / context.DeadlineExceeded).
var ErrPartial = errors.New("sftpfs: partial directory listing")

// listFlushGrace bounds how long List waits for the in-flight ReadDirContext
// goroutine to flush the entries it already collected once the caller's ctx
// is done. ReadDirContext observes ctx between every batch (pkg/sftp
// conn.go sendPacket selects on ctx.Done), so it normally returns within
// microseconds of cancellation; the grace only covers the pathological case
// of a wire write wedged on a frozen transport (dispatchRequest's write has
// no ctx). Past the grace, List falls back to the abandon-on-cancel
// semantics the generic run wrapper has.
const listFlushGrace = 5 * time.Second

// FS wraps an SFTP client bound to one SSH connection.
type FS struct {
	client *sftp.Client
}

// Entry is one directory entry.
type Entry struct {
	Name    string
	Path    string
	Size    int64
	Mode    fs.FileMode
	ModTime int64 // unix seconds
	IsDir   bool
	Symlink bool
}

// New opens an SFTP session over an established SSH client.
func New(cl *ssh.Client) (*FS, error) {
	// Pipeline writes so high-RTT links overlap packet acknowledgements while
	// preserving per-file offsets.
	c, err := sftp.NewClient(cl, sftp.UseConcurrentWrites(true))
	if err != nil {
		return nil, err
	}
	return &FS{client: c}, nil
}

// Close tears down the SFTP session (not the SSH connection).
func (f *FS) Close() error {
	if f == nil || f.client == nil {
		return nil
	}
	return f.client.Close()
}

// run executes op in a goroutine and honors ctx cancellation. pkg/sftp has no
// context-aware API; on cancellation we abandon (not abort) the in-flight op —
// it completes in the background and its result is discarded.
func run[T any](ctx context.Context, op func() (T, error)) (T, error) {
	type result struct {
		val T
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := op()
		ch <- result{v, err}
	}()
	select {
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	case r := <-ch:
		return r.val, normalizeConnLost(r.err)
	}
}

// List returns dir entries. "~" and "~/..." resolve from the SFTP session's
// canonical starting directory because the protocol does not expand tildes.
//
// tl2188r2: the listing runs through pkg/sftp's context-aware ReadDir, so a
// canceled caller (frontend navigation away, tab close) aborts the server-side
// readdir loop and frees the remote handle instead of leaving the transfer
// running to completion in the background. Large directories were the shape
// in production where the NAS killed the SFTP subsystem mid-transfer
// (tl2188); honoring cancellation shortens the exposure window but does not
// change the failure handling (WithSFTP heals it either way).
//
// tl2188r3 (Fast+Resilient, mapped from WinSCP SftpFileSystem.cpp:626-824):
//   - Symlink entries are no longer Stat'ed serially. Every READDIR reply
//     already carries full attrs (lstat semantics: a symlink entry describes
//     the link itself — IsDir=false, Size=link target length); the per-entry
//     serial Stat was one extra round trip per symlink on exactly the huge
//     NAS listings that already run thousands of READDIR round trips. The
//     dir-ness of a symlink resolves lazily at the moment it is actually
//     needed (entering the directory resolves the link via RealPath; reads
//     follow it). This is the ResolveSymlinks=false posture WinSCP offers as
//     a preference (SessionData.cpp:258) — tree consumers that need an
//     expander for links act on the Symlink flag instead of IsDir.
//   - An interrupted listing is no longer discarded: see awaitList and
//     ErrPartial.
func (f *FS) List(ctx context.Context, dir string) ([]Entry, error) {
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		home, err := run(ctx, func() (string, error) { return f.client.RealPath(".") })
		if err != nil {
			return nil, err
		}
		dir = path.Join(home, strings.TrimPrefix(strings.TrimPrefix(dir, "~"), "/"))
	}
	return awaitList(ctx, listFlushGrace, func() ([]os.FileInfo, error) {
		return f.client.ReadDirContext(ctx, dir)
	}, func(infos []os.FileInfo) []Entry {
		return entriesFromInfos(dir, infos)
	})
}

// entriesFromInfos maps READDIR results to Entries using only the attrs the
// protocol already delivered — zero extra requests (tl2188r3 removed the
// per-symlink serial Stat here; the regression guard is TestListIssuesNoStatRequests).
func entriesFromInfos(dir string, infos []os.FileInfo) []Entry {
	out := make([]Entry, 0, len(infos))
	for _, fi := range infos {
		out = append(out, Entry{
			Name:    fi.Name(),
			Path:    path.Join(dir, fi.Name()),
			Size:    fi.Size(),
			Mode:    fi.Mode(),
			ModTime: fi.ModTime().Unix(),
			IsDir:   fi.IsDir(),
			Symlink: fi.Mode()&fs.ModeSymlink != 0,
		})
	}
	return out
}

// awaitList runs op (one pkg/sftp ReadDirContext) and delivers whatever it
// collected — including when the caller's ctx is done before op returns.
//
// The generic run wrapper abandons the op on ctx.Done and returns zero,
// racing the op's own completion: even though ReadDirContext observes ctx
// between every batch and returns promptly WITH the entries received so far
// (client.go ReadDirContext accumulates into entries and breaks on
// sendPacket's ctx.Err), the select in run throws them away. A 74K-entry
// NAS listing canceled at 95% would deliver nothing (tl2188r3 fix 3: return
// the received prefix + ErrPartial instead).
//
// Classification of the op error:
//   - nil: complete listing, delivered as success.
//   - connection-lost family: returned unwrapped (entries dropped) — the
//     WithSFTP heal seam (tl2188r2) must see the family unchanged to retry
//     the op on a fresh handle; a dead session's partial entries are
//     worthless because the retry re-lists from scratch.
//   - ctx interrupt (canceled/deadline): with entries → (entries, ErrPartial
//     wrapping the cause); without entries → (nil, cause) unchanged.
//   - anything else (server status errors like permission denied): returned
//     unchanged, entries dropped — only interrupt-class errors may deliver a
//     prefix.
func awaitList(ctx context.Context, grace time.Duration, op func() ([]os.FileInfo, error), mapInfos func([]os.FileInfo) []Entry) ([]Entry, error) {
	type result struct {
		infos []os.FileInfo
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		infos, err := op()
		ch <- result{infos, err}
	}()
	var r result
	select {
	case r = <-ch:
	case <-ctx.Done():
		// Keep waiting for the flush instead of discarding; bounded by grace.
		select {
		case r = <-ch:
		case <-time.After(grace):
			return nil, ctx.Err()
		}
	}
	// Normalize BEFORE classifying: the send-window escape ("failed to send
	// packet: EOF", tl2188r2 返修) must fold into the connection-lost family
	// at this boundary exactly like run() does — the R2 pin
	// TestListDirSurfacesErrorWhenHealExhausted catches it landing raw in the
	// default branch below.
	r.err = normalizeConnLost(r.err)
	out := mapInfos(r.infos)
	switch {
	case r.err == nil:
		return out, nil
	case IsConnLost(r.err):
		return nil, r.err
	case errors.Is(r.err, context.Canceled) || errors.Is(r.err, context.DeadlineExceeded):
		if len(out) > 0 {
			return out, fmt.Errorf("%w: %w", ErrPartial, r.err)
		}
		return nil, r.err
	default:
		return nil, r.err
	}
}

// Stat returns metadata for a single path (following symlinks).
func (f *FS) Stat(ctx context.Context, p string) (Entry, error) {
	return run(ctx, func() (Entry, error) {
		fi, err := f.client.Stat(p)
		if err != nil {
			return Entry{}, err
		}
		return Entry{
			Name:    path.Base(p),
			Path:    p,
			Size:    fi.Size(),
			Mode:    fi.Mode(),
			ModTime: fi.ModTime().Unix(),
			IsDir:   fi.IsDir(),
		}, nil
	})
}

// ReadFile reads up to maxSize bytes (0 => DefaultReadCap). It reports
// truncated=true when the file exceeds the cap, and returns the detected Kind.
func (f *FS) ReadFile(ctx context.Context, p string, maxSize int64) (data []byte, truncated bool, kind Kind, err error) {
	if maxSize <= 0 {
		maxSize = DefaultReadCap
	}
	type res struct {
		data      []byte
		truncated bool
		kind      Kind
	}
	r, err := run(ctx, func() (res, error) {
		fh, oerr := f.client.Open(p)
		if oerr != nil {
			return res{}, oerr
		}
		defer fh.Close()
		// Read one extra byte to detect truncation.
		buf, rerr := io.ReadAll(io.LimitReader(fh, maxSize+1))
		if rerr != nil {
			return res{}, rerr
		}
		out := res{}
		if int64(len(buf)) > maxSize {
			out.truncated = true
			buf = buf[:maxSize]
		}
		out.data = buf
		out.kind = DetectKind(buf)
		return out, nil
	})
	if err != nil {
		return nil, false, KindBinary, err
	}
	return r.data, r.truncated, r.kind, nil
}

// Download streams the entire remote file p to w with no size cap. Use this for
// `fs get`-style whole-file transfers; ReadFile is the capped preview path and
// must not be used to download files (it silently truncates at DefaultReadCap).
// Returns the number of bytes copied.
func (f *FS) Download(ctx context.Context, p string, w io.Writer) (int64, error) {
	return run(ctx, func() (int64, error) {
		fh, oerr := f.client.Open(p)
		if oerr != nil {
			return 0, oerr
		}
		defer fh.Close()
		return io.Copy(w, fh)
	})
}

// WriteFileAtomic writes data to p via a temp file in the same directory
// followed by a rename, so a concurrent reader never sees a partial file.
func (f *FS) WriteFileAtomic(ctx context.Context, p string, data []byte, perm fs.FileMode) error {
	_, err := f.writeFileAtomic(ctx, p, bytes.NewReader(data), perm)
	return err
}

// UploadAtomic streams r into a same-directory temporary file and publishes it
// with the same atomic-write contract as WriteFileAtomic.
func (f *FS) UploadAtomic(ctx context.Context, p string, r io.Reader, perm fs.FileMode) (int64, error) {
	return f.writeFileAtomic(ctx, p, r, perm)
}

func (f *FS) writeFileAtomic(ctx context.Context, p string, r io.Reader, perm fs.FileMode) (int64, error) {
	return run(ctx, func() (int64, error) {
		dir := path.Dir(p)
		tmp := path.Join(dir, "."+path.Base(p)+".reasonix-tmp-"+randSuffix())
		fh, oerr := f.client.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
		if oerr != nil {
			return 0, oerr
		}
		// Explicitly request the client's bounded packet concurrency even when
		// the reader cannot report its total size.
		n, werr := fh.ReadFromWithConcurrency(r, 0)
		if werr != nil {
			_ = fh.Close()
			_ = f.client.Remove(tmp)
			return n, werr
		}
		if cerr := fh.Close(); cerr != nil {
			_ = f.client.Remove(tmp)
			return n, cerr
		}
		if perm != 0 {
			if cerr := f.client.Chmod(tmp, perm); cerr != nil {
				_ = f.client.Remove(tmp)
				return n, cerr
			}
		}
		if rerr := f.rename(tmp, p); rerr != nil {
			_ = f.client.Remove(tmp)
			return n, rerr
		}
		return n, nil
	})
}

// rename prefers the POSIX atomic rename extension, falling back to
// remove-then-rename when the destination exists on a server without it.
func (f *FS) rename(oldPath, newPath string) error {
	if err := f.client.PosixRename(oldPath, newPath); err == nil {
		return nil
	}
	if err := f.client.Rename(oldPath, newPath); err == nil {
		return nil
	}
	// Destination may already exist on a plain-SFTP server: remove and retry.
	if _, serr := f.client.Stat(newPath); serr == nil {
		if rerr := f.client.Remove(newPath); rerr != nil {
			return rerr
		}
	}
	return f.client.Rename(oldPath, newPath)
}

// MkdirAll creates p and any missing parents.
func (f *FS) MkdirAll(ctx context.Context, p string) error {
	_, err := run(ctx, func() (struct{}, error) {
		return struct{}{}, f.client.MkdirAll(p)
	})
	return err
}

// MkdirExclusive creates exactly p and fails when it already exists. It is the
// atomic primitive used by cross-client remote bootstrap locks.
func (f *FS) MkdirExclusive(ctx context.Context, p string) error {
	_, err := run(ctx, func() (struct{}, error) {
		return struct{}{}, f.client.Mkdir(p)
	})
	return err
}

// Rename moves oldPath to newPath.
func (f *FS) Rename(ctx context.Context, oldPath, newPath string) error {
	_, err := run(ctx, func() (struct{}, error) {
		return struct{}{}, f.rename(oldPath, newPath)
	})
	return err
}

// Remove deletes a file or (recursively) a directory.
func (f *FS) Remove(ctx context.Context, p string, recursive bool) error {
	_, err := run(ctx, func() (struct{}, error) {
		fi, serr := f.client.Stat(p)
		if serr != nil {
			return struct{}{}, serr
		}
		if fi.IsDir() {
			if recursive {
				return struct{}{}, f.client.RemoveAll(p)
			}
			return struct{}{}, f.client.RemoveDirectory(p)
		}
		return struct{}{}, f.client.Remove(p)
	})
	return err
}

// RealPath resolves ~, relative, and symlinked paths to an absolute path on
// the remote host.
func (f *FS) RealPath(ctx context.Context, p string) (string, error) {
	return run(ctx, func() (string, error) {
		if p == "~" || strings.HasPrefix(p, "~/") {
			home, herr := f.client.Getwd() // sftp opens at the login home
			if herr == nil {
				p = path.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
			}
		}
		rp, err := f.client.RealPath(p)
		if err != nil {
			return "", err
		}
		return rp, nil
	})
}

func randSuffix() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
