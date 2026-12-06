package session

import (
	"errors"
	"log/slog"
	"time"

	"reasonix/internal/agent"
)

// lease_retry.go — 会话租约争用重试原语（tl2011 S2c 抽取自根 app_lease.go；
// main 侧 WithSessionLeaseContentionRetry 壳委托，消费点零改动）。分层归属=域服务。

const SessionLeaseContentionRetryAttempts = 2

// SessionLeaseContentionRetryInterval 迁移自根 app_lease.go const 块（tl2011 S2c，与 Attempts 同族）。
const SessionLeaseContentionRetryInterval = 250 * time.Millisecond

func WithSessionLeaseContentionRetry[T any](acquire func() (T, error)) (T, error) {
	var zero T
	for attempt := 0; ; attempt++ {
		got, err := acquire()
		if err == nil {
			return got, nil
		}
		if !errors.Is(err, agent.ErrSessionLeaseHeld) || attempt >= SessionLeaseContentionRetryAttempts {
			if errors.Is(err, agent.ErrSessionLeaseHeld) {
				// Task 272 G4: the retry loop used to give up silently — a
				// lease that outlived the contention window (i.e. a real
				// foreign holder) left no trace in desktop.log. Log it with
				// the same content the user sees.
				// tl 1201: also surface the canonical path as its own field —
				// the holder text carries it only when the identity sidecar
				// survived, and the 2026-10-27 17:03 burst was six sessions
				// deep with no per-session field to tell them apart.
				args := []any{"attempts", attempt + 1, "holder", err.Error()}
				var leaseErr *agent.SessionLeaseError
				if errors.As(err, &leaseErr) && leaseErr != nil && leaseErr.Path != "" {
					args = append(args, "path", leaseErr.Path)
				}
				slog.Warn("desktop: session lease still held after contention retries", args...)
			}
			return zero, err
		}
		time.Sleep(SessionLeaseContentionRetryInterval)
	}
}
