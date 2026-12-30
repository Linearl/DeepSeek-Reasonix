package store

import "testing"

func TestSessionSidecarLayout(t *testing.T) {
	const p = "/home/u/.reasonix/sessions/abc.jsonl"
	cases := []struct {
		name string
		got  string
		want string
	}{
		// .meta appends to the full path (historical layout); the rest replace .jsonl.
		{"meta", SessionMeta(p), p + ".meta"},
		{"goal-state", SessionGoalState(p), "/home/u/.reasonix/sessions/abc.goal-state.json"},
		{"todo-state", SessionTodoState(p), "/home/u/.reasonix/sessions/abc.todo-state.json"},
		{"event-log", SessionEventLog(p), "/home/u/.reasonix/sessions/abc.events.jsonl"},
		{"event-log-damaged", SessionEventLogDamaged(p), "/home/u/.reasonix/sessions/abc.events.jsonl.damaged"},
		{"turn-event-log", SessionTurnEventLog(p), "/home/u/.reasonix/sessions/abc.turns.jsonl"},
		{"turn-event-log-damaged", SessionTurnEventLogDamaged(p), "/home/u/.reasonix/sessions/abc.turns.jsonl.damaged"},
		{"event-index", SessionEventIndex(p), "/home/u/.reasonix/sessions/abc.event-index.json"},
		{"display-index", SessionDisplayIndex(p), "/home/u/.reasonix/sessions/abc.display-index.json"},
		{"conflict-log", SessionConflictLog(p), "/home/u/.reasonix/sessions/abc.conflicts.jsonl"},
		{"lock", SessionLockFile(p), p + ".lock"},
		{"lease-lock", SessionLeaseLock(p), p + ".lease.lock"},
		{"lease-info", SessionLeaseInfo(p), p + ".lease.json"},
		{"checkpoint", SessionCheckpointDir(p), "/home/u/.reasonix/sessions/abc.ckpt"},
		{"jobs", SessionJobsDir(p), "/home/u/.reasonix/sessions/abc.jobs"},
		{"inbox", SessionInboxDir(p), "/home/u/.reasonix/sessions/abc.inbox"},
		{"cleanup-pending", SessionCleanupPending(p), "/home/u/.reasonix/sessions/abc.cleanup-pending.json"},
		{"context", SessionContext(p), "/home/u/.reasonix/sessions/abc.context.json"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
}

func TestSessionSidecarEmptyPath(t *testing.T) {
	for _, fn := range []struct {
		name string
		f    func(string) string
	}{
		{"meta", SessionMeta},
		{"goal-state", SessionGoalState},
		{"todo-state", SessionTodoState},
		{"event-log", SessionEventLog},
		{"event-log-damaged", SessionEventLogDamaged},
		{"turn-event-log", SessionTurnEventLog},
		{"turn-event-log-damaged", SessionTurnEventLogDamaged},
		{"event-index", SessionEventIndex},
		{"display-index", SessionDisplayIndex},
		{"conflict-log", SessionConflictLog},
		{"lock", SessionLockFile},
		{"lease-lock", SessionLeaseLock},
		{"lease-info", SessionLeaseInfo},
		{"checkpoint", SessionCheckpointDir},
		{"jobs", SessionJobsDir},
		{"inbox", SessionInboxDir},
		{"cleanup-pending", SessionCleanupPending},
		{"context", SessionContext},
	} {
		if got := fn.f(""); got != "" {
			t.Errorf("%s(\"\") = %q, want empty", fn.name, got)
		}
	}
}

func TestIsSessionTranscriptName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"session.jsonl", true},
		{"session.events.jsonl", false},
		{"session.turns.jsonl", false},
		// tl2073 B1：历史大写拼写同判 sidecar（Windows 大小写不敏感 FS 上与真
		// sidecar 同文件，漏排会以主转录身份遮蔽父会话）。
		{"session.Turns.jsonl", false},
		{"session.conflicts.jsonl", false},
		{"session.repairlog.jsonl", false},
		{"session.guardian.jsonl", false},
		{"session.guardian.events.jsonl", false},
		// tl2127：快照拒绝止损转储（unsaved-*.unsaved-dump.jsonl）是诊断
		// 旁路不是会话——目录扫描面把它当主转录收养（legacy_unsaved-* 独立
		// 条目）泄漏进会话列表，IsSessionTranscriptName 必须显式排除。
		{"unsaved-mimo-v2.6-flash-20261208T223825.unsaved-dump.jsonl", false},
		{"session.unsaved-dump.jsonl", false},
		{"session.events.jsonl.damaged", false},
		{"session.jsonl.meta", false},
		{"notes.txt", false},
		{"", false},
	}
	for _, c := range cases {
		if got := IsSessionTranscriptName(c.name); got != c.want {
			t.Errorf("IsSessionTranscriptName(%q) = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestIsUnsavedDumpName (tl2127) pins the dump sidecar classifier against the
// suffix constant: the writer (control.dumpUnsavedTranscript) and the
// discovery exclusion must never drift apart in their spelling of
// ".unsaved-dump.jsonl".
func TestIsUnsavedDumpName(t *testing.T) {
	if !IsUnsavedDumpName("unsaved-mimo-v2.6-flash-20261208T223825" + SessionUnsavedDumpSuffix) {
		t.Fatal("a real field dump name must classify as an unsaved dump")
	}
	if !IsUnsavedDumpName("session" + SessionUnsavedDumpSuffix) {
		t.Fatal("the constructor-shaped dump name must classify as an unsaved dump")
	}
	for _, name := range []string{"session.jsonl", "session.unsaved-dump.json", "unsaved-dump.jsonl", ""} {
		if IsUnsavedDumpName(name) {
			t.Errorf("IsUnsavedDumpName(%q) = true, want false", name)
		}
	}
}

// TestIsLoadableSessionTranscriptName (tl1424) pins the LoadSession gate
// classification: primary transcripts AND the guardian companion transcript
// are loadable sessions; audit/derived sidecars (event / turn / conflict /
// repair logs) stay excluded, so task 1071's "a sidecar is never
// load-rewritten" intent survives the guardian allowance. Session-list
// discovery keeps using IsSessionTranscriptName — the companion must still
// classify as a non-transcript there and never surface as a session row.
func TestIsLoadableSessionTranscriptName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"session.jsonl", true},
		{"session.guardian.jsonl", true},
		{"session.repairlog.jsonl", false},
		{"session.events.jsonl", false},
		{"session.turns.jsonl", false},
		{"session.conflicts.jsonl", false},
		{"session.guardian.events.jsonl", false},
		{"session.guardian.cursor.json", false},
		{"notes.txt", false},
		{"", false},
	}
	for _, c := range cases {
		if got := IsLoadableSessionTranscriptName(c.name); got != c.want {
			t.Errorf("IsLoadableSessionTranscriptName(%q) = %v, want %v", c.name, got, c.want)
		}
	}
	// The load allowance must not leak into discovery classification.
	if IsSessionTranscriptName("session.guardian.jsonl") {
		t.Error("IsSessionTranscriptName(session.guardian.jsonl) = true — the guardian companion is loadable but must not surface in session lists")
	}
}

// TestIsSessionTranscriptNameRepairLogNoSidecar (task 1071) pins the
// classification that caused the original bug: the self-heal repair log
// (<stem>.repairlog.jsonl) must never classify as a transcript, so no
// downstream scan (desktop health, catalog reconcile, GC) ever derives
// display-index/meta/lock sidecars beside it, or rewrites it through the
// transcript save path.
func TestIsSessionTranscriptNameRepairLogNoSidecar(t *testing.T) {
	// A real repair-log name must not classify as a transcript.
	for _, name := range []string{
		"abc.repairlog.jsonl",
		"20260831-035608.215282300-deepseek-deepseek-v4-flash-vision-exp.repairlog.jsonl",
	} {
		if IsSessionTranscriptName(name) {
			t.Errorf("IsSessionTranscriptName(%q) = true, must be false — a repair log is a sidecar, not a transcript", name)
		}
	}

	// SessionSidecarFiles must list the repair log as a sidecar (so deleting
	// the session removes it) and must never derive a nested "transcript" name
	// from the repair log itself — nothing downstream can mistake the repair
	// log's own name or its derived sidecars for a session.
	const transcript = "/home/u/.reasonix/sessions/abc.jsonl"
	sawRepairLog := false
	for _, sidecar := range SessionSidecarFiles(transcript) {
		if sidecar == SessionRepairLog(transcript) {
			sawRepairLog = true
		}
		if IsSessionTranscriptName(sidecar) {
			t.Errorf("SessionSidecarFiles derived %q, which still classifies as a transcript — a sidecar must never re-enter transcript classification", sidecar)
		}
	}
	if !sawRepairLog {
		t.Error("SessionSidecarFiles does not list the repair log — deleting a session would leak its repair history")
	}
}

func TestSessionSidecarFiles(t *testing.T) {
	const p = "/home/u/.reasonix/sessions/abc.jsonl"
	got := SessionSidecarFiles(p)
	want := []string{
		p + ".meta",
		"/home/u/.reasonix/sessions/abc.goal-state.json",
		"/home/u/.reasonix/sessions/abc.todo-state.json",
		"/home/u/.reasonix/sessions/abc.events.jsonl",
		// tl 1172 L2: 归档态事件日志随会话删除/迁移，清单必须列它——漏列等于
		// 删会话时把 100MB 级历史留在盘上（泄漏「已删除」的对话）。
		"/home/u/.reasonix/sessions/abc.events.jsonl.zst",
		"/home/u/.reasonix/sessions/abc.events.jsonl.damaged",
		// tl 1174：归档态主转录（.jsonl.zst）也是会话拥有的字节——生产清单
		// 在 1174 就列了它，本期望清单漏更导致预存红（tl1442 包级跑批暴露）。
		"/home/u/.reasonix/sessions/abc.jsonl.zst",
		"/home/u/.reasonix/sessions/abc.turns.jsonl",
		"/home/u/.reasonix/sessions/abc.turns.jsonl.damaged",
		"/home/u/.reasonix/sessions/abc.event-index.json",
		"/home/u/.reasonix/sessions/abc.display-index.json",
		"/home/u/.reasonix/sessions/abc.conflicts.jsonl",
		"/home/u/.reasonix/sessions/abc.repairlog.jsonl",
		// tl1787 续作（tl1674b 补期望清单）：pre-repair 分叉拼接档案袋
		// （.splices.json）是纯元信息 sidecar——生产清单在 1787 续作已列它
		// （agent 层 TestSpliceLedgerRidesSessionSidecarInventory 同源钉），
		// 本期望清单漏更导致预存红（与 tl1442 的 1174 漏更同型）。
		"/home/u/.reasonix/sessions/abc.splices.json",
		// tl1652：改写归因日志（.rewritelog.jsonl）是会话拥有的审计侧车——
		// 漏列等于删会话时把归因史留在盘上（孤儿文件）。
		"/home/u/.reasonix/sessions/abc.rewritelog.jsonl",
		// tl1837：压缩/折叠关键读数（.compactmetrics.jsonl）是跨轮转的指标
		// 审计侧车——登记进清单后删除/换位/迁移三链随行，备份白名单同 commit
		// 补键（差集门禁钉两表）。
		"/home/u/.reasonix/sessions/abc.compactmetrics.jsonl",
		// tl1841（d1 扫描 G1+G6）：takeover 保全日志（.conflict-preserved.jsonl）
		// 是被弃侧消息的唯一副本所在——登记进清单后删除/换位/迁移三链随行，
		// 转正链配合归档白名单补键（同 commit）兑现「先归档后换位」。
		"/home/u/.reasonix/sessions/abc.conflict-preserved.jsonl",
		"/home/u/.reasonix/sessions/abc.recovery.json",
		"/home/u/.reasonix/sessions/abc.context.json",
		"/home/u/.reasonix/sessions/abc.pinned-context.json",
		// tl2171：读侧重放断点游标（.events-cursor.json）随家族走删除/还原/
		// 身份换位全链——纯派生缓存但漏登记=删会话残留孤儿游标（泄漏面）。
		// 归档白名单同 commit 补键（差集门禁钉两表）。
		"/home/u/.reasonix/sessions/abc.events-cursor.json",
	}
	if len(got) != len(want) {
		t.Fatalf("SessionSidecarFiles = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("SessionSidecarFiles[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if SessionSidecarFiles("") != nil {
		t.Error("SessionSidecarFiles(\"\") should be nil")
	}
}
