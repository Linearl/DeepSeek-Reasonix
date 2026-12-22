package devnotify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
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

// tl2421 A-side: both fetches must declare the caller's identity — the
// anonymous telemetry install id and the os/arch dash-form platform — so the
// receiver can filter targeted items server-side. The client performs zero
// filtering; these assertions pin the wire contract (params present, platform
// is the full os/arch string, encoding is query-safe).
func TestPoller_FetchCarriesInstallIDAndPlatform(t *testing.T) {
	var mu sync.Mutex
	queries := map[string][]url.Values{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries[r.URL.Path] = append(queries[r.URL.Path], r.URL.Query())
		mu.Unlock()
		_ = json.NewEncoder(w).Encode([]Notification{{UUID: "n-1", Title: "T", Content: "C"}})
	}))
	defer srv.Close()

	store := NewStore(t.TempDir())
	poller := NewPoller(PollerConfig{
		BaseURL:         srv.URL,
		BeaconKeyHeader: "X-Beacon-Key",
		BeaconKey:       "test-key",
		Allowed:         func() bool { return true },
		InstallID:       func() (string, error) { return "11111111-1111-4111-8111-111111111111", nil },
		Platform:        "windows-amd64",
		HTTPClient:      srv.Client(),
		Store:           store,
	})
	poller.PollOnce(context.Background())

	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/t/notifications", "/t/polls"} {
		got := queries[path]
		if len(got) != 1 {
			t.Fatalf("expected exactly one fetch of %s, got %d", path, len(got))
		}
		q := got[0]
		if id := q.Get("install_id"); id != "11111111-1111-4111-8111-111111111111" {
			t.Fatalf("%s: install_id param = %q, want the telemetry uuid", path, id)
		}
		// Full os/arch dash string, never the slash form (receiver 422s it).
		if plat := q.Get("platform"); plat != "windows-amd64" {
			t.Fatalf("%s: platform param = %q, want full os/arch dash form", path, plat)
		}
		if extra := len(q); extra != 2 {
			t.Fatalf("%s: unexpected extra query params: %v", path, q)
		}
	}
}

// tl2421 backward-compat path: a config without identity (the pre-tl2421
// shape) must issue param-less fetches — the receiver answers with
// non-targeted items only, which is the documented §4.2 anonymous contract.
func TestPoller_FetchBackwardCompatNoParams(t *testing.T) {
	var mu sync.Mutex
	rawQueries := map[string][]string{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		rawQueries[r.URL.Path] = append(rawQueries[r.URL.Path], r.URL.RawQuery)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode([]Notification{{UUID: "n-1", Title: "T", Content: "C"}})
	}))
	defer srv.Close()

	store := NewStore(t.TempDir())
	poller := NewPoller(PollerConfig{
		BaseURL:    srv.URL,
		Allowed:    func() bool { return true },
		HTTPClient: srv.Client(),
		Store:      store,
	})
	poller.PollOnce(context.Background())

	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/t/notifications", "/t/polls"} {
		got := rawQueries[path]
		if len(got) != 1 {
			t.Fatalf("expected exactly one fetch of %s, got %d", path, len(got))
		}
		if got[0] != "" {
			t.Fatalf("%s: expected no query params (anonymous fetch), got %q", path, got[0])
		}
	}
}

// tl2421 degrade path: when the install id is unavailable the fetch must not
// fail — it omits install_id and still carries platform, landing on the
// receiver's anonymous-compatible answer instead of an error round.
func TestPoller_InstallIDFailureDegradesToPlatformOnly(t *testing.T) {
	var mu sync.Mutex
	rawQueries := map[string][]string{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		rawQueries[r.URL.Path] = append(rawQueries[r.URL.Path], r.URL.RawQuery)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode([]Notification{{UUID: "n-1", Title: "T", Content: "C"}})
	}))
	defer srv.Close()

	store := NewStore(t.TempDir())
	poller := NewPoller(PollerConfig{
		BaseURL:    srv.URL,
		Allowed:    func() bool { return true },
		InstallID:  func() (string, error) { return "", context.DeadlineExceeded },
		Platform:   "darwin-arm64",
		HTTPClient: srv.Client(),
		Store:      store,
	})
	poller.PollOnce(context.Background())

	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/t/notifications", "/t/polls"} {
		got := rawQueries[path]
		if len(got) != 1 {
			t.Fatalf("expected exactly one fetch of %s, got %d", path, len(got))
		}
		if got[0] != "platform=darwin-arm64" {
			t.Fatalf("%s: expected platform-only query, got %q", path, got[0])
		}
	}
}

// tl2421 end-to-end over the §4.2 server contract: the mock receiver filters
// targeted items by the request's install_id and hides every targeted item
// from param-less (old client) requests. A poller declaring a matching
// install id must receive the targeted notification plus the broadcast one;
// an identity-less poller must receive only the broadcast one. If the client
// ever stops sending install_id (filter bypass), the first half turns red.
func TestPoller_TargetedFilterEndToEnd(t *testing.T) {
	const targetID = "22222222-2222-4222-8222-222222222222"

	// Server-side targeted bookkeeping (NAS owns it; the client has no field).
	targets := map[string][]string{
		"n-targeted":  {targetID},
		"n-broadcast": nil,
	}
	handle := func(w http.ResponseWriter, r *http.Request) {
		broadcast := []Notification{{UUID: "n-broadcast", Title: "All", Content: "everyone"}}
		out := append([]Notification{}, broadcast...)
		if id := r.URL.Query().Get("install_id"); id != "" {
			// Targeted item ships only to listed install ids.
			for _, tID := range targets["n-targeted"] {
				if tID == id {
					out = append(out, Notification{UUID: "n-targeted", Title: "Just you", Content: "targeted"})
					break
				}
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/t/notifications":
			handle(w, r)
		case "/t/polls":
			_ = json.NewEncoder(w).Encode([]Poll{})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Targeted client: declares the listed install id.
	targeted := NewPoller(PollerConfig{
		BaseURL:    srv.URL,
		Allowed:    func() bool { return true },
		InstallID:  func() (string, error) { return targetID, nil },
		Platform:   "windows-amd64",
		HTTPClient: srv.Client(),
		Store:      NewStore(t.TempDir()),
	})
	targeted.PollOnce(context.Background())
	snap := targeted.cfg.Store.Snapshot(true, targeted.cfg.Now())
	if len(snap.Notifications) != 2 {
		t.Fatalf("targeted client: expected broadcast + targeted notifications, got %+v", snap.Notifications)
	}
	uuids := map[string]bool{}
	for _, n := range snap.Notifications {
		uuids[n.UUID] = true
	}
	if !uuids["n-targeted"] || !uuids["n-broadcast"] {
		t.Fatalf("targeted client: missing expected items, got %v", uuids)
	}

	// Old client (pre-tl2421 wire shape): no identity params — targeted items
	// must stay hidden, never a full fallback (§4.2 禁回退全量).
	legacy := NewPoller(PollerConfig{
		BaseURL:    srv.URL,
		Allowed:    func() bool { return true },
		HTTPClient: srv.Client(),
		Store:      NewStore(t.TempDir()),
	})
	legacy.PollOnce(context.Background())
	legacySnap := legacy.cfg.Store.Snapshot(true, legacy.cfg.Now())
	if len(legacySnap.Notifications) != 1 || legacySnap.Notifications[0].UUID != "n-broadcast" {
		t.Fatalf("legacy client: expected only the broadcast notification, got %+v", legacySnap.Notifications)
	}

	// tl2421 B1 reverse assertion (rx-visible half): a declared install id
	// that is NOT in the target list must not receive the targeted item.
	outsider := NewPoller(PollerConfig{
		BaseURL:    srv.URL,
		Allowed:    func() bool { return true },
		InstallID:  func() (string, error) { return "99999999-9999-4999-8999-999999999999", nil },
		Platform:   "windows-amd64",
		HTTPClient: srv.Client(),
		Store:      NewStore(t.TempDir()),
	})
	outsider.PollOnce(context.Background())
	outsiderSnap := outsider.cfg.Store.Snapshot(true, outsider.cfg.Now())
	if len(outsiderSnap.Notifications) != 1 || outsiderSnap.Notifications[0].UUID != "n-broadcast" {
		t.Fatalf("non-listed install id: expected only the broadcast notification, got %+v", outsiderSnap.Notifications)
	}
}
