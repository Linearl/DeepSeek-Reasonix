package devnotify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	mathrand "math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultInitialJitterMax spreads first poll over [0, 1h) after startup.
	// Synchronous startup fetch is strictly forbidden (tl2116).
	DefaultInitialJitterMax = time.Hour
	// DefaultPollInterval is the 3-hour randomized polling window thereafter.
	DefaultPollInterval = 3 * time.Hour
	// DefaultRequestTimeout bounds every NAS HTTP call.
	DefaultRequestTimeout = 3 * time.Second
)

// PollerConfig configures the randomized developer notification & poll poller.
type PollerConfig struct {
	BaseURL          string // e.g. "https://reasonix.iepose.cn"
	BeaconKeyHeader  string // "X-Beacon-Key"
	BeaconKey        string
	InitialJitterMax time.Duration
	PollInterval     time.Duration
	RequestTimeout   time.Duration
	RandDuration     func(max time.Duration) time.Duration
	Allowed          func() bool
	InstallID        func() (string, error)
	// Platform is the os/arch identity string (e.g. "windows-amd64") sent as
	// the platform query param on every fetch (tl2421 targeted push). Empty
	// omits the param: the receiver answers as anonymous (non-targeted only).
	Platform   string
	PublicIP   func(ctx context.Context) string
	HTTPClient *http.Client
	Store      *Store
	OnUpdated  func(Snapshot)
	Now        func() time.Time
}

// Poller performs randomized polling against /t/notifications and /t/polls,
// piggybacking any queued votes to POST /t/polls/vote in the same round.
type Poller struct {
	cfg PollerConfig
}

// NewPoller constructs a Poller with safe defaults.
func NewPoller(cfg PollerConfig) *Poller {
	if cfg.InitialJitterMax <= 0 {
		cfg.InitialJitterMax = DefaultInitialJitterMax
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = DefaultPollInterval
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = DefaultRequestTimeout
	}
	if cfg.RandDuration == nil {
		cfg.RandDuration = func(max time.Duration) time.Duration {
			if max <= 0 {
				return 0
			}
			// Always at least 1ms so randomized delay is never bypassed to 0 by default.
			return time.Duration(1 + mathrand.Int64N(int64(max)))
		}
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: cfg.RequestTimeout}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Poller{cfg: cfg}
}

// Run executes the randomized polling loop until ctx is cancelled.
// It NEVER performs a synchronous fetch on entry: the first round always waits
// for a randomized delay in (0, InitialJitterMax], and subsequent rounds wait
// for a randomized delay in (0, PollInterval].
func (p *Poller) Run(ctx context.Context) {
	if p == nil || p.cfg.Store == nil {
		return
	}
	firstDelay := p.cfg.RandDuration(p.cfg.InitialJitterMax)
	if firstDelay <= 0 {
		firstDelay = time.Millisecond
	}
	slog.Info("devnotify: initial poll scheduled", "delay_s", firstDelay.Seconds())
	if !waitContext(ctx, firstDelay) {
		return
	}
	p.PollOnce(ctx)

	for {
		nextDelay := p.cfg.RandDuration(p.cfg.PollInterval)
		if nextDelay <= 0 {
			nextDelay = time.Millisecond
		}
		slog.Info("devnotify: next poll scheduled", "delay_s", nextDelay.Seconds())
		if !waitContext(ctx, nextDelay) {
			return
		}
		p.PollOnce(ctx)
	}
}

// PollOnce performs one fail-closed, silent-degrading round:
//  1. Check Allowed() gate.
//  2. Piggyback any pending votes via POST /t/polls/vote (with install_id + public_ip).
//  3. Fetch GET /t/notifications and GET /t/polls.
//  4. Persist and notify UI on success; silently skip on NAS unreachability.
func (p *Poller) PollOnce(ctx context.Context) {
	if p == nil || p.cfg.Store == nil {
		return
	}
	if p.cfg.Allowed != nil && !p.cfg.Allowed() {
		return
	}
	base := strings.TrimRight(strings.TrimSpace(p.cfg.BaseURL), "/")
	if base == "" {
		return
	}

	// Step 1: piggyback pending votes in the same round.
	p.flushPendingVotes(ctx, base)

	// Step 2: fetch notifications and polls.
	notifications, nErr := p.fetchNotifications(ctx, base)
	polls, pErr := p.fetchPolls(ctx, base)
	if nErr != nil && pErr != nil {
		slog.Warn("devnotify: poll skipped (NAS unreachable)", "notifications_err", nErr, "polls_err", pErr)
		return
	}
	// If one succeeded and the other failed, keep cached data for the failed side.
	cur := p.cfg.Store.Snapshot(true, p.cfg.Now())
	if nErr != nil {
		slog.Warn("devnotify: fetch notifications failed, keeping cache", "err", nErr)
		notifications = cur.Notifications
	}
	if pErr != nil {
		slog.Warn("devnotify: fetch polls failed, keeping cache", "err", pErr)
		polls = cur.Polls
	}
	if err := p.cfg.Store.SaveFetched(notifications, polls, p.cfg.Now()); err != nil {
		slog.Warn("devnotify: persist fetched state failed", "err", err)
		return
	}
	if p.cfg.OnUpdated != nil {
		p.cfg.OnUpdated(p.cfg.Store.Snapshot(true, p.cfg.Now()))
	}
}

func (p *Poller) flushPendingVotes(ctx context.Context, base string) {
	pending := p.cfg.Store.PendingVotes()
	if len(pending) == 0 {
		return
	}
	if p.cfg.InstallID == nil {
		return
	}
	id, err := p.cfg.InstallID()
	if err != nil || strings.TrimSpace(id) == "" {
		return
	}
	var pubIP string
	if p.cfg.PublicIP != nil {
		pubIP = strings.TrimSpace(p.cfg.PublicIP(ctx))
	}
	for pollID, optionID := range pending {
		payload := VotePayload{
			PollID:    pollID,
			OptionID:  optionID,
			InstallID: id,
			PublicIP:  pubIP,
		}
		if err := p.postVote(ctx, base, payload); err != nil {
			slog.Warn("devnotify: piggyback vote failed, will retry next round", "poll_id", pollID, "err", err)
			continue
		}
		_ = p.cfg.Store.ClearPendingVote(pollID, optionID)
	}
}

func (p *Poller) postVote(ctx context.Context, base string, payload VotePayload) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	reqCtx, cancel := context.WithTimeout(ctx, p.cfg.RequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, base+"/t/polls/vote", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.cfg.BeaconKeyHeader != "" && p.cfg.BeaconKey != "" {
		req.Header.Set(p.cfg.BeaconKeyHeader, p.cfg.BeaconKey)
	}
	resp, err := p.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("vote status %d", resp.StatusCode)
	}
	return nil
}

func (p *Poller) fetchNotifications(ctx context.Context, base string) ([]Notification, error) {
	raw, err := p.getJSON(ctx, p.fetchURL(base, "/t/notifications"))
	if err != nil {
		return nil, err
	}
	// Accept either a JSON array or {"notifications": [...]} wrapper.
	var list []Notification
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}
	var wrapped struct {
		Notifications []Notification `json:"notifications"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, err
	}
	return wrapped.Notifications, nil
}

func (p *Poller) fetchPolls(ctx context.Context, base string) ([]Poll, error) {
	raw, err := p.getJSON(ctx, p.fetchURL(base, "/t/polls"))
	if err != nil {
		return nil, err
	}
	var list []Poll
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}
	var wrapped struct {
		Polls []Poll `json:"polls"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, err
	}
	return wrapped.Polls, nil
}

// fetchURL appends the tl2421 identity query (install_id + platform) to a
// fetch path. The client performs zero filtering — it only declares who is
// asking; the receiver filters targeted items server-side. Each param degrades
// independently: an unavailable install id or an empty platform simply omits
// that param, and the receiver answers as for the documented anonymous path
// (non-targeted items only) — the fetch itself never fails on identity.
func (p *Poller) fetchURL(base, path string) string {
	q := url.Values{}
	if p.cfg.InstallID != nil {
		if id, err := p.cfg.InstallID(); err == nil {
			if id = strings.TrimSpace(id); id != "" {
				q.Set("install_id", id)
			}
		}
	}
	if plat := strings.TrimSpace(p.cfg.Platform); plat != "" {
		q.Set("platform", plat)
	}
	if len(q) == 0 {
		return base + path
	}
	return base + path + "?" + q.Encode()
}

func (p *Poller) getJSON(ctx context.Context, rawurl string) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, p.cfg.RequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawurl, nil)
	if err != nil {
		return nil, err
	}
	if p.cfg.BeaconKeyHeader != "" && p.cfg.BeaconKey != "" {
		req.Header.Set(p.cfg.BeaconKeyHeader, p.cfg.BeaconKey)
	}
	resp, err := p.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GET %s status %d", rawurl, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 512*1024))
}

func waitContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
