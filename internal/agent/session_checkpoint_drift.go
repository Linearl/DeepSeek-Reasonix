package agent

import (
	"context"
	"encoding/hex"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"

	"reasonix/internal/store"
)

// tl2024: checkpoint 外部改动漂移检测（读侧防线，实验开关
// experimental_checkpoint_drift 默认关）。
//
// 背景（2026-12-04 15:03 现场，tl2003 交付报告）：用户手工合并只改了 .jsonl
// checkpoint（277 行），events.jsonl 未动；应用读路径全部重放事件日志（35
// 条），合并件自落盘起被权威源遮蔽，下一次保存把 checkpoint 重物化回事件
// 日志形态，277 行静默销毁，全程无提示。
//
// 判定（形态层，非内容层——tl2003 亲缘闸判例 #8294/#8457/tl1459 证明内容
// 亲缘不可分辨，本判定不引入任何内容亲缘比较；tl1459 三钉保护的「同
// revision+活体授权+内存态漂移」写不经此路：活体写发生时盘上 checkpoint 与
// 事件重放构造性相等，判定天然沉默）：
//
//	门0 路径屏障（tl2052，CodeQL go/path-injection #353/#354）：sessionPath/
//	    logPath 含 ".." 段 → 不判定（nil 静默，零 drift IO 不 panic；穿越串交
//	    既有 heal 链管辖——WinnerPath taint 链的入口屏障，tl1999/tl2021 同款）。
//	门1 开关关 → 不判定（任何 drift 专属 IO 都不发生，load 路径逐字节一致）。
//	门2 重放 damaged / 零记录 → 不判定（torn log 走既有 heal 链，修复优先）。
//	门3 快拒：display index sidecar 证明 checkpoint 自物化后未被触碰
//	    （TranscriptSize 相等且 checkpoint mtime 不晚于 index UpdatedAt）→
//	    不判定（稳态零解码成本；sidecar 缺失/延迟只退化为全判定，不多报）。
//	门4 解码 checkpoint → transcript digest == 重放 digest → 不判定。
//	    digest 漏斗=digestInputLine（tl1459F2 身份 fold），与全量/增量口径
//	    同一字节流；checkpoint 解码失败按损坏件处理走既有修复链，不判漂移。
//	门5 mtime 甄别：checkpoint mtime 不晚于 events.jsonl → 不判定（事件日志
//	    前进后的合法 stale checkpoint——append-only 保存经
//	    appendSessionDisplayReadModel 直接增量追加 checkpoint 或留旧，两种
//	    形态都被本门与门4 排除）。
//	判中 → slog.Warn + SessionCheckpointDrift 随 load 结果上浮（桌面读侧
//	    横幅，指引 docs-site/troubleshooting/session-merge.md 四步规程）。
//
// 写路径零触碰：本判定不阻断、不重写、不合并任何文件；下一次保存的重物化
// 行为保持原样（消灭的是「静默」，不是覆盖本身——fail-closed 属未立项的
// B 选项）。判定在 load 既有的 save-path 锁内运行，与 repair/promote 事务
// 天然串行，无新增锁。

// SessionCheckpointDrift is the tl2024 read-side verdict carried on a freshly
// loaded Session: the on-disk .jsonl checkpoint decodes to a different
// transcript than the authoritative event-log replay while carrying a newer
// file time than the log — the signature of an external checkpoint edit (a
// manual merge, an editor, or a sync tool) that the next save would silently
// overwrite. Nil means "no drift detected / detector disabled / not evaluated".
type SessionCheckpointDrift struct {
	ReplayMessages      int    `json:"replayMessages"`
	CheckpointMessages  int    `json:"checkpointMessages"`
	ReplayDigestHex     string `json:"replayDigestHex,omitempty"`
	CheckpointDigestHex string `json:"checkpointDigestHex,omitempty"`
	CheckpointMtimeUnix int64  `json:"checkpointMtimeUnix,omitempty"`
	EventsMtimeUnix     int64  `json:"eventsMtimeUnix,omitempty"`
}

// CheckpointDrift reports the tl2024 read-side verdict captured when this
// Session was loaded from disk. Nil unless the detector ran and matched
// (experimental_checkpoint_drift on). The field is write-once at construction
// and advisory only — no save path consults it.
func (s *Session) CheckpointDrift() *SessionCheckpointDrift {
	if s == nil {
		return nil
	}
	return s.checkpointDrift
}

// checkpointDriftGate carries the tl2024 lab switch as a boot-resolved atomic
// (SetPinnedIndexMode precedent): internal/boot resolves
// experimental_checkpoint_drift once at build time and the desktop flip
// re-stores it live, so the load path reads one atomic word instead of
// re-parsing config.toml on every load/save-classify. Default off keeps the
// load path byte-identical (iron rule 2).
var checkpointDriftGate atomic.Bool

// SetCheckpointDriftGate resolves the tl2024 lab switch into the package
// gate. internal/boot calls it once per build with the saved config value;
// desktop's SetExperimentalCheckpointDrift re-stores it after a config flip
// so the banner path applies without a restart.
func SetCheckpointDriftGate(on bool) { checkpointDriftGate.Store(on) }

// detectSessionCheckpointDrift runs the tl2024 gate ladder after a successful
// native event-log replay. Callers hold the save-path lock (the load itself
// took it), so the checkpoint/index/log reads are serialized against saves and
// repair transactions exactly like the replay they extend. The replayed
// transcript digest is recomputed from replay.msgs with a fresh hasher rather
// than reusing the shared load hasher's accumulated state: the over-cap
// trailing-replace salvage path (session_events.go replayFromTrailingReplace)
// never feeds the shared hasher, so its state and replay.msgs can disagree and
// comparing a partial accumulation would false-flag a healthy checkpoint.
func detectSessionCheckpointDrift(ctx context.Context, sessionPath, logPath string, replay sessionEventReplay) *SessionCheckpointDrift {
	// 门0 tl2052（CodeQL go/path-injection #353/#354）：DotDot 路径屏障。
	// sessionPath 经恢复面板 WinnerPath（App.ConsolidateSessionRecoveryCopies
	// 是 Wails 绑定，前端可控）到达此处，logPath 由其派生；filepath.Clean 只
	// 规整格式、不消除 ".." 穿越，而本函数全部 IO 面（两处 os.Stat、display
	// index sidecar 读、checkpoint 解码）都在这两个参数的下游。strings.Contains
	// if-guard 是 CodeQL TaintedPathCustomizations.qll 认可的 barrier 形态
	// （tl1999 #342 / tl2021 #348-351 同款，先例 internal/tool/builtin/recall.go）。
	// 含 ".." 段 → 静默 return nil：不 panic、不触发任何 drift IO，判定让位
	// 既有 heal 链；对每个可达的真实输入都是 no-op（真实路径不含 ".."）。
	if strings.Contains(sessionPath, "..") {
		return nil
	}
	if strings.Contains(logPath, "..") {
		return nil
	}
	// 门1：开关关 = 判定体整体不进入，零 drift 专属 IO（boot 解析的原子门，
	// 读路径只碰一个 atomic word）。
	if !checkpointDriftGate.Load() {
		return nil
	}
	// 门2：torn/corrupt log（重放到 last clean record）与空重放都交给既有
	// heal 链——damaged 现场里 checkpoint 较新且不同可能是本进程 crash 前的
	// 自身写，不是外部改动，此处报漂移就是误报源（调研报告误报表第 4 行）。
	if replay.damaged || replay.records == 0 {
		return nil
	}
	h := newSessionTranscriptHasher()
	h.addAll(replay.msgs)
	replayDigest, ok := h.sum()
	if !ok {
		return nil
	}
	ckptInfo, err := os.Stat(sessionPath)
	if err != nil || ckptInfo.IsDir() {
		return nil
	}
	// 门3：display index 快拒——TranscriptSize 描述兼容 JSONL 的确切字节面
	// （session_display_index.go），且每次 checkpoint 写/追加后 index 都在
	// 其后落笔（save.go 全量重写与 appendSessionDisplayReadModel 的 Chtimes
	// 保序都保证 index.UpdatedAt ≥ checkpoint mtime）。两证齐 = checkpoint
	// 自物化后未被任何一方触碰，无漂移可言。index 缺失/损坏/延迟
	// （tool-checkpoint deferred 投影）只让本门失守，退化为门4 全判定。
	if idx, idxErr := LoadSessionDisplayIndex(store.SessionDisplayIndex(sessionPath)); idxErr == nil && idx != nil &&
		idx.TranscriptSize == ckptInfo.Size() && !idx.UpdatedAt.IsZero() && !ckptInfo.ModTime().After(idx.UpdatedAt) {
		return nil
	}
	// 门4：解码比对（非原始字节比对——checkpoint 是逐行裸消息 JSON，事件
	// 日志是包裹记录，字节结构永不相等；可比的是 digestInputLine 身份漏斗）。
	ckptHasher := newSessionTranscriptHasher()
	ckptMsgs, err := loadSessionMessagesFromJSONLContext(ctx, sessionPath, ckptHasher)
	if err != nil {
		// checkpoint 解不开 = 损坏件，既有修复链（listing/display repair、
		// 保存重物化）管辖，不属于「外部有序编辑」漂移。
		return nil
	}
	ckptDigest, ok := ckptHasher.sum()
	if !ok || ckptDigest == replayDigest {
		return nil
	}
	// 门5：mtime 甄别——事件日志前进后的合法 stale checkpoint（checkpoint
	// 更旧）不报；只有 checkpoint 比事件日志更新才指向「日志未动、checkpoint
	// 被外改」的 15:03 形态。log 事件 stat 失败保守不报。
	logInfo, err := os.Stat(logPath)
	if err != nil || !ckptInfo.ModTime().After(logInfo.ModTime()) {
		return nil
	}
	drift := &SessionCheckpointDrift{
		ReplayMessages:      len(replay.msgs),
		CheckpointMessages:  len(ckptMsgs),
		ReplayDigestHex:     hex.EncodeToString(replayDigest[:]),
		CheckpointDigestHex: hex.EncodeToString(ckptDigest[:]),
		CheckpointMtimeUnix: ckptInfo.ModTime().Unix(),
		EventsMtimeUnix:     logInfo.ModTime().Unix(),
	}
	slog.Warn("session: checkpoint decodes differently from the event-log replay with a newer checkpoint mtime — possible external checkpoint edit; the next save re-materializes the checkpoint from the event log and would overwrite the edit (see docs-site/troubleshooting/session-merge.md)",
		"path", sessionPath,
		"replay_messages", drift.ReplayMessages,
		"checkpoint_messages", drift.CheckpointMessages,
		"replay_digest", drift.ReplayDigestHex[:12],
		"checkpoint_digest", drift.CheckpointDigestHex[:12],
		"checkpoint_mtime_unix", drift.CheckpointMtimeUnix,
		"events_mtime_unix", drift.EventsMtimeUnix,
	)
	return drift
}
