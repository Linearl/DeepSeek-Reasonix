package remote

// tl2167: the remote connection family previously logged nothing — desktop.log
// had zero hits for EOF / connection lost / auth stop, so a user-reported
// failure could not be traced. These tests pin the supervisor log contract:
// every observable state transition lands in the default slog logger with a
// host field and the failure detail.

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/remote/sshtest"
)

// captureSlog redirects the default logger into a buffer for the test body.
func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	oldDefault := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(oldDefault) })
	return &buf
}

// TestSupervisorLogsInitialDialFailure pins the hard acceptance line: a failed
// first dial (here: connection refused on a closed port) must land in the log
// with the host name and the underlying error — not stop silently.
func TestSupervisorLogsInitialDialFailure(t *testing.T) {
	buf := captureSlog(t)

	host, err := ResolveHost(nil, "tracer@127.0.0.1:1", nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{
		Host:     host,
		HostKeys: managedOnlyPolicy(t, true),
		Auth:     AuthOptions{DisableAgent: true, Password: func() (string, error) { return "x", nil }},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Start(ctx); err == nil {
		t.Fatal("expected the initial dial to a closed port to fail")
	}

	logs := buf.String()
	for _, want := range []string{"initial dial failed", "tracer"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log line missing %q in:\n%s", want, logs)
		}
	}
	if !strings.Contains(logs, "elapsed_ms=") {
		t.Fatalf("log line missing elapsed_ms in:\n%s", logs)
	}
}

// TestSupervisorLogsConnectionLostAndReconnect drives a live sshtest server
// through Connected -> connection lost -> Reconnecting -> Connected and pins
// both the loss line (with a transport error detail) and the reconnect lines.
func TestSupervisorLogsConnectionLostAndReconnect(t *testing.T) {
	buf := captureSlog(t)
	srv := sshtest.Start(t, sshtest.Options{Password: "x"})

	host, err := ResolveHost(nil, "tracer@"+srv.Addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{
		Host:     host,
		HostKeys: managedOnlyPolicy(t, true),
		Auth:     AuthOptions{DisableAgent: true, Password: func() (string, error) { return "x", nil }},
		// Real clock: rely on the actual keepalive to notice the drop quickly.
		Keepalive: KeepalivePolicy{Interval: 50 * time.Millisecond, MaxMisses: 1, Timeout: 200 * time.Millisecond},
		Backoff:   BackoffPolicy{Initial: 10 * time.Millisecond, Max: 50 * time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	reconnected := make(chan struct{}, 1)
	var mu sync.Mutex
	connectedCount := 0
	c.Subscribe(func(ev StatusEvent) {
		mu.Lock()
		if ev.Status == StatusConnected {
			connectedCount++
			if connectedCount == 2 {
				select {
				case reconnected <- struct{}{}:
				default:
				}
			}
		}
		mu.Unlock()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	srv.DropConnections()
	select {
	case <-reconnected:
	case <-time.After(10 * time.Second):
		t.Fatalf("never reconnected")
	}

	logs := buf.String()
	for _, want := range []string{"connection lost", "reconnecting", "connection restored"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log line missing %q in:\n%s", want, logs)
		}
	}
	if !strings.Contains(logs, "session_elapsed_ms=") {
		t.Fatalf("connection-lost line missing session_elapsed_ms in:\n%s", logs)
	}
}

// TestExecPermissionDeniedIsNotAuthFailure is the misclassification duality
// (user steer tl2167): a remote *command* failing with "permission denied"
// travels the exec channel as an ExitError with a non-zero exit code and a
// nil Go error (see Client.Exec), so it can never reach classifyDialError.
// The classifier must therefore only treat genuine ssh-handshake auth text
// as unrecoverable — this pins both sides of that boundary.
func TestExecPermissionDeniedIsNotAuthFailure(t *testing.T) {
	handshakeAuth := errors.New("ssh: handshake failed: ssh: unable to authenticate, attempted methods [none publickey], no supported methods remain (permission denied)")
	if _, ok := classifyDialError(handshakeAuth).(errAuth); !ok {
		t.Fatal("dial-side handshake auth failure must classify as errAuth")
	}
	// Exec-side shape: ExitError surfaces via ExecResult.ExitCode with a nil
	// error, so the classifier never sees it. Pin the nil passthrough plus a
	// transcript-style error that carries the same words outside a handshake.
	execTranscript := errors.New("bash: line 1: /home/yjc121/reasonix/reasonix: Permission denied")
	if _, ok := classifyDialError(execTranscript).(errAuth); ok {
		t.Fatal("exec-side permission denied transcript must not classify as errAuth")
	}
}
