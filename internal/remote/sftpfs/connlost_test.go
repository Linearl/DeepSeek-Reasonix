package sftpfs

// tl2188r2 rework: pkg/sftp's send-time failure shape ("failed to send
// packet: EOF", packet.go:351) escapes the ErrSSHFxConnectionLost family
// because dispatchRequest (conn.go:190-198) delivers the raw write error
// when the packet is sent inside the window between the server closing the
// channel and the client recv loop's broadcastErr. The first op after a
// subsystem kill can land in that window and surface an error no consumer
// could classify — the rework-stable red that TestListDirSurfacesErrorWhenHeal
// Exhausted reproduced deterministically under -count=3. normalizeConnLost
// (applied at the run boundary) folds that shape into the family; these
// tests pin the classification, the preserved original chain, and the
// untouched passthroughs. Pure error-shape tests: no server harness, run on
// every OS.

import (
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/pkg/sftp"
)

func TestNormalizeConnLostClassifiesSendFailure(t *testing.T) {
	cases := []struct {
		name string
		in   error
	}{
		{"header-write-eof", fmt.Errorf("failed to send packet: %w", io.EOF)},
		{"payload-write-eof", fmt.Errorf("failed to send packet payload: %w", io.EOF)},
		{"wrapped-deeper", fmt.Errorf("list dir: %w", fmt.Errorf("failed to send packet: %w", errors.New("use of closed network connection")))},
	}
	for _, c := range cases {
		got := normalizeConnLost(c.in)
		if !IsConnLost(got) {
			t.Fatalf("%s: normalized error not in the connection-lost family: %v", c.name, got)
		}
		if got == c.in {
			t.Fatalf("%s: normalized error must be a family wrap, not the passthrough", c.name)
		}
		if !errors.Is(got, c.in) {
			t.Fatalf("%s: original error chain lost: %v", c.name, got)
		}
	}

	// The header shape must keep the raw cause addressable through the wrap.
	got := normalizeConnLost(fmt.Errorf("failed to send packet: %w", io.EOF))
	if !errors.Is(got, io.EOF) {
		t.Fatalf("raw EOF cause not addressable through the family wrap: %v", got)
	}
}

func TestNormalizeConnLostPassthroughs(t *testing.T) {
	if got := normalizeConnLost(nil); got != nil {
		t.Fatalf("nil must stay nil, got %v", got)
	}

	// Already-family errors pass through untouched (identity, not re-wrap).
	family := fmt.Errorf("%w: %w", sftp.ErrSSHFxConnectionLost, io.EOF)
	if got := normalizeConnLost(family); got != family {
		t.Fatalf("family error must pass through unchanged, got %v", got)
	}
	cached := fmt.Errorf("%w: %w", sftp.ErrSSHFxConnectionLost, fmt.Errorf("failed to send packet: %w", io.EOF))
	if got := normalizeConnLost(cached); got != cached {
		t.Fatalf("double-classified error must pass through unchanged, got %v", got)
	}

	// Unrelated errors are not reclassified.
	other := errors.New("sftp: permission denied")
	if got := normalizeConnLost(other); got != other {
		t.Fatalf("unrelated error must pass through unchanged, got %v", got)
	}
	if IsConnLost(normalizeConnLost(errors.New("file does not exist"))) {
		t.Fatal("unrelated error must not classify as connection-lost")
	}
}
