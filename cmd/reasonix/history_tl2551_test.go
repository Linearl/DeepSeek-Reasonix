//go:build manual

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/provider"
	"reasonix/internal/serve"
	"reasonix/internal/servepool"
	"reasonix/internal/stats"
)

// TestHistoryTL2551 is a manual experiment. Repeat it three times with -tags manual.
// The pool re-executes this binary with its normal serve arguments. Keep CLI
// bootstrap and port polling in the measurement, but never inherit provider keys.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		if os.Getenv("REASONIX_HISTORY_TL2551") != "1" {
			os.Exit(2)
		}
		null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err != nil {
			os.Exit(2)
		}
		os.Stdout, os.Stderr = null, null
		log.SetOutput(io.Discard)
		main()
		return
	}
	keep := map[string]string{}
	for _, k := range []string{"PATH", "PATHEXT", "SystemRoot", "WINDIR", "COMSPEC", "TEMP", "TMP", "TMPDIR", "GOMAXPROCS"} {
		if v := os.Getenv(k); v != "" {
			keep[k] = v
		}
	}
	os.Clearenv()
	for k, v := range keep {
		if err := os.Setenv(k, v); err != nil {
			os.Exit(2)
		}
	}
	os.Exit(m.Run())
}

type spawnEvents2551 struct {
	mu                   sync.Mutex
	starts, ready        int
	startTime, readyTime time.Time
}

// Only retain the times of the manager's start and confirmed-dial events.
func (s *spawnEvents2551) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case bytes.Contains(p, []byte("[servepool] spawn start project=")):
		s.starts++
		s.startTime = time.Now()
	case bytes.Contains(p, []byte("[servepool] spawn ready project=")):
		s.ready++
		s.readyTime = time.Now()
	}
	return len(p), nil
}

func (s *spawnEvents2551) count(t *testing.T, want int) time.Duration {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.starts != want || s.ready != want || (want > 0 && !s.startTime.Before(s.readyTime)) {
		t.Fatalf("spawn starts=%d ready=%d want=%d", s.starts, s.ready, want)
	}
	return s.readyTime.Sub(s.startTime)
}

type historyReply2551 struct {
	body         []byte
	etag, cursor string
	start        time.Time
	first, total time.Duration
}

func (r historyReply2551) report(t *testing.T, epoch time.Time, phase string, starts int, spawn time.Duration) {
	t.Helper()
	t.Logf("phase=%s request_us=%d starts=%d spawn_us=%d first_us=%d total_us=%d bytes=%d",
		phase, r.start.Sub(epoch).Microseconds(), starts, spawn.Microseconds(), r.first.Microseconds(), r.total.Microseconds(), len(r.body))
}

func get2551(t *testing.T, client *http.Client, endpoint, token, etag string, status int) historyReply2551 {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		t.Fatal("invalid synthetic request")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	var first atomic.Int64
	// A small loopback response can arrive in the same Windows clock tick.
	first.Store(-1)
	var start time.Time
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		GotFirstResponseByte: func() { first.Store(time.Since(start).Nanoseconds()) },
	}))
	start = time.Now()
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("request failed (%T)", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	total := time.Since(start)
	if err != nil || res.StatusCode != status || first.Load() < 0 || time.Duration(first.Load()) > total {
		t.Fatalf("HTTP status=%d want=%d bytes=%d read_error=%t first_ns=%d", res.StatusCode, status, len(body), err != nil, first.Load())
	}
	return historyReply2551{body, res.Header.Get("ETag"), res.Header.Get("X-History-Cursor"), start, time.Duration(first.Load()), total}
}

func (r historyReply2551) checkFull(t *testing.T, count int) []json.RawMessage {
	t.Helper()
	var rows []json.RawMessage
	parts := strings.Split(r.cursor, ":")
	if json.Unmarshal(r.body, &rows) != nil || len(rows) != count || r.etag == "" ||
		len(parts) != 3 || parts[0] != "v1" || parts[1] != strconv.Itoa(count) || parts[2] == "" {
		t.Fatalf("invalid full history: rows=%d want=%d etag=%t cursor_parts=%d", len(rows), count, r.etag != "", len(parts))
	}
	return rows
}

func (r historyReply2551) same(other historyReply2551) bool {
	return r.cursor == other.cursor && r.etag == other.etag && bytes.Equal(r.body, other.body)
}

func (r historyReply2551) query() string {
	parts := strings.Split(r.cursor, ":")
	return "&since=" + parts[1] + "&prefix=" + url.QueryEscape(parts[2])
}

func checkDelta2551(t *testing.T, reply, full historyReply2551, rows []json.RawMessage, since int, reset bool) {
	t.Helper()
	var d struct {
		Head     int
		Reset    bool
		Cursor   string
		Messages []json.RawMessage
	}
	if json.Unmarshal(reply.body, &d) != nil || reply.etag == "" || d.Head != len(rows) ||
		d.Reset != reset || d.Cursor != full.cursor || reply.cursor != d.Cursor || len(d.Messages) != len(rows)-since {
		t.Fatalf("delta head=%d reset=%t messages=%d, want %d/%t/%d", d.Head, d.Reset, len(d.Messages), len(rows), reset, len(rows)-since)
	}
	for i, raw := range d.Messages {
		if !bytes.Equal(raw, rows[since+i]) {
			t.Fatalf("wrong history suffix at offset=%d", i)
		}
	}
}

type project2551 struct {
	root, path, local                      string
	pairs, width                           int
	prefix, localFull, service, live, disk historyReply2551
	ctrl                                   *control.Controller
}

func (p *project2551) prepare(t *testing.T, client *http.Client) {
	t.Helper()
	dir := config.ProjectSessionDir(p.root)
	if !strings.HasPrefix(dir, filepath.Join(os.Getenv("REASONIX_HOME"), "projects")+string(filepath.Separator)) {
		t.Fatal("synthetic session directory not isolated")
	}
	for _, d := range []string{p.root, dir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal("cannot create synthetic project")
		}
	}
	p.path = filepath.Join(dir, "synthetic-session.jsonl")
	held := filepath.Join(dir, "held.jsonl")
	s := agent.NewSession("synthetic system prompt")
	s.Add(provider.Message{Role: provider.RoleUser, Content: filepath.Base(p.root)})
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "saved"})
	if err := s.Save(held); err != nil {
		t.Fatal("cannot save held session")
	}
	lease, err := agent.TryAcquireSessionLease(held)
	if err != nil {
		t.Fatal("cannot hold synthetic lease")
	}
	t.Cleanup(lease.Release)
	bc := serve.NewBroadcaster()
	p.ctrl = control.New(control.Options{Executor: agent.New(nil, nil, s, agent.Options{}, bc), Sink: bc, SessionDir: dir, SessionPath: held})
	if err := p.ctrl.BindSessionWriteAuthority(lease); err != nil {
		t.Fatal("cannot bind synthetic writer")
	}
	server := serve.New(p.ctrl, bc, config.ServeConfig{})
	t.Cleanup(server.Close)
	ts := httptest.NewServer(server.Handler())
	t.Cleanup(ts.Close)
	p.local = ts.URL + "/history"

	// tl2547's two sizes and saved half-prefix. Distinct payloads keep the
	// same basename from masking a wrong-project lookup.
	sample := agent.NewSession("synthetic system prompt")
	payload := strings.Repeat(filepath.Base(p.root), p.width)
	for i := 0; i < p.pairs; i++ {
		sample.Add(provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("user-%04d %s", i, payload)})
		sample.Add(provider.Message{Role: provider.RoleAssistant, Content: fmt.Sprintf("assistant-%04d %s", i, payload)})
		if i+1 == p.pairs/2 {
			if err := sample.Save(p.path); err != nil {
				t.Fatal("cannot save prefix")
			}
			p.prefix = get2551(t, client, p.local+"?session="+url.QueryEscape(p.path), "", "", 200)
			p.prefix.checkFull(t, p.pairs+1)
		}
	}
	if err := sample.Save(p.path); err != nil {
		t.Fatal("cannot append sample")
	}
}

func TestHistoryTL2551(t *testing.T) {
	rev, err := exec.Command("git", "rev-parse", "--short=10", "HEAD").Output()
	if err != nil {
		t.Fatal("missing source revision")
	}
	t.Logf("gateway=%s serve=%s go=%s", bytes.TrimSpace(rev), bytes.TrimSpace(rev), runtime.Version())
	home := t.TempDir()
	t.Chdir(home)
	for _, k := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "REASONIX_HOME", "REASONIX_STATE_HOME", "REASONIX_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(k, home)
	}
	t.Setenv("REASONIX_CREDENTIALS_STORE", "file")
	t.Setenv("REASONIX_HISTORY_TL2551", "1")
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(`default_model = "fixture/local"
[[providers]]
name = "fixture"
kind = "openai"
base_url = "http://127.0.0.1:1/v1"
models = ["local"]
default = "local"
`), 0o600); err != nil {
		t.Fatal("cannot prepare loopback fixture")
	}
	old := log.Writer()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(old) })
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := stats.CloseUsageCatalogs(ctx); err != nil {
			t.Error("cannot close isolated usage catalogs")
		}
	})
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}, Timeout: 130 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	projects := []project2551{
		{root: filepath.Join(home, "A"), pairs: 100, width: 128},
		{root: filepath.Join(home, "B"), pairs: 1000, width: 1024},
	}
	for i := range projects {
		projects[i].prepare(t, client)
	}
	epoch := time.Now()
	for i := range projects {
		p, other := &projects[i], &projects[1-i]
		t.Run(filepath.Base(p.root), func(t *testing.T) {
			query := "?session=" + url.QueryEscape(p.path)
			_, before, _, _, _, _, _, _ := agent.SessionReplayCacheStats()
			p.localFull = get2551(t, client, p.local+query, "", "", 200)
			_, after, _, _, _, _, _, _ := agent.SessionReplayCacheStats()
			localRows := p.localFull.checkFull(t, 2*p.pairs+1)
			p.localFull.report(t, epoch, "in_process", 0, 0)
			t.Logf("in_process_resumed=%d", after-before)
			file, err := serve.HistoryJSONForFile(p.path)
			if err != nil {
				t.Fatal("cannot read saved sample")
			}
			raw, err := json.Marshal(file)
			if err != nil || !bytes.Equal(raw, p.localFull.body) {
				t.Fatal("saved file and explicit handler disagree")
			}
			t.Run("in_process", func(t *testing.T) {
				checkContract2551(t, p, other, p.localFull, localRows, func(q, etag string, status int) historyReply2551 {
					return get2551(t, client, p.local+q, "", etag, status)
				})
			})
			for _, phase := range []string{"cold", "running"} {
				t.Run(phase, func(t *testing.T) {
					p.run(t, client, other, localRows, epoch, phase)
				})
			}
		})
	}
}

func (p *project2551) run(t *testing.T, client *http.Client, other *project2551, localRows []json.RawMessage, epoch time.Time, phase string) {
	preopen := phase == "running"
	query := "?session=" + url.QueryEscape(p.path)
	events := &spawnEvents2551{}
	log.SetOutput(events)
	defer log.SetOutput(io.Discard)
	mgr, err := servepool.NewManager(servepool.Config{
		ReasonixBin: os.Args[0], ProjectRoots: []string{p.root, other.root},
	})
	if err != nil {
		t.Fatal("cannot create isolated manager")
	}
	defer mgr.Close()
	gw := servepool.NewGateway(mgr, "")
	ts := httptest.NewServer(gw)
	defer ts.Close()
	id := mgr.IDForRoot(p.root)
	if id == "" || mgr.IDForRoot(other.root) == "" || mgr.IDForRoot(other.root) == id || mgr.Port(id) != 0 {
		t.Fatal("expected two distinct stopped projects")
	}
	base := ts.URL + "/p/" + id
	get := func(q, etag string, status int) historyReply2551 {
		return get2551(t, client, base+"/history"+q, gw.Token(), etag, status)
	}
	events.count(t, 0)
	if preopen {
		p.openWhileStarting(t, client, mgr, id, get, events)
	}
	got := get(query, "", 200)
	spawn := events.count(t, 1)
	starts := 1
	if preopen {
		starts, spawn = 0, 0
	}
	got.report(t, epoch, phase, starts, spawn)
	events.mu.Lock()
	started, ready := events.startTime, events.readyTime
	events.mu.Unlock()
	t.Logf("spawn_start_us=%d ready_us=%d", started.Sub(epoch).Microseconds(), ready.Sub(epoch).Microseconds())
	if preopen && ready.After(got.start) || !preopen && (started.Before(got.start) || ready.After(got.start.Add(got.first))) {
		t.Fatal("spawn events outside the expected request interval")
	}
	if mgr.ServePIDForRoot(p.root) <= 0 {
		t.Fatal("missing project process")
	}
	if preopen {
		if !got.same(p.service) {
			t.Fatal("cold and already-running serves disagree")
		}
	} else {
		p.service = got
		again := get(query, "", 200)
		events.count(t, 1)
		again.report(t, epoch, "repeat", 0, 0)
		if !again.same(got) {
			t.Fatal("repeated history changed")
		}
	}
	rows := got.checkFull(t, len(localRows))
	t.Run("contract", func(t *testing.T) {
		checkContract2551(t, p, other, got, rows, get)
	})
	t.Run("projection", func(t *testing.T) {
		checkProjection2551(t, p.localFull, got, localRows, rows, get)
	})
	get2551(t, client, ts.URL+"/p/unknown/history"+query, gw.Token(), "", 503)
	if preopen {
		status := get2551(t, client, base+"/status?session="+url.QueryEscape(p.ctrl.SessionPath()), gw.Token(), "", 200)
		var state struct{ TakenOver bool }
		if json.Unmarshal(status.body, &state) != nil || !state.TakenOver {
			t.Fatal("project serve did not recognize the foreign writer")
		}
		p.checkHeld(t, client, get)
	}
	events.count(t, 1)
	if mgr.Port(mgr.IDForRoot(other.root)) != 0 {
		t.Fatal("unexpected start in other project")
	}
}

type historyGet2551 func(query, etag string, status int) historyReply2551

func checkContract2551(t *testing.T, p, other *project2551, full historyReply2551, rows []json.RawMessage, get historyGet2551) {
	t.Helper()
	q := "?session=synthetic-session"
	if !get(q, "", 200).same(full) || !get(q+".jsonl", "", 200).same(full) {
		t.Fatal("short names selected a different history")
	}
	cached := get(q, full.etag, 304)
	if len(cached.body) != 0 || cached.cursor != full.cursor {
		t.Fatal("304 must retain the unchanged cursor without a body")
	}
	if !get(q, p.prefix.etag, 200).same(full) {
		t.Fatal("stale validator lost the append")
	}
	checkDelta2551(t, get(q+p.prefix.query(), "", 200), full, rows, p.pairs+1, false)
	checkDelta2551(t, get(q+"&since=1&prefix=bad", "", 200), full, rows, 0, true)
	checkDelta2551(t, get(q+other.prefix.query(), "", 200), full, rows, 0, true)
	for _, target := range []string{other.path, "missing", "missing.jsonl", "../synthetic-session.jsonl", "held.events.jsonl"} {
		get("?session="+url.QueryEscape(target), "", 404)
	}
	fg := get("", "", 200)
	if fg.same(full) || !get("?session=", "", 200).same(fg) || !get("?session=%20", "", 200).same(fg) {
		t.Fatal("empty selector changed foreground history")
	}
	t.Logf("full=%d cached=304 append=%d invalid_reset=%d foreign_reset=%d rejected_404=5", len(rows), p.pairs, len(rows), len(rows))
}

// Keep the original wire bytes and validators on both sides. A matching
// message count does not imply that a cursor is portable across processes.
func checkProjection2551(t *testing.T, local, served historyReply2551, localRows, servedRows []json.RawMessage, get historyGet2551) {
	if local.same(served) {
		t.Log("projection_equal=true")
		return
	}
	changed := 0
	for i, row := range localRows {
		if bytes.Equal(row, servedRows[i]) {
			continue
		}
		var fields struct{ CreatedAt int64 }
		if json.Unmarshal(row, &fields) != nil || fields.CreatedAt <= 0 {
			t.Fatalf("unexpected projection difference at row=%d", i)
		}
		stamp := []byte(fmt.Sprintf(`{"createdAt":%d,`, fields.CreatedAt))
		rest, ok := bytes.CutPrefix(row, stamp)
		if !ok || len(servedRows[i]) == 0 || servedRows[i][0] != '{' || !bytes.Equal(rest, servedRows[i][1:]) {
			t.Fatalf("difference beyond createdAt at row=%d", i)
		}
		changed++
	}
	if changed == 0 || local.etag == served.etag || local.cursor == served.cursor {
		t.Fatal("inconsistent cross-process validators")
	}
	q := "?session=synthetic-session"
	if !get(q, local.etag, 200).same(served) {
		t.Fatal("cross-process revalidation did not return the service view")
	}
	checkDelta2551(t, get(q+local.query(), "", 200), served, servedRows, 0, true)
	t.Logf("projection_equal=false createdAt_missing=%d cross_etag=200 cross_reset=%d", changed, len(servedRows))
}

// Hold one message in the controller across stopped -> starting -> running.
// A direct reader returning its cursor must not let the next proxy read rewind it.
func (p *project2551) openWhileStarting(t *testing.T, client *http.Client, mgr *servepool.Manager, id string, get historyGet2551, events *spawnEvents2551) {
	t.Helper()
	p.ctrl.Executor().Session().Add(provider.Message{Role: provider.RoleUser, Content: "unsaved", CreatedAt: time.Now().UnixMilli()})
	if !p.ctrl.SessionHasUnsavedChanges() || !agent.SessionLeaseHeldByCurrentRuntime(p.ctrl.SessionPath()) {
		t.Fatal("expected a live writer with one pending turn")
	}
	p.live = get2551(t, client, p.local, "", "", 200)
	p.live.checkFull(t, 4)
	p.disk = get2551(t, client, p.local+"?session="+url.QueryEscape(p.ctrl.SessionPath()), "", "", 200)
	rows := p.disk.checkFull(t, 3)
	file, err := serve.HistoryJSONForFile(p.ctrl.SessionPath())
	if err != nil {
		t.Fatal("cannot read held file")
	}
	raw, err := json.Marshal(file)
	if err != nil || !bytes.Equal(raw, p.disk.body) || bytes.Equal(raw, p.live.body) ||
		!bytes.Contains(p.live.body, []byte(`"unsaved"`)) || bytes.Contains(raw, []byte(`"unsaved"`)) {
		t.Fatal("disk-only negative control failed to detect unsaved message")
	}
	events.count(t, 0)
	done := make(chan error, 1)
	go func() { done <- mgr.Open(id) }()
	defer func() {
		if err := <-done; err != nil {
			t.Error("pre-open failed")
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var state string
		for _, project := range mgr.Projects() {
			if project.ID == id {
				state = project.State
			}
		}
		if state == "starting" {
			break
		}
		if state != "stopped" || time.Now().After(deadline) {
			t.Fatal("missed starting window")
		}
		time.Sleep(time.Millisecond)
	}
	reset := get("?session="+url.QueryEscape(p.ctrl.SessionPath())+p.live.query(), "", 200)
	checkDelta2551(t, reset, p.disk, rows, 0, true)
	spawn := events.count(t, 1)
	events.mu.Lock()
	ready := events.readyTime
	events.mu.Unlock()
	if mgr.Port(id) == 0 || !reset.start.Before(ready) {
		t.Fatal("history did not overlap the in-flight open")
	}
	t.Logf("preopen_starts=1 preopen_us=%d concurrent_extra_starts=0 newer_cursor=4 reset_head=3", spawn.Microseconds())
}

func (p *project2551) checkHeld(t *testing.T, client *http.Client, get historyGet2551) {
	t.Helper()
	q := "?session=" + url.QueryEscape(p.ctrl.SessionPath())
	if !get(q, "", 200).same(p.disk) || !get("?session=held", "", 200).same(p.disk) {
		t.Fatal("recheck stopped-read decision: gateway no longer returns the old disk snapshot")
	}
	get(q, p.disk.etag, 304)
	if !get2551(t, client, p.local, "", "", 200).same(p.live) || !p.ctrl.SessionHasUnsavedChanges() {
		t.Fatal("reading changed the pending turn")
	}
	if err := p.ctrl.SnapshotDurable(); err != nil {
		t.Fatal("cannot persist held update")
	}
	if p.ctrl.SessionHasUnsavedChanges() || !get(q, p.disk.etag, 200).same(p.live) || !get("?session=held", "", 200).same(p.live) {
		t.Fatal("saved writer update not visible through the gateway")
	}
	checkDelta2551(t, get(q+p.disk.query(), "", 200), p.live, p.live.checkFull(t, 4), 3, false)
	t.Log("foreign_writer=true held_before=4 disk_before=3 proxy_before=3 old_etag=304 proxy_after=4 append_after=1")
}
