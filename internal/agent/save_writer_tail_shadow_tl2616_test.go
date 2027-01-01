package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// The in-memory persisted view is a shallow copy. Use an independent WAL replay
// as the oracle, including for edits through a shared image or tool slice.
type tl2616Trial struct {
	path           string
	s              *Session
	auth           *SessionWriteAuthority
	base           sessionPersistState
	file           os.FileInfo
	walHash        [sha256.Size]byte
	checkpointHash [sha256.Size]byte
	seed           sessionEventReplay
	hashTime       time.Duration
	replayTime     time.Duration
}

func newTL2616Trial(t testing.TB, msgs []provider.Message) *tl2616Trial {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	s := NewSession("")
	s.AddBatch(msgs...)
	w, err := AcquireSessionWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Release)
	if err := w.Bind(s, NextSessionWriteGeneration()); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSnapshot(path); err != nil {
		t.Fatal(err)
	}
	// Make display-index freshness deterministic even on coarse filesystems.
	past := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	logPath := store.SessionEventLog(path)
	f, err := os.Open(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	walHash, checkpointHash := sha256.Sum256(raw), sha256.Sum256(checkpoint)
	hashTime := time.Since(start)
	start = time.Now()
	replay, err := replaySessionEventLog(logPath)
	elapsed := time.Since(start)
	base := s.persistState(path)
	if err != nil || replay.damaged || replay.lastRevision != base.revision || replay.size != info.Size() ||
		!reflect.DeepEqual(replay.msgs, msgs) {
		t.Fatalf("invalid seed: revision=%d damaged=%v err=%v", replay.lastRevision, replay.damaged, err)
	}
	return &tl2616Trial{
		path: path, s: s, auth: s.WriteAuthority(), base: base, file: info,
		walHash: walHash, checkpointHash: checkpointHash, hashTime: hashTime,
		seed: replay, replayTime: elapsed,
	}
}

func tl2616StrictPrefix(next, old []provider.Message) bool {
	return len(old) > 0 && len(next) > len(old) && reflect.DeepEqual(next[:len(old)], old)
}

// Observe only. Never call the commit classifier here: it reserves a revision.
func (p *tl2616Trial) observe(mode sessionSaveMode, next []provider.Message) string {
	digest, size, err := digestAndSizeSessionMessages(next)
	if err != nil {
		return "encoding"
	}
	if reason := p.checkTail(mode, next, p.seed.msgs, digest, size); reason != "" {
		return reason
	}
	return p.confirmFiles()
}

func (p *tl2616Trial) checkTail(mode sessionSaveMode, next, old []provider.Message, digest [sha256.Size]byte, size int64) string {
	if mode != sessionSaveRewrite {
		return "other-mode"
	}
	if p.s.WriteAuthority() != p.auth || !p.auth.Covers(p.path) {
		return "authority"
	}
	if p.s.TailTruncated() || p.base.projectionPending || !p.base.saveVerified || !p.base.revisionKnown || p.s.persistState(p.path) != p.base {
		return "baseline"
	}
	d, ok := p.s.writerTailDecision(p.path, next, digest, mode.allowsOwnedRewrite())
	if !ok || d.revision != p.base.revision || d.repairLog || d.ledgerStale {
		return "tail-cas"
	}
	if d.upToDate || d.appendOnly {
		return "no-replace"
	}
	logPath := store.SessionEventLog(p.path)
	info, err := os.Stat(logPath)
	if err != nil || !os.SameFile(p.file, info) || !p.file.ModTime().Equal(info.ModTime()) || info.Size() != p.base.logTail {
		return "generation"
	}
	if sessionEventIndexNearCap(p.path) || sessionEventLogOversized(p.path, info.Size(), size) {
		return "fold"
	}
	idx, err := readSessionEventIndex(p.path)
	if err != nil || idx == nil || idx.MessageCount != len(old) || idx.ContentDigest != digestString(p.base.digest) {
		return "index"
	}
	indexPath := store.SessionDisplayIndex(p.path)
	display, err := LoadSessionDisplayIndex(indexPath)
	if err != nil || !ValidateSessionDisplayIndex(display, p.base.revision, true, p.base.digest, p.base.checkpointBytes) ||
		display.MessageCount != len(old) {
		return "display"
	}
	checkpoint, err := os.Stat(p.path)
	if err != nil || checkpoint.Size() != p.base.checkpointBytes {
		return "checkpoint"
	}
	stamp, err := os.Stat(indexPath)
	if err != nil || !stamp.ModTime().After(checkpoint.ModTime()) {
		return "freshness"
	}
	if !tl2616StrictPrefix(next, old) {
		return "prefix"
	}
	for _, msg := range next[len(old):] {
		// Append replay fills a missing time from the event. Replace replay does not.
		if msg.CreatedAt <= 0 || msg.ID == "" {
			return "tail-metadata"
		}
	}
	return ""
}

func (p *tl2616Trial) confirmFiles() string {
	raw, err := os.ReadFile(store.SessionEventLog(p.path))
	if err != nil || sha256.Sum256(raw) != p.walHash {
		return "wal-bytes"
	}
	anchor, err := os.ReadFile(p.path)
	if err != nil || sha256.Sum256(anchor) != p.checkpointHash {
		return "checkpoint-bytes"
	}
	return "candidate"
}

func tl2616History() []provider.Message {
	const image = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	return []provider.Message{
		{Role: provider.RoleSystem, ID: "system", Content: "system"},
		{Role: provider.RoleUser, ID: "user", CreatedAt: 101, Content: "private-prompt", Images: []string{image}},
		{Role: provider.RoleAssistant, ID: "call", CreatedAt: 102,
			ToolCalls: []provider.ToolCall{{ID: "tool-1", Name: "read", Arguments: "{}"}}},
		{Role: provider.RoleTool, ID: "result", CreatedAt: 103, ToolCallID: "tool-1", Name: "read",
			Content: "result", Images: []string{image}, ToolRunState: provider.ToolRunCompleted},
		{Role: provider.RoleAssistant, ID: "answer", CreatedAt: 104, Content: "answer"},
	}
}

func tl2616Tail() provider.Message {
	return provider.Message{Role: provider.RoleUser, ID: "tail", CreatedAt: 105, Content: "next"}
}

func TestTL2616ShadowDecisions(t *testing.T) {
	p := newTL2616Trial(t, tl2616History())
	p.s.Add(tl2616Tail())
	cases := []struct {
		name string
		want string
		edit func([]provider.Message)
	}{
		{"pure-append", "candidate", nil},
		{"id", "prefix", func(m []provider.Message) { m[1].ID = "renumbered" }},
		{"time", "prefix", func(m []provider.Message) { m[1].CreatedAt++ }},
		{"system", "prefix", func(m []provider.Message) { m[0].Content = "refresh" }},
		{"user-image", "prefix", func(m []provider.Message) { m[1].Images = []string{"changed"} }},
		{"tool-image", "prefix", func(m []provider.Message) { m[3].Images = []string{"changed"} }},
		{"tool-result", "prefix", func(m []provider.Message) { m[3].Content = "changed" }},
		{"tool-state", "prefix", func(m []provider.Message) { m[3].ToolRunState = provider.ToolRunFailed }},
		{"local-body", "prefix", func(m []provider.Message) { m[1].RawContent = "original" }},
		{"nil-to-empty", "prefix", func(m []provider.Message) { m[4].Images = []string{} }},
		{"fork", "prefix", func(m []provider.Message) { m[4] = provider.Message{Role: provider.RoleUser, ID: "fork"} }},
		{"missing-time", "tail-metadata", func(m []provider.Message) { m[5].CreatedAt = 0 }},
		{"missing-id", "tail-metadata", func(m []provider.Message) { m[5].ID = "" }},
		{"unencodable", "encoding", func(m []provider.Message) { m[3].ToolDiagnostic = json.RawMessage("{") }},
	}
	counts := make(map[string]int)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next := p.s.Snapshot()
			if tc.edit != nil {
				tc.edit(next)
			}
			if (tc.name == "id" || tc.name == "time") && !messagesHavePrefix(next, p.seed.msgs) {
				t.Fatal("fixture must expose a false positive in the relaxed comparison")
			}
			got := p.observe(sessionSaveRewrite, next)
			counts[got]++
			if got != tc.want {
				t.Fatalf("decision=%s want=%s", got, tc.want)
			}
		})
	}
	t.Logf("owned rewrites with a suffix: attempts=%d decisions=%v", len(cases), counts)
	for _, short := range [][]provider.Message{nil, {}, p.seed.msgs[:2]} {
		if got := p.observe(sessionSaveRewrite, short); got != "prefix" {
			t.Fatalf("rewind to %d: %s", len(short), got)
		}
	}
	if got := p.observe(sessionSaveRewrite, p.seed.msgs); got != "no-replace" {
		t.Fatalf("unchanged: %s", got)
	}
	for _, mode := range []sessionSaveMode{sessionSaveSnapshot, sessionSaveToolCheckpoint, sessionSaveRewriteCompact} {
		if got := p.observe(mode, p.s.Snapshot()); got != "other-mode" {
			t.Fatalf("mode=%d: %s", mode, got)
		}
	}
	next := p.s.Snapshot()
	next[3].Images[0] = "in-place"
	if got := p.observe(sessionSaveRewrite, next); got != "prefix" {
		t.Fatalf("mutated nested slice: %s", got)
	}
	rev, digest, err := sessionContentRevision(p.path)
	if err != nil || rev != p.base.revision || digest != digestString(p.base.digest) || sessionEventLogSize(p.path) != p.base.logTail {
		t.Fatalf("observation changed the committed baseline: rev=%d err=%v", rev, err)
	}
}

// Both arms run real saves on separate copies. Only the events file delta is
// credited, excluding the checkpoint, indexes and filesystem amplification.
func (p *tl2616Trial) save(t testing.TB, appendOnly bool) int64 {
	t.Helper()
	save := p.s.SaveRewrite
	if appendOnly {
		save = p.s.SaveSnapshot
	}
	if err := save(p.path); err != nil {
		t.Fatal(err)
	}
	idx, err := readSessionEventIndex(p.path)
	growth := sessionEventLogSize(p.path) - p.base.logTail
	if err != nil || idx == nil || idx.Revision != p.base.revision+1 || idx.LogSize != growth+p.base.logTail || growth <= 0 {
		t.Fatalf("unexpected commit: index=%+v growth=%d err=%v", idx, growth, err)
	}
	return growth
}

func TestTL2616ShadowRoundTrip(t *testing.T) {
	var growth [2]int64
	for i, kind := range []string{sessionEventTypeReplace, sessionEventTypeAppend} {
		t.Run(kind, func(t *testing.T) {
			p := newTL2616Trial(t, tl2616History())
			p.publishCursor(t)
			sidecar := saveTL2107Sidecar(t, p.path, p.seed.msgs, len(p.seed.msgs), "")
			p.s.Add(tl2616Tail())
			next := p.s.Snapshot()
			if kind == sessionEventTypeReplace {
				// tl2616 复用落地后，纯追加内容的 rewrite 保存不再产出 replace
				// 记录。replace 臂改成真改写（改旧消息编号），继续衡量「旧消息
				// 确实变了必须整份重带」的对照成本。
				next[1].ID = "renumbered"
				p.s.Rewrite(next, "renumber")
				next = p.s.Snapshot()
				if got := p.observe(sessionSaveRewrite, next); got != "prefix" {
					t.Fatalf("decision=%s", got)
				}
			} else if got := p.observe(sessionSaveRewrite, next); got != "candidate" {
				t.Fatalf("decision=%s", got)
			}
			growth[i] = p.save(t, kind == sessionEventTypeAppend)
			p.checkCursorChange(t, next)
			events := readSessionEventsForTest(t, p.path)
			if len(events) != 2 || events[1].Type != kind || events[1].BaseRevision != p.base.revision ||
				events[1].Revision != p.base.revision+1 {
				t.Fatalf("unexpected %s event chain", kind)
			}
			loaded, err := LoadSession(p.path)
			if err != nil || !reflect.DeepEqual(loaded.Snapshot(), next) {
				t.Fatalf("reloaded messages differ: %v", err)
			}
			checkpoint, err := loadSessionMessagesFromJSONL(p.path, nil)
			if err != nil || !reflect.DeepEqual(checkpoint, next) {
				t.Fatalf("checkpoint differs: %v", err)
			}
			identity, known, err := SessionContentIdentity(p.path)
			if err != nil || !known || !identity.RevisionKnown || identity.Revision != events[1].Revision ||
				identity.Digest != snapshotDigest(t, loaded) || events[1].ContentDigest != digestString(identity.Digest) {
				t.Fatalf("identity differs: known=%v err=%v", known, err)
			}
			info, err := os.Stat(p.path)
			if err != nil {
				t.Fatal(err)
			}
			idx, err := LoadSessionDisplayIndex(store.SessionDisplayIndex(p.path))
			if err != nil || !ValidateSessionDisplayIndex(idx, identity.Revision, true, identity.Digest, info.Size()) {
				t.Fatalf("display index differs: %v", err)
			}
			state, ok, err := LoadCompactionState(p.path)
			if err != nil || !ok || projectionInvalidReason(state, loaded.Snapshot()) != projectionFailNone ||
				!bytes.Equal(sidecar, []byte(mustReadFile(t, ContextStatePath(p.path)))) {
				t.Fatalf("context sidecar or covered prefix differs: ok=%v err=%v", ok, err)
			}
			users, err := LoadSessionUserMessages(p.path)
			if err != nil || len(users) != 2 || users[1].At.UnixMilli() != tl2616Tail().CreatedAt {
				t.Fatalf("user history differs: %v", err)
			}
		})
	}
	if growth[1] <= 0 || growth[1] >= growth[0] {
		t.Fatalf("replace=%d append=%d", growth[0], growth[1])
	}
	t.Logf("paired WAL bytes: replace=%d append=%d saved=%d", growth[0], growth[1], growth[0]-growth[1])
}

func TestTL2616ZeroTimeReplayDiverges(t *testing.T) {
	for _, appendOnly := range []bool{false, true} {
		p := newTL2616Trial(t, tl2616History())
		p.publishCursor(t)
		b := p.capture(t)
		tail := tl2616Tail()
		tail.CreatedAt = 0
		p.s.Add(tail)
		if got := p.observe(sessionSaveRewrite, p.s.Snapshot()); got != "tail-metadata" {
			t.Fatalf("zero-time decision=%s", got)
		}
		if got := p.bounded(t.Context(), b, sessionSaveRewrite, defaultSessionReplayLimits); got != "tail-metadata" {
			t.Fatalf("bounded zero-time decision=%s", got)
		}
		p.save(t, appendOnly)
		replay, err := replaySessionEventLog(store.SessionEventLog(p.path))
		if err != nil || replay.damaged || len(replay.msgs) != len(p.seed.msgs)+1 {
			t.Fatalf("replay damaged=%v err=%v", replay.damaged, err)
		}
		if got := replay.msgs[len(p.seed.msgs)].CreatedAt; (got > 0) != appendOnly {
			t.Fatalf("append=%v replayed CreatedAt=%d", appendOnly, got)
		}
	}
}

func TestTL2616ShadowGuards(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"missing-writer", "authority"},
		{"competing-generation", "authority"},
		{"truncated-view", "baseline"},
		{"repair", "tail-cas"},
		{"shortened-log", "tail-cas"},
		{"same-size-replacement", "generation"},
		{"same-size-in-place", "wal-bytes"},
		{"index-revision", "tail-cas"},
		{"index-digest", "tail-cas"},
		{"index-count", "index"},
		{"below-record-cap", "index"},
		{"record-cap", "fold"},
		{"stale-checkpoint", "freshness"},
		{"changed-checkpoint", "checkpoint-bytes"},
		{"interrupted-commit", "tail-cas"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTL2616Trial(t, tl2616History())
			p.publishCursor(t)
			b := p.capture(t)
			p.s.Add(tl2616Tail())
			logPath := store.SessionEventLog(p.path)
			switch tc.name {
			case "missing-writer":
				p.s.ClearWriteAuthority()
			case "competing-generation":
				if err := p.auth.Writer().Bind(NewSession(""), NextSessionWriteGeneration()); err != nil {
					t.Fatal(err)
				}
			case "truncated-view":
				p.s.tailTruncated = true
			case "repair":
				p.s.eventLogDamaged = true
			case "shortened-log":
				if err := os.Truncate(logPath, p.base.logTail-1); err != nil {
					t.Fatal(err)
				}
			case "same-size-replacement", "same-size-in-place", "changed-checkpoint":
				if tc.name == "changed-checkpoint" {
					logPath = p.path
				}
				info, err := os.Stat(logPath)
				if err != nil {
					t.Fatal(err)
				}
				raw := mustReadFile(t, logPath)
				if tc.name == "same-size-replacement" {
					if err := os.Rename(logPath, logPath+".previous"); err != nil {
						t.Fatal(err)
					}
				} else {
					raw = strings.Replace(raw, "private-prompt", "changed-prompt", 1)
				}
				if err := os.WriteFile(logPath, []byte(raw), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(logPath, info.ModTime(), info.ModTime()); err != nil {
					t.Fatal(err)
				}
			case "index-revision", "index-digest", "index-count", "below-record-cap", "record-cap":
				idx, err := readSessionEventIndex(p.path)
				if err != nil || idx == nil {
					t.Fatalf("seed event index: %v", err)
				}
				switch tc.name {
				case "index-revision":
					idx.Revision++
				case "index-digest":
					idx.ContentDigest = "different"
				case "index-count":
					idx.MessageCount++
				case "below-record-cap":
					idx.MessageCount = 190477
				case "record-cap":
					idx.MessageCount = 190478 // floor(count * 1.05) first exceeds 200000
				}
				raw, err := json.Marshal(idx)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(store.SessionEventIndex(p.path), raw, 0o600); err != nil {
					t.Fatal(err)
				}
			case "stale-checkpoint":
				future := time.Now().Add(time.Minute)
				if err := os.Chtimes(p.path, future, future); err != nil {
					t.Fatal(err)
				}
			case "interrupted-commit":
				_, restore := crashAt(t, "wal-append", logPath)
				defer restore()
				if saveCrashing(func() { _ = p.s.SaveRewrite(p.path) }) == nil {
					t.Fatal("expected interruption after ledger reservation")
				}
			}
			if got := p.observe(sessionSaveRewrite, p.s.Snapshot()); got != tc.want {
				t.Fatalf("decision=%s want=%s", got, tc.want)
			}
			want := tc.want
			if want == "wal-bytes" || want == "checkpoint-bytes" {
				want = "edges"
			}
			if got := p.bounded(t.Context(), b, sessionSaveRewrite, defaultSessionReplayLimits); got != want {
				t.Fatalf("bounded=%s want=%s", got, want)
			}
		})
	}
}

func TestTL2616ForcedCleanup(t *testing.T) {
	p := newTL2616Trial(t, tl2616History())
	p.publishCursor(t)
	msgs := p.s.Snapshot()
	msgs[1].Content = "redacted"
	p.s.Rewrite(msgs, "redact")
	if got := p.observe(sessionSaveRewriteCompact, msgs); got != "other-mode" {
		t.Fatalf("compact decision=%s", got)
	}
	if err := p.s.SaveRewriteCompact(p.path); err != nil {
		t.Fatal(err)
	}
	p.checkCursorChange(t, msgs)
	events := readSessionEventsForTest(t, p.path)
	if len(events) != 1 || events[0].Type != sessionEventTypeReplace || events[0].Reason != "rewrite-compact" ||
		!reflect.DeepEqual(events[0].Messages, msgs) {
		t.Fatal("forced cleanup did not leave exactly the redacted snapshot")
	}
	for _, path := range []string{p.path, store.SessionEventLog(p.path)} {
		if strings.Contains(mustReadFile(t, path), "private-prompt") {
			t.Fatal("removed content still present")
		}
	}
}

func TestTL2616FoldAtRecordCapPreservesTrigger(t *testing.T) {
	t.Setenv(SessionLogSchemaEnv, "v1")
	p := newTL2616Trial(t, tl2616History())
	p.publishCursor(t)
	idx, err := readSessionEventIndex(p.path)
	if err != nil || idx == nil {
		t.Fatalf("seed event index: %v", err)
	}
	idx.MessageCount = 190478
	data, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.SessionEventIndex(p.path), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if !sessionEventIndexNearCap(p.path) {
		t.Fatal("fixture missed the record trigger")
	}
	p.s.Add(tl2616Tail())
	want := p.s.Snapshot()
	if err := p.s.SaveSnapshot(p.path); err != nil {
		t.Fatal(err)
	}
	p.checkCursorChange(t, want)
	events := readSessionEventsForTest(t, p.path)
	if len(events) != 1 || events[0].Type != sessionEventTypeReplace ||
		events[0].Revision != p.base.revision+1 || events[0].BaseRevision != p.base.revision {
		t.Fatalf("invalid event chain after record fold (count=%d)", len(events))
	}
	// A second full rewrite used to overwrite the record trigger with "compact".
	if got := events[0].Reason; got != "compact-records" {
		t.Fatalf("record fold was overwritten: reason=%q", got)
	}
	idx, err = readSessionEventIndex(p.path)
	if err != nil || idx == nil || idx.MessageCount != len(want) ||
		idx.Revision != events[0].Revision || idx.ContentDigest != events[0].ContentDigest ||
		idx.LogSize != sessionEventLogSize(p.path) {
		t.Fatalf("event index mismatch: %v", err)
	}
	loaded, err := LoadSession(p.path)
	if err != nil || !reflect.DeepEqual(loaded.Snapshot(), want) {
		t.Fatalf("replayed messages differ: %v", err)
	}
	checkpoint, err := loadSessionMessagesFromJSONL(p.path, nil)
	if err != nil || !reflect.DeepEqual(checkpoint, want) {
		t.Fatalf("checkpoint differs: %v", err)
	}
}

func tl2616LargeHistory(images bool) []provider.Message {
	msgs := tl2616History()
	// Hold the total payload nearly constant, shifting 3056 * 5000 bytes
	// between ordinary text and size-only inline user/tool image strings.
	body := strings.Repeat("x", 8750)
	if images {
		msgs[1].Images[0] = "data:image/png;base64," + strings.Repeat("A", 8_400_000)
		msgs[3].Images[0] = "data:image/png;base64," + strings.Repeat("B", 6_880_000)
		body = body[:3750]
	} else {
		msgs[1].Images, msgs[3].Images = nil, nil
	}
	for len(msgs) < 3061 {
		msgs = append(msgs, provider.Message{Role: provider.RoleAssistant, ID: fmt.Sprint(len(msgs)), CreatedAt: 104, Content: body})
	}
	return msgs
}

func BenchmarkTL2616StrictPrefix(b *testing.B) {
	msgs := tl2616LargeHistory(true)
	original := newTL2616Trial(b, msgs)
	control := newTL2616Trial(b, msgs)
	original.s.Add(tl2616Tail())
	control.s.Add(tl2616Tail())
	next := original.s.Snapshot()
	start := time.Now()
	decision := original.observe(sessionSaveRewrite, next)
	observeTime := time.Since(start)
	if decision != "candidate" {
		b.Fatalf("shadow decision = %s", decision)
	}
	// 复用落地后，同一份纯追加内容的 rewrite 保存自己就会落 append 记录；
	// replace 对照臂改为真改写（旧消息换文），衡量「必须整份重带」的成本。
	// 显式拷贝外层切片：Snapshot 的外层拷贝与 next 共享底层数组，原地改会
	// 连带污染 control 臂的期望快照。
	edited := append([]provider.Message(nil), next...)
	edited[1].Content = "edited"
	original.s.Rewrite(edited, "bench-edit")
	wantReplace := original.s.Snapshot()
	start = time.Now()
	replaceBytes := original.save(b, false)
	replaceTime := time.Since(start)
	start = time.Now()
	appendBytes := control.save(b, true)
	appendTime := time.Since(start)
	if appendBytes >= replaceBytes {
		b.Fatalf("append=%d replace=%d", appendBytes, replaceBytes)
	}
	for _, p := range []*tl2616Trial{original, control} {
		expected := next
		if p == original {
			expected = wantReplace
		}
		replay, err := replaySessionEventLog(store.SessionEventLog(p.path))
		if err != nil || replay.damaged || replay.records != 2 || replay.lastRevision != p.base.revision+1 ||
			!reflect.DeepEqual(replay.msgs, expected) {
			b.Fatalf("large WAL readback: records=%d damaged=%v err=%v", replay.records, replay.damaged, err)
		}
	}
	for b.Loop() {
		if !tl2616StrictPrefix(next, original.seed.msgs) {
			b.Fatal("changed prefix")
		}
	}
	b.ReportMetric(float64(original.replayTime.Microseconds()), "us/seed-replay")
	b.ReportMetric(float64(observeTime.Microseconds()), "us/observation")
	b.ReportMetric(float64(replaceTime.Microseconds()), "us/replace-save")
	b.ReportMetric(float64(appendTime.Microseconds()), "us/append-save")
	tl2616ReportBytes(b, original.seed.msgs, replaceBytes, appendBytes)
}

func tl2616ReportBytes(b *testing.B, prefix []provider.Message, replaceBytes, appendBytes int64) {
	var content, userImages, toolImages int
	for _, m := range prefix {
		content += len(m.Content)
		for _, image := range m.Images {
			switch m.Role {
			case provider.RoleUser:
				userImages += len(image)
			case provider.RoleTool:
				toolImages += len(image)
			}
		}
	}
	b.ReportMetric(float64(replaceBytes), "B/replace")
	b.ReportMetric(float64(appendBytes), "B/append")
	b.ReportMetric(float64(replaceBytes-appendBytes), "B/saved")
	b.ReportMetric(float64(content), "B/content")
	b.ReportMetric(float64(userImages), "B/user-images")
	b.ReportMetric(float64(toolImages), "B/tool-images")
}
