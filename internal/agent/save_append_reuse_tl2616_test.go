package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2616 端到端边界矩阵（调研报告 §3「不能越过的测试边界」在真实保存流上的
// 落地）：报告 §3 步骤 3 的追加复用改变 SaveRewrite 的落盘形态，每个边界用
// 例都按「读回消息、版本与检查点、侧车校验、上下文前缀、历史图像可用性」
// 逐项对比。种子、观察器、游标与侧车工具复用 shadow 阶段的 harness。

// tl2616ReplaceRecordBytes projects the bytes a full replace record would
// carry for msgs — the counterfactual the append reuse must beat.
func tl2616ReplaceRecordBytes(msgs []provider.Message, baseRevision int64) int64 {
	buf, err := json.Marshal(sessionEventRecord{
		SchemaVersion: sessionEventSchemaVersion,
		Type:          sessionEventTypeReplace,
		Revision:      baseRevision + 1,
		BaseRevision:  baseRevision,
		Messages:      msgs,
	})
	if err != nil {
		return 0
	}
	return int64(len(buf)) + 1
}

// tl2616PayloadBytes separates a transcript payload into the three categories
// the 调研 §2 Q2 measured: ordinary text vs the user/tool inline image strings
// that dominate the duplicated carry.
func tl2616PayloadBytes(msgs []provider.Message) (text, userImages, toolImages int64) {
	for _, m := range msgs {
		text += int64(len(m.Content)) + int64(len(m.RawContent))
		for _, image := range m.Images {
			switch m.Role {
			case provider.RoleUser:
				userImages += int64(len(image))
			case provider.RoleTool:
				toolImages += int64(len(image))
			}
		}
	}
	return text, userImages, toolImages
}

// tl2616VerifyCommit asserts the post-save contract every boundary case must
// satisfy: replayed messages, the checkpoint anchor, the ledger identity, the
// event index and the display index all describe exactly want.
func tl2616VerifyCommit(t *testing.T, p *tl2616Trial, want []provider.Message) {
	t.Helper()
	loaded, err := LoadSession(p.path)
	if err != nil || !reflect.DeepEqual(loaded.Snapshot(), want) {
		t.Fatalf("reloaded messages differ: %v", err)
	}
	checkpoint, err := loadSessionMessagesFromJSONL(p.path, nil)
	if err != nil || !reflect.DeepEqual(checkpoint, want) {
		t.Fatalf("checkpoint differs: %v", err)
	}
	identity, known, err := SessionContentIdentity(p.path)
	if err != nil || !known || !identity.RevisionKnown || identity.Digest != snapshotDigest(t, loaded) {
		t.Fatalf("identity differs: known=%v err=%v", known, err)
	}
	idx, err := readSessionEventIndex(p.path)
	if err != nil || idx == nil || idx.Revision != identity.Revision || idx.ContentDigest != identity.DigestHex ||
		idx.MessageCount != len(want) || idx.LogSize != sessionEventLogSize(p.path) {
		t.Fatalf("event index mismatch: %v", err)
	}
	info, err := os.Stat(p.path)
	if err != nil {
		t.Fatal(err)
	}
	display, err := LoadSessionDisplayIndex(store.SessionDisplayIndex(p.path))
	if err != nil || !ValidateSessionDisplayIndex(display, identity.Revision, true, identity.Digest, info.Size()) {
		t.Fatalf("display index differs: %v", err)
	}
}

// TestTL2616OwnedRewriteAppendRoundTrip is the hero case: a rewrite-mode save
// whose history is strictly identical plus a non-empty tail lands one append
// record instead of re-carrying the whole transcript, and every reader
// (replay, checkpoint, ledger, display index, context sidecar, user history,
// cursor) agrees with the old replace path's read-back.
func TestTL2616OwnedRewriteAppendRoundTrip(t *testing.T) {
	p := newTL2616Trial(t, tl2616History())
	p.publishCursor(t)
	sidecar := saveTL2107Sidecar(t, p.path, p.seed.msgs, len(p.seed.msgs), "")
	p.s.Add(tl2616Tail())
	next := p.s.Snapshot()
	if got := p.observe(sessionSaveRewrite, next); got != "candidate" {
		t.Fatalf("shadow decision=%s", got)
	}
	replaceProjection := tl2616ReplaceRecordBytes(next, p.base.revision)
	if err := p.s.SaveRewrite(p.path); err != nil {
		t.Fatal(err)
	}
	growth := sessionEventLogSize(p.path) - p.base.logTail
	events := readSessionEventsForTest(t, p.path)
	if len(events) != 2 || events[1].Type != sessionEventTypeAppend ||
		events[1].BaseRevision != p.base.revision || events[1].Revision != p.base.revision+1 {
		t.Fatalf("event chain after reuse: %d records, last=%+v", len(events), events[len(events)-1])
	}
	if growth <= 0 || growth >= replaceProjection {
		t.Fatalf("append growth=%d must beat the replace projection=%d", growth, replaceProjection)
	}
	t.Logf("tl2616 reuse: append=%dB replace-projection=%dB saved=%dB (%.0fx smaller)",
		growth, replaceProjection, replaceProjection-growth, float64(replaceProjection)/float64(growth))
	// The old seed cursor must miss (the log grew) and a refreshed cursor must
	// serve the same transcript — run it before any LoadSession republishes.
	p.checkCursorChange(t, next)
	tl2616VerifyCommit(t, p, next)
	if !bytes.Equal(sidecar, []byte(mustReadFile(t, ContextStatePath(p.path)))) {
		t.Fatal("covered-prefix context sidecar was disturbed by the reuse append")
	}
	state, ok, err := LoadCompactionState(p.path)
	if err != nil || !ok || projectionInvalidReason(state, next) != projectionFailNone {
		t.Fatalf("context sidecar invalid after reuse: ok=%v err=%v", ok, err)
	}
	users, err := LoadSessionUserMessages(p.path)
	if err != nil || len(users) != 2 || users[1].At.UnixMilli() != tl2616Tail().CreatedAt {
		t.Fatalf("user history differs: %v", err)
	}
	seed := p.seed.msgs
	if next[1].Images[0] != seed[1].Images[0] || next[3].Images[0] != seed[3].Images[0] {
		t.Fatal("seeded user/tool images must survive the reuse append unchanged")
	}
}

// TestTL2616OwnedRewriteStrictCounterexamples is the mandated counter-example
// suite: every shape below relaxes into "pure tail addition" under the
// identity fold while the digest still moves (an old-message edit plus a new
// tail). A lenient implementation would land an append record and keep the OLD
// stored prefix on disk, so the read-back would diverge from the live history
// — exactly the failure mode that must stay impossible. Each case must keep
// the original replace write and round-trip its edit.
func TestTL2616OwnedRewriteStrictCounterexamples(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(p *tl2616Trial) []provider.Message
	}{
		{"renumber-plus-tail", func(p *tl2616Trial) []provider.Message {
			// 编号在转写身份之外：放宽比较看不见它，而摘要因尾部确实移动——
			// 只有逐字段严格比较能把这条从纯追加里分辨出来。
			msgs := p.s.Snapshot()
			msgs[1].ID = "renumbered"
			msgs = append(msgs, tl2616Tail())
			p.s.Rewrite(msgs, "renumber-and-tail")
			return p.s.Snapshot()
		}},
		{"restamp-plus-tail", func(p *tl2616Trial) []provider.Message {
			msgs := p.s.Snapshot()
			msgs[1].CreatedAt++
			msgs = append(msgs, tl2616Tail())
			p.s.Rewrite(msgs, "restamp-and-tail")
			return p.s.Snapshot()
		}},
		{"tool-result", func(p *tl2616Trial) []provider.Message {
			msgs := p.s.Snapshot()
			msgs[3].Content = "changed result"
			msgs = append(msgs, tl2616Tail())
			p.s.Rewrite(msgs, "tool-result-and-tail")
			return p.s.Snapshot()
		}},
		{"tool-state", func(p *tl2616Trial) []provider.Message {
			msgs := p.s.Snapshot()
			msgs[3].ToolRunState = provider.ToolRunFailed
			msgs = append(msgs, tl2616Tail())
			p.s.Rewrite(msgs, "tool-state-and-tail")
			return p.s.Snapshot()
		}},
		{"user-image", func(p *tl2616Trial) []provider.Message {
			msgs := p.s.Snapshot()
			msgs[1].Images = []string{"data:image/png;base64,dXNlci1zd2Fw"}
			msgs = append(msgs, tl2616Tail())
			p.s.Rewrite(msgs, "user-image-and-tail")
			return p.s.Snapshot()
		}},
		{"tool-image", func(p *tl2616Trial) []provider.Message {
			msgs := p.s.Snapshot()
			msgs[3].Images = []string{"data:image/png;base64,dG9vbC1zd2Fw"}
			msgs = append(msgs, tl2616Tail())
			p.s.Rewrite(msgs, "tool-image-and-tail")
			return p.s.Snapshot()
		}},
		{"raw-content", func(p *tl2616Trial) []provider.Message {
			msgs := p.s.Snapshot()
			msgs[1].RawContent = "original"
			msgs = append(msgs, tl2616Tail())
			p.s.Rewrite(msgs, "raw-content-and-tail")
			return p.s.Snapshot()
		}},
		{"zero-time-tail", func(p *tl2616Trial) []provider.Message {
			tail := tl2616Tail()
			tail.CreatedAt = 0
			p.s.Add(tail)
			return p.s.Snapshot()
		}},
		// 空 ID 尾部的门槛由 shadow 决策面覆盖（save_writer_tail_shadow 的
		// missing-id 用例）：Add/Rewrite 会为空 ID 补号，该形态经公开变更口
		// 不可达，而直写的空 ID 在加载期会被补号、读回不再是写入原文，端到
		// 端断言无从成立——门槛本身保持防线纵深。
		{"rewind-shorter", func(p *tl2616Trial) []provider.Message {
			// 撤回到工具调用对之后的边界：截在调用对中间会触发加载期 dangling
			// tool_calls 修复，读回就不再是写入的原文（那是修复语义，不是保存
			// 语义）。撤回仍必须走整份 replace。
			msgs := p.s.Snapshot()[:4]
			p.s.Rewrite(msgs, "rewind")
			return p.s.Snapshot()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTL2616Trial(t, tl2616History())
			p.publishCursor(t)
			want := tc.edit(p)
			if err := p.s.SaveRewrite(p.path); err != nil {
				t.Fatal(err)
			}
			events := readSessionEventsForTest(t, p.path)
			if len(events) != 2 || events[1].Type != sessionEventTypeReplace {
				t.Fatalf("declined reuse must keep the replace write: %d records, last type=%s",
					len(events), events[len(events)-1].Type)
			}
			// The old cursor must miss before any LoadSession republishes it.
			p.checkCursorChange(t, want)
			tl2616VerifyCommit(t, p, want)
		})
	}
}

// TestTL2616OwnedRewriteIdentityInvisibleEdits documents the preserved digest
// semantics: numbering and per-message times sit OUTSIDE transcript identity
// (messageForSessionIdentity), so a rewrite-mode save of a renumbered or
// restamped history is the same up-to-date no-op it has always been — the
// reuse change neither turns it into an append nor makes it rewrite.
func TestTL2616OwnedRewriteIdentityInvisibleEdits(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(p *tl2616Trial)
	}{
		{"renumber-id", func(p *tl2616Trial) {
			msgs := p.s.Snapshot()
			msgs[1].ID = "renumbered"
			p.s.Rewrite(msgs, "renumber")
		}},
		{"restamp-time", func(p *tl2616Trial) {
			msgs := p.s.Snapshot()
			msgs[1].CreatedAt++
			p.s.Rewrite(msgs, "restamp")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTL2616Trial(t, tl2616History())
			p.publishCursor(t)
			tc.edit(p)
			before := sessionEventLogSize(p.path)
			if err := p.s.SaveRewrite(p.path); err != nil {
				t.Fatal(err)
			}
			if grew := sessionEventLogSize(p.path) - before; grew != 0 {
				t.Fatalf("identity-invisible edit must stay a no-op, grew %d bytes", grew)
			}
			if events := readSessionEventsForTest(t, p.path); len(events) != 1 {
				t.Fatalf("identity-invisible edit must not land events: %d records", len(events))
			}
			loaded, err := LoadSession(p.path)
			if err != nil || !reflect.DeepEqual(loaded.Snapshot(), p.seed.msgs) {
				t.Fatalf("disk must keep the stored prefix: %v", err)
			}
		})
	}
}

// TestTL2616OwnedRewriteNoOpAndForkContinuation covers the two remaining
// shapes: a rewrite-mode save whose content did not change is the same no-op
// as before, and a forked session (lineage meta set) whose history extends the
// disk transcript is a pure append — fork continuation never rewrote history.
func TestTL2616OwnedRewriteNoOpAndForkContinuation(t *testing.T) {
	p := newTL2616Trial(t, tl2616History())
	p.publishCursor(t)
	before := sessionEventLogSize(p.path)
	if err := p.s.SaveRewrite(p.path); err != nil {
		t.Fatal(err)
	}
	if grew := sessionEventLogSize(p.path) - before; grew != 0 {
		t.Fatalf("identical rewrite must be a no-op, grew %d bytes", grew)
	}
	if events := readSessionEventsForTest(t, p.path); len(events) != 1 {
		t.Fatalf("identical rewrite must not land events: %d records", len(events))
	}
	if err := UpdateBranchMeta(p.path, false, func(meta *BranchMeta) error {
		meta.ParentID = "parent"
		meta.ForkMessageIndex = 2
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p.s.Add(tl2616Tail())
	want := p.s.Snapshot()
	if err := p.s.SaveRewrite(p.path); err != nil {
		t.Fatal(err)
	}
	events := readSessionEventsForTest(t, p.path)
	if len(events) != 2 || events[1].Type != sessionEventTypeAppend {
		t.Fatalf("fork continuation with an identical prefix must reuse the append: %+v", events)
	}
	tl2616VerifyCommit(t, p, want)
}

// TestTL2616OwnedRewriteShortenedLog covers log shortening. A missing trailing
// newline still classifies as an append (the record itself decodes); real tail
// damage must fold one repair replace and still round-trip the live history.
func TestTL2616OwnedRewriteShortenedLog(t *testing.T) {
	t.Run("trailing-newline", func(t *testing.T) {
		p := newTL2616Trial(t, tl2616History())
		p.publishCursor(t)
		p.s.Add(tl2616Tail())
		want := p.s.Snapshot()
		logPath := store.SessionEventLog(p.path)
		if err := os.Truncate(logPath, p.base.logTail-1); err != nil {
			t.Fatal(err)
		}
		if err := p.s.SaveRewrite(p.path); err != nil {
			t.Fatal(err)
		}
		tl2616VerifyCommit(t, p, want)
	})
	t.Run("torn-record", func(t *testing.T) {
		p := newTL2616Trial(t, tl2616History())
		p.publishCursor(t)
		p.s.Add(tl2616Tail())
		want := p.s.Snapshot()
		logPath := store.SessionEventLog(p.path)
		if err := os.Truncate(logPath, p.base.logTail-32); err != nil {
			t.Fatal(err)
		}
		if err := p.s.SaveRewrite(p.path); err != nil {
			t.Fatal(err)
		}
		// 探针预修复（截到 lastGoodEnd）与 damaged 路径都会把日志收敛成一条
		// 原子 replace（reason 分别为 snapshot / repair）；硬断言是单条记录、
		// 类型 replace、读回与全部侧车一致。
		events := readSessionEventsForTest(t, p.path)
		if len(events) != 1 || events[0].Type != sessionEventTypeReplace {
			t.Fatalf("torn log must heal into one atomic replace: %d records", len(events))
		}
		p.checkCursorChange(t, want)
		tl2616VerifyCommit(t, p, want)
	})
}

// TestTL2616OwnedRewriteCompetingWriterDeclines pins the competing-writer
// boundary: once another session owns the writer, the save must decline
// closed and land nothing.
func TestTL2616OwnedRewriteCompetingWriterDeclines(t *testing.T) {
	p := newTL2616Trial(t, tl2616History())
	p.publishCursor(t)
	p.s.Add(tl2616Tail())
	before := sessionEventLogSize(p.path)
	if err := p.auth.Writer().Bind(NewSession(""), NextSessionWriteGeneration()); err != nil {
		t.Fatal(err)
	}
	if err := p.s.SaveRewrite(p.path); err == nil {
		t.Fatal("a rebound writer must decline the save")
	}
	if grew := sessionEventLogSize(p.path) - before; grew != 0 {
		t.Fatalf("declined save must not write: %d bytes", grew)
	}
	if events := readSessionEventsForTest(t, p.path); len(events) != 1 {
		t.Fatalf("declined save must not land events: %d records", len(events))
	}
}

// TestTL2616OwnedRewriteInterruptedAppendRetries covers the crash boundary:
// the reuse append reserves the ledger revision, crashes at the WAL append,
// and the same-writer retry still lands the append with a consistent ledger.
func TestTL2616OwnedRewriteInterruptedAppendRetries(t *testing.T) {
	p := newTL2616Trial(t, tl2616History())
	p.publishCursor(t)
	p.s.Add(tl2616Tail())
	want := p.s.Snapshot()
	logPath := store.SessionEventLog(p.path)
	_, restore := crashAt(t, "wal-append", logPath)
	crash := saveCrashing(func() { _ = p.s.SaveRewrite(p.path) })
	restore()
	if crash == nil {
		t.Fatal("expected the interruption at the WAL append")
	}
	if events := readSessionEventsForTest(t, p.path); len(events) != 1 {
		t.Fatalf("interrupted commit must not land its record: %d records", len(events))
	}
	if err := p.s.SaveRewrite(p.path); err != nil {
		t.Fatalf("same-writer retry after the reservation: %v", err)
	}
	events := readSessionEventsForTest(t, p.path)
	if len(events) != 2 || events[1].Type != sessionEventTypeAppend {
		t.Fatalf("retry must land the reuse append: %+v", events)
	}
	// 中断前的保存已把账本预留到 base+1，重试在其上再进一位并落 append——
	// 这与既有快照重试语义相同（TestWriterTailRetryAfterPreWALReservation）：
	// WAL 与账本已一致、LoadSession 读回完整，而随机读检查点/显示索引/游标
	// 锚滞后一拍，由既有后台修复通道收敛。断言因此止于 WAL 真相与账本一致。
	loaded, err := LoadSession(p.path)
	if err != nil || !reflect.DeepEqual(loaded.Snapshot(), want) {
		t.Fatalf("reloaded messages differ: %v", err)
	}
	identity, known, err := SessionContentIdentity(p.path)
	if err != nil || !known || !identity.RevisionKnown || identity.Digest != snapshotDigest(t, loaded) {
		t.Fatalf("identity differs: known=%v err=%v", known, err)
	}
}

// TestTL2616OwnedAppendReuseMetrics pins the 旁路统计 wiring: the eligibility
// scan is counted on both sides, granted appends carry their byte accounting,
// and a declined strict check lands in the decline counter.
func TestTL2616OwnedAppendReuseMetrics(t *testing.T) {
	p := newTL2616Trial(t, tl2616History())
	p.s.Add(tl2616Tail())
	scans := sessionOwnedAppendReuseScans.Load()
	grants := sessionOwnedAppendReuseGrants.Load()
	if err := p.s.SaveRewrite(p.path); err != nil {
		t.Fatal(err)
	}
	if got := sessionOwnedAppendReuseScans.Load(); got != scans+1 {
		t.Fatalf("scan counter %d -> %d", scans, got)
	}
	if got := sessionOwnedAppendReuseGrants.Load(); got != grants+1 {
		t.Fatalf("grant counter %d -> %d", grants, got)
	}
	if appended := sessionOwnedAppendReuseBytes.Load(); appended <= 0 {
		t.Fatalf("granted append bytes not accounted: %d", appended)
	}
	msgs := p.s.Snapshot()
	msgs[1].ID = "renumbered"
	msgs = append(msgs, tl2616Tail())
	p.s.Rewrite(msgs, "renumber-and-tail")
	declines := sessionOwnedAppendReuseDeclines.Load()
	scansBeforeDecline := sessionOwnedAppendReuseScans.Load()
	if err := p.s.SaveRewrite(p.path); err != nil {
		t.Fatal(err)
	}
	if got := sessionOwnedAppendReuseScans.Load(); got != scansBeforeDecline+1 {
		t.Fatalf("decline scan counter %d -> %d", scansBeforeDecline, got)
	}
	if got := sessionOwnedAppendReuseDeclines.Load(); got != declines+1 {
		t.Fatalf("decline counter %d -> %d", declines, got)
	}
}

// TestTL2616FoldAtRecordCapLargeSampleOnce is the 报告 §3 步骤 4 large-sample
// check: at the critical record-cap index the near-cap branch must perform
// exactly ONE atomic fold on both save shapes that can reach it, preserving
// the compact-records reason, keeping the event index in sync, invalidating
// the cursor exactly once, and carrying every stored byte (text, user images,
// tool images) exactly once in the folded record.
func TestTL2616FoldAtRecordCapLargeSampleOnce(t *testing.T) {
	for _, arm := range []struct {
		name string
		save func(*Session, string) error
	}{
		{"snapshot", (*Session).SaveSnapshot},
		{"rewrite", (*Session).SaveRewrite},
	} {
		t.Run(arm.name, func(t *testing.T) {
			p := newTL2616Trial(t, tl2616LargeHistory(true))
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
			if err := arm.save(p.s, p.path); err != nil {
				t.Fatal(err)
			}
			p.checkCursorChange(t, want)
			events := readSessionEventsForTest(t, p.path)
			if len(events) != 1 || events[0].Type != sessionEventTypeReplace ||
				events[0].Reason != "compact-records" ||
				events[0].Revision != p.base.revision+1 || events[0].BaseRevision != p.base.revision {
				t.Fatalf("critical branch must fold exactly once: %d records, last=%+v",
					len(events), events[len(events)-1])
			}
			idx, err = readSessionEventIndex(p.path)
			if err != nil || idx == nil || idx.MessageCount != len(want) ||
				idx.Revision != events[0].Revision || idx.ContentDigest != events[0].ContentDigest ||
				idx.LogSize != sessionEventLogSize(p.path) {
				t.Fatalf("event index out of sync after the fold: %v", err)
			}
			tl2616VerifyCommit(t, p, want)
			text, userImages, toolImages := tl2616PayloadBytes(events[0].Messages)
			wantText, wantUserImages, wantToolImages := tl2616PayloadBytes(want)
			if text != wantText || userImages != wantUserImages || toolImages != wantToolImages {
				t.Fatalf("fold composition differs: text %d/%d user %d/%d tool %d/%d",
					text, wantText, userImages, wantUserImages, toolImages, wantToolImages)
			}
			recordBytes := sessionEventLogSize(p.path)
			t.Logf("tl2616 large fold (%s): record=%dB text=%dB userImages=%dB toolImages=%dB",
				arm.name, recordBytes, text, userImages, toolImages)
		})
	}
}
