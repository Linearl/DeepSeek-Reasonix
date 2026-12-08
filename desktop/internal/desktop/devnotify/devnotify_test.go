package devnotify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// 破坏即红：随机延迟不被绕过——启动后立即检查必须 0 请求（若启动同步拉取即红）。
func TestPoller_NoSyncFetchOnStartup(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("[]"))
	}))
	defer srv.Close()

	store := NewStore(t.TempDir())
	poller := NewPoller(PollerConfig{
		BaseURL:          srv.URL,
		InitialJitterMax: time.Hour,
		PollInterval:     3 * time.Hour,
		RandDuration:     func(max time.Duration) time.Duration { return 200 * time.Millisecond },
		Allowed:          func() bool { return true },
		HTTPClient:       srv.Client(),
		Store:            store,
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		poller.Run(ctx)
	}()

	// Immediately after Run starts, zero HTTP requests must have been issued.
	time.Sleep(30 * time.Millisecond)
	if got := hits.Load(); got != 0 {
		cancel()
		<-done
		t.Fatalf("sync startup fetch detected: got %d requests before initial jitter elapsed", got)
	}

	// Cancel before initial jitter fires: still 0 requests.
	cancel()
	<-done
	if got := hits.Load(); got != 0 {
		t.Fatalf("expected 0 requests after cancelling before jitter, got %d", got)
	}
}

func TestStore_ReadDedupPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	s1 := NewStore(dir)
	notifs := []Notification{
		{UUID: "n-1", Title: "Hello", Content: "World", Accept: &NotificationAction{Key: ActionOpenURL, Value: "https://reasonix.iepose.cn"}},
		{UUID: "n-2", Title: "Second", Content: "Body", ExpiresAt: "2026-12-10T00:00:00Z"},
		{UUID: "n-expired", Title: "Old", Content: "Expired", ExpiresAt: "2026-12-08T00:00:00Z"},
	}
	if err := s1.SaveFetched(notifs, nil, now); err != nil {
		t.Fatalf("SaveFetched: %v", err)
	}
	if err := s1.MarkRead("n-1"); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}

	// Simulate app restart: construct a brand-new Store pointing to the same dir.
	s2 := NewStore(dir)
	if !s2.IsRead("n-1") {
		t.Fatal("expected n-1 to remain marked read across restart")
	}
	snap := s2.Snapshot(true, now)
	if len(snap.Notifications) != 1 || snap.Notifications[0].UUID != "n-2" {
		t.Fatalf("expected only unread non-expired n-2, got %+v", snap.Notifications)
	}
}

func TestValidateAction_ClosedAllowlist(t *testing.T) {
	valid := []*NotificationAction{
		{Key: ActionOpenURL, Value: "https://reasonix.iepose.cn/docs"},
		{Key: ActionOpenWebview, Value: "https://reasonix.iepose.cn/announce"},
		{Key: ActionSetSetting, Value: "desktop.layout_style=workbench"},
	}
	for _, a := range valid {
		if err := ValidateAction(a); err != nil {
			t.Fatalf("expected valid action %+v, got err: %v", a, err)
		}
	}

	invalid := []*NotificationAction{
		{Key: "exec_shell", Value: "rm -rf /"},
		{Key: "open_internal", Value: "settings"},
		{Key: ActionOpenURL, Value: "javascript:alert(1)"},
		{Key: ActionSetSetting, Value: "no_equals_sign"},
	}
	for _, a := range invalid {
		if err := ValidateAction(a); err == nil {
			t.Fatalf("expected invalid action %+v to be rejected", a)
		}
	}
}

func TestPoller_PiggybackVoteWithPublicIPAndChangeVote(t *testing.T) {
	var receivedVotes []VotePayload
	var requestOrder []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestOrder = append(requestOrder, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/t/polls/vote":
			var vp VotePayload
			if err := json.NewDecoder(r.Body).Decode(&vp); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			receivedVotes = append(receivedVotes, vp)
			w.WriteHeader(http.StatusNoContent)
		case "/t/notifications":
			_ = json.NewEncoder(w).Encode([]Notification{
				{UUID: "u-1", Title: "Notice", Content: "Hi"},
			})
		case "/t/polls":
			_ = json.NewEncoder(w).Encode([]Poll{
				{
					ID:    "p-1",
					Title: "Next Feature",
					Options: []PollOption{
						{ID: "opt-a", Label: "A", Votes: 1},
						{ID: "opt-b", Label: "B", Votes: 2},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	store := NewStore(t.TempDir())
	// Vote opt-a, then change vote to opt-b before next poll round.
	if err := store.QueueVote("p-1", "opt-a"); err != nil {
		t.Fatalf("QueueVote opt-a: %v", err)
	}
	if err := store.QueueVote("p-1", "opt-b"); err != nil {
		t.Fatalf("QueueVote opt-b: %v", err)
	}

	poller := NewPoller(PollerConfig{
		BaseURL:         srv.URL,
		BeaconKeyHeader: "X-Beacon-Key",
		BeaconKey:       "test-key",
		Allowed:         func() bool { return true },
		InstallID:       func() (string, error) { return "11111111-1111-4111-8111-111111111111", nil },
		PublicIP:        func(ctx context.Context) string { return "203.0.113.42" },
		HTTPClient:      srv.Client(),
		Store:           store,
	})

	poller.PollOnce(context.Background())

	if len(receivedVotes) != 1 {
		t.Fatalf("expected 1 coalesced vote POST, got %d", len(receivedVotes))
	}
	if receivedVotes[0].OptionID != "opt-b" {
		t.Fatalf("expected changed vote opt-b, got %q", receivedVotes[0].OptionID)
	}
	if receivedVotes[0].PublicIP != "203.0.113.42" {
		t.Fatalf("expected public_ip 203.0.113.42, got %q", receivedVotes[0].PublicIP)
	}
	if len(requestOrder) < 3 || requestOrder[0] != "POST /t/polls/vote" {
		t.Fatalf("expected piggyback vote before GETs, got order %v", requestOrder)
	}
	if pending := store.PendingVotes(); len(pending) != 0 {
		t.Fatalf("expected pending votes cleared after 204, got %+v", pending)
	}
}

func TestPublicIPResolver_CacheAndSilentDegrade(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("198.51.100.7\n"))
	}))
	defer srv.Close()

	resolver := NewPublicIPResolver(srv.Client(), []string{srv.URL}, time.Hour)
	ip1 := resolver.Resolve(context.Background())
	ip2 := resolver.Resolve(context.Background())
	if ip1 != "198.51.100.7" || ip2 != "198.51.100.7" {
		t.Fatalf("unexpected resolved IPs: %q, %q", ip1, ip2)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected cached low-frequency lookup (1 hit), got %d", hits.Load())
	}

	// Unreachable endpoint must degrade silently to "".
	dead := NewPublicIPResolver(&http.Client{Timeout: 50 * time.Millisecond}, []string{"http://127.0.0.1:1"}, time.Hour)
	if got := dead.Resolve(context.Background()); got != "" {
		t.Fatalf("expected silent degrade to empty string, got %q", got)
	}
}

func TestPoller_SilentDegradeWhenNASUnreachable(t *testing.T) {
	store := NewStore(t.TempDir())
	poller := NewPoller(PollerConfig{
		BaseURL:        "http://127.0.0.1:1",
		RequestTimeout: 50 * time.Millisecond,
		Allowed:        func() bool { return true },
		HTTPClient:     &http.Client{Timeout: 50 * time.Millisecond},
		Store:          store,
	})
	// Must not panic or block when NAS is unreachable.
	poller.PollOnce(context.Background())
}
