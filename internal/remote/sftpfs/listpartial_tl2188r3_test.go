package sftpfs

// tl2188r3 pins for awaitList: the listing delivery contract. These are pure
// unit tests over a stubbed ReadDirContext op — no server, so they run on
// Windows (unlike the sftpfs server harness, which skips there). The
// round-trip and regression reds live in the desktop module
// (desktop/internal/desktop/remote, sshtest with workdir-relative paths).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// fakeFileInfo is a minimal os.FileInfo for stubbed READDIR results.
type fakeFileInfo struct {
	name string
	size int64
	mode fs.FileMode
}

func (f fakeFileInfo) Name() string       { return f.name }
func (f fakeFileInfo) Size() int64        { return f.size }
func (f fakeFileInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeFileInfo) ModTime() time.Time { return time.Unix(0, 0) }
func (f fakeFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeFileInfo) Sys() any           { return nil }

// cancelSoon simulates the caller giving up (navigation away, deadline) a
// moment after the listing starts: ReadDirContext only observes ctx because
// an external event cancels it while it is blocked waiting for the next
// batch.
func cancelSoon(d time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(d); cancel() }()
	return ctx, cancel
}

func mapFake(infos []os.FileInfo) []Entry {
	return entriesFromInfos("/remote", infos)
}

func fakeInfos(n int) []os.FileInfo {
	infos := make([]os.FileInfo, 0, n)
	for i := range n {
		infos = append(infos, fakeFileInfo{name: fmt.Sprintf("f%04d.txt", i), size: 3, mode: 0o644})
	}
	return infos
}

// TestAwaitListDeliversCompleteOnSuccess: the happy path is unchanged.
func TestAwaitListDeliversCompleteOnSuccess(t *testing.T) {
	entries, err := awaitList(context.Background(), listFlushGrace,
		func() ([]os.FileInfo, error) { return fakeInfos(3), nil }, mapFake)
	if err != nil {
		t.Fatalf("awaitList: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	if entries[0].Path != "/remote/f0000.txt" {
		t.Fatalf("entry path = %q", entries[0].Path)
	}
}

// TestAwaitListDeliversPartialOnCancel pins the tl2188r3 core contract: an
// interrupted listing returns the received prefix wrapped in ErrPartial, not
// a discard. Regression = reverting to "drop entries on any error" (the
// pre-R3 shape) turns this red.
func TestAwaitListDeliversPartialOnCancel(t *testing.T) {
	ctx, cancel := cancelSoon(20 * time.Millisecond)
	defer cancel()

	// The op mimics ReadDirContext: it observes ctx, returns the entries
	// received so far plus the interrupt cause.
	op := func() ([]os.FileInfo, error) {
		<-ctx.Done()
		return fakeInfos(5000), ctx.Err()
	}
	entries, err := awaitList(ctx, listFlushGrace, op, mapFake)
	if !errors.Is(err, ErrPartial) {
		t.Fatalf("err = %v, want ErrPartial — partial entries must not be dropped", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the cancel cause in the chain", err)
	}
	if len(entries) != 5000 {
		t.Fatalf("entries = %d, want the received 5000", len(entries))
	}
}

// TestAwaitListDeliversPartialOnDeadline: same contract for the deadline
// form (slow NAS listing hitting the caller's deadline mid-transfer).
func TestAwaitListDeliversPartialOnDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	op := func() ([]os.FileInfo, error) {
		<-ctx.Done()
		return fakeInfos(7), ctx.Err()
	}
	entries, err := awaitList(ctx, listFlushGrace, op, mapFake)
	if !errors.Is(err, ErrPartial) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want ErrPartial wrapping DeadlineExceeded", err)
	}
	if len(entries) != 7 {
		t.Fatalf("entries = %d, want 7", len(entries))
	}
}

// TestAwaitListReturnsErrorWithoutEntries: a cancel that lands before any
// entry arrived keeps the bare interrupt error (nothing to deliver).
func TestAwaitListReturnsErrorWithoutEntries(t *testing.T) {
	ctx, cancel := cancelSoon(20 * time.Millisecond)
	defer cancel()

	op := func() ([]os.FileInfo, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	entries, err := awaitList(ctx, listFlushGrace, op, mapFake)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries = %d, want 0", len(entries))
	}
	if errors.Is(err, ErrPartial) {
		t.Fatalf("empty prefix must not be marked ErrPartial")
	}
}

// TestAwaitListKeepsConnLostFamilyForHeal pins the heal seam contract: a
// connection-lost failure passes through unwrapped (no ErrPartial) so
// WithSFTP (tl2188r2) retries the op on a fresh handle. Delivering a dead
// session's partial entries would silently end the heal chain.
func TestAwaitListKeepsConnLostFamilyForHeal(t *testing.T) {
	opErr := fmt.Errorf("connection lost: %w", sftp.ErrSSHFxConnectionLost)
	entries, err := awaitList(context.Background(), listFlushGrace,
		func() ([]os.FileInfo, error) { return fakeInfos(9), opErr }, mapFake)
	if len(entries) != 0 {
		t.Fatalf("entries = %d, want 0 (dead session's prefix must not be delivered)", len(entries))
	}
	if !IsConnLost(err) {
		t.Fatalf("err = %v, want the connection-lost family preserved", err)
	}
	if errors.Is(err, ErrPartial) {
		t.Fatalf("conn-lost must not be reclassified as ErrPartial")
	}
}

// TestAwaitListSendWindowEscapeNormalized: the pkg/sftp send-time failure
// shape ("failed to send packet: EOF" wrapping the raw transport error, NO
// sentinel — the exact shape TestListDirSurfacesErrorWhenHealExhausted
// caught landing raw during R3 development) still normalizes into the
// family at this boundary (tl2188r2 返修 contract, now through awaitList).
func TestAwaitListSendWindowEscapeNormalized(t *testing.T) {
	opErr := fmt.Errorf("failed to send packet: %w", io.EOF)
	_, err := awaitList(context.Background(), listFlushGrace,
		func() ([]os.FileInfo, error) { return nil, opErr }, mapFake)
	if !IsConnLost(err) {
		t.Fatalf("err = %v, want send-window escape folded into the family", err)
	}
	if !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want the original error chain preserved", err)
	}
}

// TestAwaitListGraceFallback: a wedged op that never observes ctx must not
// keep List waiting past the caller's own give-up — once ctx is done, the
// flush wait is bounded by the grace and then returns the interrupt error
// (the op goroutine is abandoned, same as the generic run wrapper).
func TestAwaitListGraceFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	blocked := make(chan struct{})
	op := func() ([]os.FileInfo, error) {
		<-blocked // never observes ctx: wedged wire write
		return nil, nil
	}
	go func() { time.Sleep(30 * time.Millisecond); cancel() }() // caller gives up
	start := time.Now()
	entries, err := awaitList(ctx, 20*time.Millisecond, op, mapFake)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled after grace", err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries = %d, want 0", len(entries))
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("awaitList took %v — grace not honored", elapsed)
	}
	close(blocked) // release the abandoned goroutine
}

// TestAwaitListOtherErrorsUnchanged: server status errors (e.g. permission
// denied) keep their exact shape — no ErrPartial, no family folding.
func TestAwaitListOtherErrorsUnchanged(t *testing.T) {
	opErr := os.ErrPermission
	entries, err := awaitList(context.Background(), listFlushGrace,
		func() ([]os.FileInfo, error) { return fakeInfos(2), opErr }, mapFake)
	if !errors.Is(err, os.ErrPermission) || errors.Is(err, ErrPartial) {
		t.Fatalf("err = %v, want permission denied unchanged", err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries = %d, want 0", len(entries))
	}
}

// TestAwaitListFlushWinsRace: when the op completes successfully right
// around the interrupt, a completed full listing is delivered as success —
// the deadline firing after the data landed must not downgrade a complete
// result to ErrPartial.
func TestAwaitListFlushWinsRace(t *testing.T) {
	ctx, cancel := cancelSoon(20 * time.Millisecond)
	defer cancel()

	op := func() ([]os.FileInfo, error) {
		<-ctx.Done()
		return fakeInfos(4), nil // transfer actually completed: err = nil
	}
	entries, err := awaitList(ctx, listFlushGrace, op, mapFake)
	if err != nil {
		t.Fatalf("err = %v, want nil (completed listing stays success)", err)
	}
	if len(entries) != 4 {
		t.Fatalf("entries = %d, want 4", len(entries))
	}
}
