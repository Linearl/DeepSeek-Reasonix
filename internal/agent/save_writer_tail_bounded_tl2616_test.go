package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// Snapshot already copied the outer slice. Share immutable strings, detach
// every mutable leaf, and decline unfamiliar shapes rather than omit fields.
func tl2616Detach(v reflect.Value, depth int) bool {
	if depth > 24 || !v.CanSet() {
		return false
	}
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			if !tl2616Detach(v.Field(i), depth+1) {
				return false
			}
		}
	case reflect.Slice:
		if v.IsNil() {
			return true
		}
		dst := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		reflect.Copy(dst, v)
		v.Set(dst)
		if k := v.Type().Elem().Kind(); k == reflect.String || k == reflect.Uint8 {
			return true
		}
		for i := range v.Len() {
			if !tl2616Detach(v.Index(i), depth+1) {
				return false
			}
		}
	case reflect.Pointer:
		if v.IsNil() {
			return true
		}
		dst := reflect.New(v.Type().Elem())
		dst.Elem().Set(v.Elem())
		v.Set(dst)
		return tl2616Detach(v.Elem(), depth+1)
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int64, reflect.Uint64, reflect.Float64:
	default:
		return false
	}
	return true
}

type tl2616Edges struct {
	info os.FileInfo
	data []byte
}

func tl2616ReadEdges(path string) (tl2616Edges, error) {
	f, err := os.Open(path)
	if err != nil {
		return tl2616Edges{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return tl2616Edges{}, err
	}
	n := min(info.Size(), sessionEventProbeMaxBytes*2)
	data := make([]byte, n)
	head := min(n, sessionEventProbeMaxBytes)
	if _, err := f.ReadAt(data[:head], 0); err != nil {
		return tl2616Edges{}, err
	}
	if head < n {
		if _, err := f.ReadAt(data[head:], info.Size()-(n-head)); err != nil {
			return tl2616Edges{}, err
		}
	}
	return tl2616Edges{info, data}, nil
}

type tl2616Bounded struct {
	old             []provider.Message
	cursor          sessionEventCursor
	wal, checkpoint tl2616Edges
	display         [sha256.Size]byte
}

// Model a clean reader having already published a cursor. The full replay,
// file hashes and cursor publication are not operations of the bounded probe.
func (p *tl2616Trial) publishCursor(t testing.TB) {
	t.Helper()
	publishSessionEventCursor(t.Context(), store.SessionEventLog(p.path), p.seed, nil, digestString(p.base.digest))
}

func (p *tl2616Trial) checkCursorChange(t *testing.T, want []provider.Message) {
	t.Helper()
	logPath := store.SessionEventLog(p.path)
	ctx := t.Context()
	limits := defaultSessionReplayLimits
	h := newSessionTranscriptHasher()
	if _, err, served, outcome := sessionEventCursorResume(ctx, logPath, limits, h, nil); err != nil || served || outcome != cursorMissAnchorLog {
		t.Fatalf("old cursor: served=%v outcome=%s err=%v", served, outcome, err)
	}
	replay, err := replaySessionEventLogWithLimits(logPath, limits, h)
	if err != nil || replay.damaged || !reflect.DeepEqual(replay.msgs, want) {
		t.Fatalf("full replay after cursor miss: %v", err)
	}
	state, ok := h.marshalState()
	if !ok {
		t.Fatal("cannot export replay digest")
	}
	publishSessionEventCursor(ctx, logPath, replay, state, sessionTranscriptDigestHex(h))
	resumed := newSessionTranscriptHasher()
	got, err, served, outcome := sessionEventCursorResume(ctx, logPath, limits, resumed, nil)
	if err != nil || !served || outcome != "" || !reflect.DeepEqual(got.msgs, want) ||
		got.lastRevision != replay.lastRevision || sessionTranscriptDigestHex(resumed) != sessionTranscriptDigestHex(h) {
		t.Fatalf("refreshed cursor: served=%v outcome=%s err=%v", served, outcome, err)
	}
}

func (p *tl2616Trial) capture(t testing.TB) tl2616Bounded {
	t.Helper()
	logPath := store.SessionEventLog(p.path)
	cursor, err := loadSessionEventCursor(logPath)
	if err != nil || cursor.LastRevision != p.base.revision || cursor.ContentDigest != digestString(p.base.digest) ||
		cursor.NextOrdinal <= 0 || cursor.CollectionItems < 0 || cursor.LogSize != p.base.logTail ||
		cursor.NextOffset <= 0 || cursor.NextOffset > cursor.LogSize || !sessionEventLogTailIsWhitespace(logPath, cursor.NextOffset, cursor.LogSize) {
		t.Fatalf("invalid seed cursor: %v", err)
	}
	wal, err := tl2616ReadEdges(logPath)
	if err != nil || !wal.info.ModTime().Equal(cursor.LogModTime) || wal.info.Size() != cursor.LogSize {
		t.Fatalf("seed WAL: %v", err)
	}
	checkpoint, err := tl2616ReadEdges(p.path)
	if err != nil || !checkpoint.info.ModTime().Equal(cursor.CheckpointModTime) || checkpoint.info.Size() != cursor.CheckpointSize {
		t.Fatalf("seed checkpoint: %v", err)
	}
	display, err := os.ReadFile(store.SessionDisplayIndex(p.path))
	if err != nil {
		t.Fatal(err)
	}
	old := p.s.Snapshot()
	for i := range old {
		if !tl2616Detach(reflect.ValueOf(&old[i]).Elem(), 0) {
			t.Fatalf("unsupported seed at %d", i)
		}
	}
	return tl2616Bounded{old: old, cursor: *cursor, wal: wal, checkpoint: checkpoint, display: sha256.Sum256(display)}
}

func (e tl2616Edges) matches(path string) bool {
	now, err := tl2616ReadEdges(path)
	return err == nil && os.SameFile(e.info, now.info) && e.info.Size() == now.info.Size() &&
		e.info.ModTime().Equal(now.info.ModTime()) && bytes.Equal(e.data, now.data)
}

// A matching sample is not proof about bytes between the windows. Only the
// independent whole-file oracle can promote a tentative result in these tests.
func (p *tl2616Trial) bounded(ctx context.Context, b tl2616Bounded, mode sessionSaveMode, limits sessionReplayLimits) string {
	if mode != sessionSaveRewrite {
		return "other-mode"
	}
	next, version, rewrite := p.s.snapshotWithVersion()
	digest, size, ok := p.s.incrementalDigestAndSize(next, version, rewrite)
	if !ok {
		return "no-incremental-digest"
	}
	if reason := p.checkTail(mode, next, b.old, digest, size); reason != "" {
		return reason
	}
	meta, known, err := LoadBranchMeta(p.path)
	if err != nil || !known || meta.ID != BranchID(p.path) || meta.ParentID != "" || meta.ParentVersionID != "" ||
		meta.ForkTurn != 0 || meta.ForkMessageIndex != 0 || meta.EffectiveVersionKind() != VersionNormal ||
		meta.EffectiveVersionState() != VersionActive || meta.WriterID != SessionWriterID() || meta.WriterStartedAt != SessionWriterStartedAt() {
		return "lineage"
	}
	logPath := store.SessionEventLog(p.path)
	if !b.wal.matches(logPath) || !b.checkpoint.matches(p.path) {
		return "edges"
	}
	display, err := os.ReadFile(store.SessionDisplayIndex(p.path))
	if err != nil || sha256.Sum256(display) != b.display {
		return "display-bytes"
	}
	cursor, err := loadSessionEventCursor(logPath)
	if err != nil || *cursor != b.cursor {
		return "cursor"
	}
	if cursor.NextOrdinal >= int64(limits.maxRecords) || len(next) > limits.maxMessages {
		return "replay-limit"
	}
	tail := next[len(b.old):]
	raw, err := json.Marshal(tail)
	if err != nil {
		return "encoding"
	}
	if _, _, err := preflightSessionEventMessages(ctx, logPath, raw, len(b.old), cursor.CollectionItems, limits); err != nil {
		return "replay-limit"
	}
	for _, msg := range tail {
		line, err := json.Marshal(msg)
		if err != nil || len(line)+1 > sessionDisplayIndexMaxLineBytes {
			return "display-limit"
		}
	}
	// Use the longest fractional-second encoding and include the final newline.
	record, err := json.Marshal(sessionEventRecord{
		SchemaVersion: sessionEventSchemaVersion, Type: sessionEventTypeAppend,
		Revision: p.base.revision + 1, BaseRevision: p.base.revision, MessageIndex: len(b.old),
		Messages: tail, ContentDigest: digestString(digest), WriterID: SessionWriterID(), CreatedAt: time.Unix(0, 1).UTC(),
	})
	projected := cursor.LogSize + int64(len(record)) + 1
	if err != nil || projected > limits.maxBytes || projected > sessionReplayMaxBytesHard {
		return "replay-limit"
	}
	cfg := currentEventsRotation()
	if EventsLogAboveThreshold(projected, size, cfg.factor, cfg.capMB) {
		return "fold"
	}
	return "tentative"
}

func TestTL2616BoundedPrefixAndLimits(t *testing.T) {
	msgs := tl2616History()
	readOnly := true
	msgs[2].ToolCalls[0].ResolvedReadOnly = &readOnly
	msgs[3].ToolDiagnostic = json.RawMessage("[1]")
	p := newTL2616Trial(t, msgs)
	p.publishCursor(t)
	b := p.capture(t)
	check := func(want string, mode sessionSaveMode, limits sessionReplayLimits) {
		t.Helper()
		if got := p.bounded(t.Context(), b, mode, limits); got != want {
			t.Fatalf("bounded=%s want=%s", got, want)
		}
	}
	check("no-replace", sessionSaveRewrite, defaultSessionReplayLimits)
	tail := tl2616Tail()
	tail.Images = []string{"data:image/png;base64,AA=="}
	p.s.Add(tail)
	check("tentative", sessionSaveRewrite, defaultSessionReplayLimits)
	for _, mode := range []sessionSaveMode{sessionSaveSnapshot, sessionSaveToolCheckpoint, sessionSaveRewriteCompact} {
		check("other-mode", mode, defaultSessionReplayLimits)
	}
	for _, field := range []string{"messages", "records", "collection", "bytes"} {
		limits := defaultSessionReplayLimits
		switch field {
		case "messages":
			limits.maxMessages = len(b.old)
		case "records":
			limits.maxRecords = int(b.cursor.NextOrdinal)
		case "collection":
			limits.maxCollectionItems = b.cursor.CollectionItems
		case "bytes":
			limits.maxBytes = b.cursor.LogSize + 1
		}
		check("replay-limit", sessionSaveRewrite, limits)
	}
	// All three edits also change the shallow persisted view, without bumping
	// the version that protects the incremental digest.
	next := p.s.Snapshot()
	readOnly = false
	check("prefix", sessionSaveRewrite, defaultSessionReplayLimits)
	readOnly = true
	next[3].ToolDiagnostic[1] = '2'
	check("prefix", sessionSaveRewrite, defaultSessionReplayLimits)
	next[3].ToolDiagnostic[1] = '1'
	next[1].Images[0] = "changed"
	if !messagesHavePrefix(next, p.s.persistedMessages) || !reflect.DeepEqual(b.old, p.seed.msgs) {
		t.Fatal("fixture failed to separate shallow and frozen history")
	}
	check("prefix", sessionSaveRewrite, defaultSessionReplayLimits)
	next[1].Images[0] = b.old[1].Images[0]
	check("tentative", sessionSaveRewrite, defaultSessionReplayLimits)
	p.s.Rewrite(next, "rewind")
	check("no-incremental-digest", sessionSaveRewrite, defaultSessionReplayLimits)
}

func TestTL2616BoundedSidecars(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"fork", "lineage"},
		{"cursor-changed", "cursor"},
		{"display-changed", "display-bytes"},
		{"deferred-checkpoint", "baseline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTL2616Trial(t, tl2616History())
			p.publishCursor(t)
			b := p.capture(t)
			p.s.Add(tl2616Tail())
			switch tc.name {
			case "fork":
				if err := UpdateBranchMeta(p.path, false, func(meta *BranchMeta) error {
					meta.ParentID = "parent"
					meta.ForkMessageIndex = 2
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			case "cursor-changed":
				cursor := b.cursor
				cursor.NextOrdinal++
				raw, err := json.Marshal(cursor)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(sessionEventCursorPath(store.SessionEventLog(p.path)), raw, 0o600); err != nil {
					t.Fatal(err)
				}
			case "display-changed":
				path := store.SessionDisplayIndex(p.path)
				idx, err := LoadSessionDisplayIndex(path)
				if err != nil {
					t.Fatal(err)
				}
				idx.Entries[1].HasImages = false
				if err := WriteSessionDisplayIndex(path, idx); err != nil {
					t.Fatal(err)
				}
			case "deferred-checkpoint":
				if err := p.s.SaveToolCheckpoint(p.path, false); err != nil {
					t.Fatal(err)
				}
				p.base = p.s.persistState(p.path)
				if !p.base.projectionPending {
					t.Fatal("tool checkpoint did not defer its projection")
				}
				p.s.Add(provider.Message{Role: provider.RoleAssistant, ID: "later", Content: "ok", CreatedAt: 106})
			}
			if got := p.bounded(t.Context(), b, sessionSaveRewrite, defaultSessionReplayLimits); got != tc.want {
				t.Fatalf("bounded=%s want=%s", got, tc.want)
			}
		})
	}
}

func TestTL2616BoundedMiddleEditIsInvisible(t *testing.T) {
	for _, target := range []string{"wal", "checkpoint"} {
		t.Run(target, func(t *testing.T) {
			msgs := tl2616History()
			msgs[1].Content = strings.Repeat("a", 8192)
			msgs[4].Content = strings.Repeat("b", 8192)
			p := newTL2616Trial(t, msgs)
			p.publishCursor(t)
			b := p.capture(t)
			p.s.Add(tl2616Tail())
			logPath := store.SessionEventLog(p.path)
			path, stamp := logPath, b.wal.info
			if target == "checkpoint" {
				path, stamp = p.path, b.checkpoint.info
			}
			const key = "\"id\":\""
			offset := int64(strings.Index(mustReadFile(t, path), key+"result\"") + len(key))
			if offset < sessionEventProbeMaxBytes || offset >= stamp.Size()-sessionEventProbeMaxBytes {
				t.Fatal("edit must fall outside both windows")
			}
			f, err := os.OpenFile(path, os.O_WRONLY, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			_, writeErr := f.WriteAt([]byte("R"), offset)
			if err := f.Close(); err != nil || writeErr != nil {
				t.Fatalf("in-place edit: write=%v close=%v", writeErr, err)
			}
			if err := os.Chtimes(path, stamp.ModTime(), stamp.ModTime()); err != nil {
				t.Fatal(err)
			}
			if got := p.bounded(t.Context(), b, sessionSaveRewrite, defaultSessionReplayLimits); got != "tentative" {
				t.Fatalf("expected indistinguishable metadata, got %s", got)
			}
			if got := p.confirmFiles(); got != target+"-bytes" {
				t.Fatalf("full verification missed the edit: %s", got)
			}
			// Deliberately exercise the rejected choice in a disposable session.
			p.save(t, true)
			replay, err := replaySessionEventLog(logPath)
			if err != nil || replay.damaged || len(replay.msgs) != len(msgs)+1 {
				t.Fatalf("bad WAL replay: %v", err)
			}
			anchor, err := loadSessionMessagesFromJSONL(p.path, nil)
			if err != nil || len(anchor) != len(replay.msgs) || anchor[3].ID == replay.msgs[3].ID {
				t.Fatalf("unsafe append must expose the ID mismatch: %v", err)
			}
			walDigest, err := digestSessionMessages(replay.msgs)
			if err != nil {
				t.Fatal(err)
			}
			anchorDigest, err := digestSessionMessages(anchor)
			if err != nil || walDigest != anchorDigest || walDigest != snapshotDigest(t, p.s) {
				t.Fatalf("fixture must preserve all three identity digests: %v", err)
			}
		})
	}
}

func BenchmarkTL2616Bounded(b *testing.B) {
	for _, shape := range []string{"text", "images"} {
		for round := range 3 {
			b.Run(fmt.Sprintf("%s/%d", shape, round+1), func(b *testing.B) {
				msgs := tl2616LargeHistory(shape == "images")
				original := newTL2616Trial(b, msgs)
				control := newTL2616Trial(b, msgs)
				start := time.Now()
				control.publishCursor(b)
				publish := time.Since(start)
				start = time.Now()
				seal := control.capture(b)
				capture := time.Since(start)
				original.s.Add(tl2616Tail())
				control.s.Add(tl2616Tail())
				next := control.s.Snapshot()
				var replaceTime, probeTime, verifyTime, appendTime time.Duration
				var replaceBytes, appendBytes int64
				wantOriginal := next
				for _, appendOnly := range []bool{round%2 == 1, round%2 == 0} {
					start = time.Now()
					if !appendOnly {
						// 复用落地后，纯追加内容的 rewrite 保存自己就落 append；
						// replace 对照臂改为真改写（旧消息换文）。
						edited := original.s.Snapshot()
						edited[1].Content = "edited"
						original.s.Rewrite(edited, "bench-edit")
						wantOriginal = original.s.Snapshot()
						replaceBytes = original.save(b, false)
						replaceTime = time.Since(start)
						continue
					}
					got := control.bounded(b.Context(), seal, sessionSaveRewrite, defaultSessionReplayLimits)
					probeTime = time.Since(start)
					if got != "tentative" {
						b.Fatalf("bounded=%s", got)
					}
					start = time.Now()
					got = control.confirmFiles()
					verifyTime = time.Since(start)
					if got != "candidate" {
						b.Fatalf("full verification=%s", got)
					}
					start = time.Now()
					appendBytes = control.save(b, true)
					appendTime = time.Since(start)
				}
				if appendBytes >= replaceBytes {
					b.Fatalf("append=%d replace=%d", appendBytes, replaceBytes)
				}
				for _, p := range []*tl2616Trial{original, control} {
					expected := next
					if p == original {
						expected = wantOriginal
					}
					replay, err := replaySessionEventLog(store.SessionEventLog(p.path))
					if err != nil || replay.damaged || replay.records != 2 || replay.lastRevision != p.base.revision+1 ||
						!reflect.DeepEqual(replay.msgs, expected) {
						b.Fatalf("WAL mismatch: records=%d damaged=%v err=%v", replay.records, replay.damaged, err)
					}
					anchor, err := loadSessionMessagesFromJSONL(p.path, nil)
					if err != nil || !reflect.DeepEqual(anchor, expected) {
						b.Fatalf("checkpoint mismatch: %v", err)
					}
				}
				for b.Loop() {
					if !tl2616StrictPrefix(next, seal.old) {
						b.Fatal("frozen prefix mismatch")
					}
				}
				tl2616ReportBytes(b, seal.old, replaceBytes, appendBytes)
				b.ReportMetric(float64(len(seal.wal.data)+len(seal.checkpoint.data)), "B/windows")
				b.ReportMetric(float64(control.base.logTail+control.base.checkpointBytes), "B/verify")
				// The optimistic bound assumes an already available clean cursor.
				// Cold cost also charges its full replay, publication and both file hashes.
				warm := capture + probeTime + appendTime
				verified := warm + verifyTime + control.hashTime
				for label, d := range map[string]time.Duration{
					"capture": capture, "probe": probeTime, "verify": verifyTime, "seed-hashes": control.hashTime,
					"append": appendTime, "replace": replaceTime, "bounded": warm, "verified": verified,
					"cold": verified + control.replayTime + publish,
				} {
					b.ReportMetric(float64(d.Microseconds()), "us/"+label)
				}
			})
		}
	}
}
