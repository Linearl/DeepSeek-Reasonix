package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"reasonix/desktop/internal/desktop/devnotify"
	"reasonix/internal/config"
	"reasonix/internal/telemetry"
)

var (
	devNotifyMu    sync.Mutex
	devNotifyStore *devnotify.Store
)

func getDevNotifyStore() *devnotify.Store {
	devNotifyMu.Lock()
	defer devNotifyMu.Unlock()
	if devNotifyStore == nil {
		devNotifyStore = devnotify.NewStore(config.MemoryUserDir())
	}
	return devNotifyStore
}

func devNotifyEnabled(cfg *config.Config) bool {
	if cfg == nil || !cfg.DesktopDevNotifications() {
		return false
	}
	if telemetry.InCI() || telemetry.EnvOptOut() {
		return false
	}
	return true
}

func devNotifyBaseURL() string {
	target := beaconTarget()
	u, err := url.Parse(target)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "https://reasonix.iepose.cn"
	}
	return u.Scheme + "://" + u.Host
}

// startDevNotifyPoller launches the tl2116 randomized polling goroutine.
// It never performs a synchronous startup fetch: Poller.Run enforces [0,1h)
// initial jitter and 3h randomized intervals thereafter.
func (a *App) startDevNotifyPoller() {
	c, err := httpClient()
	if err != nil {
		c = nil
	}
	poller := devnotify.NewPoller(devnotify.PollerConfig{
		BaseURL:         devNotifyBaseURL(),
		BeaconKeyHeader: beaconKeyHeader,
		BeaconKey:       beaconKey,
		Allowed: func() bool {
			cfg, err := config.Load()
			if err != nil {
				return false
			}
			return devNotifyEnabled(cfg)
		},
		InstallID: installID,
		// tl2421 targeted push: declare os/arch on every fetch so the receiver
		// can filter platform-targeted notifications/polls server-side. Same
		// dash-form identity as the beacon envelope (beaconPlatform).
		Platform: beaconPlatform(),
		PublicIP: func(ctx context.Context) string {
			if beaconPublicIPResolver == nil {
				return ""
			}
			return beaconPublicIPResolver.Resolve(ctx)
		},
		HTTPClient: c,
		Store:      getDevNotifyStore(),
	})
	poller.Run(a.bootContext())
}

// DevNotifyDispatch is the single D14 binding-shell delegate for tl2116
// developer notifications and polls. Supported ops:
//   - "snapshot"   -> returns JSON devnotify.Snapshot
//   - "mark_read"  -> payload {"uuid": "..."} -> marks notification read
//   - "queue_vote" -> payload {"poll_id": "...", "option_id": "..."} -> queues/updates vote
func (a *App) DevNotifyDispatch(op, payloadJSON string) (string, error) {
	cfg, _ := config.Load()
	enabled := devNotifyEnabled(cfg)
	store := getDevNotifyStore()

	switch strings.TrimSpace(op) {
	case "snapshot":
		snap := store.Snapshot(enabled, time.Now())
		b, err := json.Marshal(snap)
		return string(b), err
	case "mark_read":
		var req struct {
			UUID string `json:"uuid"`
		}
		if err := json.Unmarshal([]byte(payloadJSON), &req); err != nil {
			return "", err
		}
		if err := store.MarkRead(req.UUID); err != nil {
			return "", err
		}
		snap := store.Snapshot(enabled, time.Now())
		b, err := json.Marshal(snap)
		return string(b), err
	case "queue_vote":
		if !enabled {
			return "", fmt.Errorf("devnotify: feature disabled")
		}
		var req struct {
			PollID   string `json:"poll_id"`
			OptionID string `json:"option_id"`
		}
		if err := json.Unmarshal([]byte(payloadJSON), &req); err != nil {
			return "", err
		}
		if err := store.QueueVote(req.PollID, req.OptionID); err != nil {
			return "", err
		}
		snap := store.Snapshot(enabled, time.Now())
		b, err := json.Marshal(snap)
		return string(b), err
	default:
		return "", fmt.Errorf("devnotify: unsupported op %q", op)
	}
}
