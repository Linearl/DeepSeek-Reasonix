package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"reasonix/internal/fileutil"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// Context-projection schema versions. Readers accept any known version;
// writers always emit the current schema.
const (
	compactionStateSchemaV1      = 1
	compactionStateSchemaV2      = 2
	compactionStateSchemaV3      = 3
	compactionStateSchemaV4      = 4
	compactionStateSchemaCurrent = compactionStateSchemaV4
)

// Cache state labels for resume/preflight telemetry. They never enter the
// provider-visible prompt.
const (
	CacheStateWarm    = "warm"
	CacheStateCold    = "cold"
	CacheStateUnknown = "unknown"
)

// Compaction trigger labels.
const (
	CompactionTriggerPressure = "pressure"
	CompactionTriggerManual   = "manual"
	CompactionTriggerOverflow = "overflow"
	CompactionTriggerSnip     = "snip"
	CompactionTriggerTool     = "tool"
	// tl1419:模型驱动的 ranges 小段折叠(compress_ranges 工具)——新增触发
	// 「发起源」,与阈值规则(压力/hard ceiling/overflow 安全网)叠加不替代;
	// 折叠事务与判据(foldEconomics/1396 红线)对所有触发源一视同仁。
	CompactionTriggerModelRanges = "model_ranges"
	// tl1719 压缩入口归一化：用户面手动家族的三个入口标签。五个压缩入口
	// （pressure 自动 / UI 按钮 / 斜杠 /compact / compress 工具 / serve
	// POST /compact）各带自己的标签进同一折叠核心，事件与 receipt 的
	// Trigger 字段可归因到具体入口；行为差异只允许来自 trigger 标签的
	// 显式分支。ui/slash/serve 与 manual 同属手动行为类（IsManualClassTrigger
	// 全量继承 manual 的折叠语义——裁段门/单飞预算/落地判据/失败救援全部
	// 一致），manual 本身保留给非五入口的手动道（guardian、SummarizeFrom
	// 等）。
	CompactionTriggerUI    = "ui"
	CompactionTriggerSlash = "slash"
	CompactionTriggerServe = "serve"
	// tl2002×tl2001 并集解: the batch-cold compaction entry — the tl2001
	// project context-menu "compact cold conversations" batch enters through
	// this label, so receipts/events attribute the fold to the batch entry.
	// A cold-batch pass compacts sessions whose prefix cache has long gone
	// stale (hours idle / headless rebuild), so every summary request in the
	// pass is dispatched to the COLD lane — the armed 冷压缩模型 (compact
	// model) — regardless of request shape: the aligned replay form cannot
	// hit a cache that no live conversation request has kept warm. Fold
	// behavior is the manual class (IsManualClassTrigger), like ui/slash/serve.
	// tl2036 R1: the task-297 desktop cold-cache loop no longer rides this
	// label — see CompactionTriggerColdCache.
	CompactionTriggerColdBatch = "cold_batch"
	// tl2036 R1: the task-297 desktop cold-cache loop's own label (live +
	// headless legs). The loop compacts a session BEFORE it goes cold — its
	// whole point is that the conversation prefix cache is still warm, so
	// dispatching the summary to a different model would burn the very
	// prefix the pass is trying to save (promptCacheKey carries modelRef: a
	// switched model invalidates the whole cached prefix). The lane
	// therefore follows the same request-SHAPE dispatch as every other
	// manual-class pass: the aligned replay form rides the HOT conversation
	// model lane (prefix-cache hit bills the cheap cached-input rate); a
	// miss-shaped request (slim, admission-flipped) still rides the cold
	// lane. With no compact model armed the cold lane falls back to the
	// conversation model (compactionDestination), so the loop serves on the
	// conversation model in the default configuration. Fold behavior is the
	// manual class (IsManualClassTrigger) — identical to the cold_batch
	// fold core; only the dispatch lane differs.
	CompactionTriggerColdCache = "cold_cache"
)

// IsManualClassTrigger reports whether t carries the manual behavior class.
// tl1719: ui/slash/serve are the entry-labelled forms of the manual family —
// every manual-class branch in the core reads this helper, never a bare
// == CompactionTriggerManual comparison, so a new entry label cannot silently
// fork behavior. tl2036 R1: cold_cache joins the family (the task-297 loop's
// fold semantics are unchanged; only its dispatch lane differs).
func IsManualClassTrigger(t string) bool {
	switch t {
	case CompactionTriggerManual, CompactionTriggerUI, CompactionTriggerSlash, CompactionTriggerServe, CompactionTriggerColdBatch, CompactionTriggerColdCache:
		return true
	}
	return false
}

// userExplicitManualTrigger reports whether t is a USER-driven manual entry
// (manual/ui/slash/serve). These bypass the tl2216 R2 no-viable-fold gate —
// the user's explicit verdict wins over the economics — while keeping every
// other manual-class semantic. cold_cache and cold_batch are SYSTEM-triggered
// passes riding the manual fold semantics; they do NOT bypass the gate (the
// 20261215 retry storm rode cold_cache).
func userExplicitManualTrigger(t string) bool {
	switch t {
	case CompactionTriggerManual, CompactionTriggerUI, CompactionTriggerSlash, CompactionTriggerServe:
		return true
	}
	return false
}

// Compaction mode labels.
const (
	CompactionModeNative     = "native"
	CompactionModeSummarized = "summarized"
	CompactionModeChunked    = "chunked"
	CompactionModeDegraded   = "degraded"
	CompactionModeSnip       = "snip"
	// CompactionModePointer (tl1691) is the zero-summary lane: the fold
	// installs a content-hash pointer + folded-work index instead of a digest,
	// so the fold spends no provider request at all. Verbatim content stays in
	// canonical and comes back through the recall tool.
	CompactionModePointer = "pointer"
)

const (
	SummaryInputCachePrefix        = "cache_prefix"
	SummaryInputExtensionRewritten = "extension_rewritten"
	SummaryInputNonPrefix          = "non_prefix"
	SummaryInputChunked            = "chunked"
	SummaryInputSlim               = "slim"
)

// ContextProjection is the model-visible view of a session. The canonical
// transcript in Session.Messages is never replaced by this structure.
type ContextProjection struct {
	Messages          []provider.Message `json:"messages"`
	TranscriptVersion uint64             `json:"transcript_version"`
	ProjectionVersion uint64             `json:"projection_version"`
	// CoveredCount is the canonical prefix represented by the frozen projection
	// body. Model-visible context is projection.Messages + canonical[CoveredCount:].
	CoveredCount int `json:"covered_count"`
	// CoveredPrefixHash fingerprints provider-visible canonical[:CoveredCount]
	// so append-only growth can be distinguished from prefix edits/rewrites.
	CoveredPrefixHash string `json:"covered_prefix_hash,omitempty"`
	// CoveredMessageHashes (tl1651 diagnostic, optional) fingerprints each
	// message of the sanitized covered prefix individually, in pipeline order,
	// so a covered_prefix_hash mismatch can be pinpointed to the FIRST edited
	// message on resume. Observability-only: no reader gates on it, and legacy
	// sidecars (field absent) degrade to the whole-prefix hash pair. The array
	// length is the SANITIZED pipeline length, which can differ from
	// CoveredCount when orphan tool messages are dropped or placeholders are
	// fabricated — that length delta is itself evidence of a structural rewrite.
	CoveredMessageHashes []string `json:"covered_message_hashes,omitempty"`
	// PinnedContextHash authenticates host-origin provenance inside the covered
	// canonical prefix. Provider bytes omit Origin, so CoveredPrefixHash alone
	// cannot detect provenance edits that change checkpoint reconstruction.
	PinnedContextHash string `json:"pinned_context_hash,omitempty"`
	SummaryHash       string `json:"summary_hash,omitempty"`
	SourceTokens      int    `json:"source_tokens,omitempty"`
	ProjectionTokens  int    `json:"projection_tokens,omitempty"`
	// ViewInputHash/ViewOutputHash make free maintenance idempotent across
	// retries and resume. They fingerprint the visible view, not canonical
	// storage, so a projection can evolve without rewriting the transcript.
	ViewInputHash  string    `json:"view_input_hash,omitempty"`
	ViewOutputHash string    `json:"view_output_hash,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// ContextMaintenanceReceipt is the durable, provider-neutral outcome of one
// context maintenance transaction. Transcript content is intentionally not
// included; hashes and counts are sufficient for dedupe and diagnostics.
type ContextMaintenanceReceipt struct {
	OperationID         string `json:"operation_id,omitempty"`
	Status              string `json:"status,omitempty"` // planned|applied|noop|blocked|failed
	Action              string `json:"action,omitempty"` // snip|prune|summary|truncate|native_tool_clear|noop
	Trigger             string `json:"trigger,omitempty"`
	SourceProjection    uint64 `json:"source_projection,omitempty"`
	ProjectionVersion   uint64 `json:"projection_version,omitempty"`
	CoveredCount        int    `json:"covered_count,omitempty"`
	CoveredPrefixHash   string `json:"covered_prefix_hash,omitempty"`
	InputHash           string `json:"input_hash,omitempty"`
	OutputHash          string `json:"output_hash,omitempty"`
	InputTokens         int    `json:"input_tokens,omitempty"`
	ResultTokens        int    `json:"result_tokens,omitempty"`
	SavedTokens         int    `json:"saved_tokens,omitempty"`
	AffectedToolResults int    `json:"affected_tool_results,omitempty"`
	SummaryHash         string `json:"summary_hash,omitempty"`
	Archive             string `json:"archive,omitempty"`
	// FoldPointer (tl1691) is the zero-summary fold's content-hash pointer
	// (fold-<sha6>) naming the folded region the projection's pointer message
	// stands for. Distinct from Archive, which means the transcript was
	// archived to a NEW session; FoldPointer names an in-session fold whose
	// content stays verbatim in canonical.
	FoldPointer      string `json:"fold_pointer,omitempty"`
	CacheBreak       bool   `json:"cache_break,omitempty"`
	Reason           string `json:"reason,omitempty"`
	BlockedInputHash string `json:"blocked_input_hash,omitempty"`
	// FoldInstalled marks a failed/blocked summary refresh that follows an
	// already-installed fold in the same maintenance pass (task 303): the
	// compaction is kept and only the refresh is missing. The desktop renders
	// this state as "short view kept", not as the compaction failing (task 633).
	FoldInstalled bool      `json:"fold_installed,omitempty"`
	CreatedAt     time.Time `json:"created_at,omitempty"`
}

// CompactionOutcome reports whether compactToProjection installed a projection.
type CompactionOutcome int

const (
	// CompactionInstalled means a new (or replacement) projection was saved.
	CompactionInstalled CompactionOutcome = iota
	// CompactionNoop means no fold region / economics skip / empty fold after hooks.
	CompactionNoop
	// tl2017 (B leg): the prepared fold install was parked for the turn gap —
	// a manual-class / model_ranges pass finished its summary while a turn was
	// visibly streaming, and the install (the fold write that used to yank the
	// pinned viewport off the bottom, the 20261204 five-bounce incident) waits
	// for the turn boundary. The caller must NOT treat this as a failure: the
	// pass's summary is preserved and the flush executor commits it at the
	// gap. Pressure/overflow (the Prepare lane the turn itself waits on) never
	// park — they install synchronously as before.
	CompactionDeferred
)

// RecallLedger is one generation's recall budget bookkeeping (tl1691): what
// the recall tool spent pulling folded content back into context. A new
// compaction generation starts a fresh ledger; the ledger rides the sidecar so
// a restart cannot hand the model a fresh allowance for the same generation.
type RecallLedger struct {
	Generation  uint64 `json:"generation,omitempty"`
	SpentTokens int    `json:"spent_tokens,omitempty"`
	// FoldAnchor (tl2042) fingerprints the canonical covered prefix this
	// ledger's budget belongs to: coveredPrefixHash of the fold the ledger was
	// born under, stamped at lazy creation. Canonical is never rewritten, so
	// the anchor is stable for the fold's whole life, and a rebuild that
	// re-covers the SAME canonical prefix reproduces the anchor bit-for-bit
	// even though its summary text differs. The commit paths read the anchor
	// to recognize a same-generation refold and carry the spend into the new
	// generation (so discarding-and-rebuilding a projection cannot farm a
	// fresh allowance); a genuine growth fold changes the hash and starts
	// fresh, per the established per-generation design. Absent on pre-tl2042
	// ledgers — those never match a commit hash and keep today's behavior, so
	// no schema bump (the established unknown-field tolerance on this sidecar).
	FoldAnchor string `json:"fold_anchor,omitempty"`
}

// FoldRangeRecord (tl2007) registers one ranges fold's source-reference
// geometry: the note's #n citations are view coordinates as laid out when the
// note was written (compact_ranges.go rangesNoteInstruction), and this record
// is the fold-time translation anchor between that coordinate space and the
// canonical transcript. canonical(ref) = CanonicalStart + (ref - RefStart) —
// the view segment maps linearly onto canonical because the fold's working
// view tail IS the canonical tail (projectionCoverageForFold's start >= body
// branch, whose coverage formula this mirrors structurally). Records are
// appended only by the ranges fold transaction; every other sidecar writer
// either inherits the array untouched or drops it wholesale on lineage reset
// (canonical may have been rewound, invalidating the anchors). Canonical is
// never rewritten, so a record stays valid for the session's whole life;
// cleanup is out of scope (sidecarsweep lane, per the task's non-goals).
// ~100 bytes per fold; absent on pre-tl2007 sidecars, which degrade to the
// tl1993 computed-intervals path with zero migration.
type FoldRangeRecord struct {
	// NoteHash fingerprints the note that carries the #n citations
	// (summaryContentHash), matching ContextProjection.SummaryHash of the
	// projection installed by the same fold — a diagnostic link, not a gate.
	NoteHash string `json:"note_hash,omitempty"`
	// RefStart/RefEnd is the closed [RefStart, RefEnd] view-coordinate interval
	// the note instruction quoted (source messages #RefStart to #RefEnd).
	RefStart int `json:"ref_start"`
	RefEnd   int `json:"ref_end"`
	// CanonicalStart is the canonical position RefStart addresses; positions
	// inside the interval advance one-for-one (kept messages included — their
	// canonical copies are the same bytes their projection copies are).
	CanonicalStart int `json:"canonical_start"`
	// ProjectionVersion is the projection this fold installed (diagnostic
	// anchor back to the receipt and the projection body).
	ProjectionVersion uint64 `json:"projection_version,omitempty"`
}

// CompactionState is the session context sidecar payload.
type CompactionState struct {
	SchemaVersion      int                        `json:"schema_version"`
	TranscriptVersion  uint64                     `json:"transcript_version"`
	Projection         ContextProjection          `json:"projection"`
	PromptCacheKey     string                     `json:"prompt_cache_key,omitempty"`
	LastCacheState     string                     `json:"last_cache_state,omitempty"`
	LastTrigger        string                     `json:"last_trigger,omitempty"`
	LastMode           string                     `json:"last_mode,omitempty"`
	LastSourceTokens   int                        `json:"last_source_tokens,omitempty"`
	LastResultTokens   int                        `json:"last_result_tokens,omitempty"`
	LastCompactionCost float64                    `json:"last_compaction_cost,omitempty"`
	Generation         uint64                     `json:"generation,omitempty"`
	LastReceipt        *ContextMaintenanceReceipt `json:"last_receipt,omitempty"`
	BlockedInputHash   string                     `json:"blocked_input_hash,omitempty"`
	BlockedReason      string                     `json:"blocked_reason,omitempty"`
	// Recall (tl1691) books the current generation's recall spend. A pointer
	// keeps the JSON empty for sessions that never recall, and needs no schema
	// bump: readers predating the field ignore it (the established
	// unknown-field tolerance on this sidecar).
	Recall *RecallLedger `json:"recall,omitempty"`
	// FoldRanges (tl2007) is the append-only log of per-fold note-reference
	// geometry (see FoldRangeRecord). Only the ranges fold transaction appends;
	// every other CompactionState replacement must carry the slice through
	// unchanged (drop it only on lineage resets, where canonical anchors die).
	// Absent on legacy sidecars — readers degrade to the computed-intervals
	// path with zero migration, so no schema bump either.
	FoldRanges []FoldRangeRecord `json:"fold_ranges,omitempty"`
	// NativeContextEditingAccepted latches the first successful native request.
	// ContextEditingFallbackLocal persists the only allowed request-shape switch:
	// an explicit unsupported response before that latch was set.
	NativeContextEditingAccepted bool      `json:"native_context_editing_accepted,omitempty"`
	ContextEditingFallbackLocal  bool      `json:"context_editing_fallback_local,omitempty"`
	UpdatedAt                    time.Time `json:"updated_at"`
}

// CompactionTelemetry is the structured observability record for one
// compaction attempt. Sensitive transcript content is intentionally omitted.
type CompactionTelemetry struct {
	Trigger           string `json:"trigger"`
	CacheState        string `json:"cache_state"`
	Mode              string `json:"mode"`
	Native            bool   `json:"native"`
	SourceTokens      int    `json:"source_tokens"`
	FoldTokens        int    `json:"fold_tokens"` // summarizer input after any shortening
	Spans             int    `json:"spans"`       // summarizer calls the fold needed; 1 unless it was split
	ProjectionTokens  int    `json:"projection_tokens"`
	UserTurnsKept     int    `json:"user_turns_kept"`
	UserTurnsDropped  int    `json:"user_turns_dropped"` // past the retention budget, now summary-only
	InputTokens       int    `json:"input_tokens"`
	OutputTokens      int    `json:"output_tokens"`
	CacheHitTokens    int    `json:"cache_hit_tokens"`
	CacheMissTokens   int    `json:"cache_miss_tokens"`
	CacheWriteTokens  int    `json:"cache_write_tokens"`
	RequestCount      int    `json:"request_count"`
	ProviderRequestID string `json:"provider_request_id,omitempty"`
	SummaryInputMode  string `json:"summary_input_mode,omitempty"`
	Error             string `json:"error,omitempty"`
	// tl1397 ranges 观测面(实验档,全量路径恒零值):RangesFold 标记本次为
	// 小段增量折叠;RangesFoldIndex 是会话内序号(频次半边);PreservedTokens
	// 是保头前缀的计费尺读数;RangesCacheHit 是装前以 1396 态③口径实测的
	// 命中率(缓存半边)。「频次×缓存抖动」联合观测由此出数,迭代三洪水闸
	// 在此定参。
	RangesFold      bool    `json:"ranges_fold,omitempty"`
	RangesFoldIndex int     `json:"ranges_fold_index,omitempty"`
	PreservedTokens int     `json:"preserved_tokens,omitempty"`
	RangesCacheHit  float64 `json:"ranges_cache_hit,omitempty"`
	// tl1695: 压力道分割活跃轮较早轮次（splitActive）时置位。done 行与遥测
	// 消费——「压后仍过半/追着回合跑」修复面的观测半边；false = 折叠区未
	// 越过活跃轮边界（含 manual/tool 的钳制语义，属预期形态）。
	SplitActive bool `json:"split_active,omitempty"`
}

// ContextStatePath returns the projection sidecar path for a session transcript.
func ContextStatePath(sessionPath string) string {
	return store.SessionContext(sessionPath)
}

// LoadCompactionState reads the context sidecar. Missing files return ok=false.
// Corrupt or unsupported schema returns an error so callers can drop and rebuild.
func LoadCompactionState(sessionPath string) (CompactionState, bool, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return CompactionState{}, false, fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	path := ContextStatePath(sessionPath)
	if path == "" {
		return CompactionState{}, false, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return CompactionState{}, false, nil
		}
		return CompactionState{}, false, err
	}
	var st CompactionState
	if err := json.Unmarshal(b, &st); err != nil {
		return CompactionState{}, false, fmt.Errorf("decode context state %s: %w", path, err)
	}
	if st.SchemaVersion != 0 && st.SchemaVersion != compactionStateSchemaV1 && st.SchemaVersion != compactionStateSchemaV2 &&
		st.SchemaVersion != compactionStateSchemaV3 && st.SchemaVersion != compactionStateSchemaV4 {
		return CompactionState{}, false, fmt.Errorf("unsupported context schema version %d", st.SchemaVersion)
	}
	if st.SchemaVersion == 0 {
		st.SchemaVersion = compactionStateSchemaV1
	}
	// tl1651 打点 d (load-side anchor): the resume-time ordering — LoadSession
	// (with its transcript repair) → sidecar read → content validation — is
	// exactly the sequence the 20261116 restart incident needs to reconstruct.
	// Debug level: the caller-level restored/drop lines already carry the
	// verdict; this stamps the raw read with the on-disk sidecar's own state.
	// tl1651 主修①: the read path itself is stamped too — the 20261117
	// "sidecar_updated_at=2026-10-26 in a session created 2026-11-15" incident
	// could not name WHICH file served the stale reading. The load path is
	// deterministic (SessionContext of the bound transcript — backups/recovery
	// copies are never consulted; pinned by TestTL1651R1BackupSidecarNotRead),
	// so the logged path doubles as the source-of-truth audit trail.
	slog.Debug("agent: context sidecar loaded",
		"writer", SessionWriterID(),
		"path", path,
		"schema_version", st.SchemaVersion,
		"projection_version", st.Projection.ProjectionVersion,
		"covered_count", st.Projection.CoveredCount,
		"sidecar_updated_at", st.UpdatedAt.UTC().Format(time.RFC3339Nano),
		"sidecar_msg_count", len(st.Projection.Messages),
		"per_msg_hashes", len(st.Projection.CoveredMessageHashes))
	return st, true, nil
}

// SaveCompactionState writes the sidecar via strict atomic publish (temp +
// file fsync + rename + best-effort parent-dir fsync). Checkpoint sidecars are
// commit pointers: EXDEV/copy fallbacks that can tear an existing file are
// rejected so a failed write leaves the previous checkpoint intact. A returned
// error means the on-disk pointer was not published.
func SaveCompactionState(sessionPath string, st CompactionState) error {
	path := ContextStatePath(sessionPath)
	if path == "" {
		return fmt.Errorf("empty session path")
	}
	// V4 adds a canonical-coverage pinned-context checkpoint. Previous readers
	// fail closed on the unknown schema and replay canonical history.
	st.SchemaVersion = compactionStateSchemaCurrent
	if st.UpdatedAt.IsZero() {
		st.UpdatedAt = time.Now().UTC()
	}
	// LastReceipt is authoritative. Drop mirrored top-level last_*/blocked_*
	// writer fields so new sidecars do not re-emit the pre-v3 dual schema.
	// Old files with those keys still decode into the struct for readers.
	st.LastTrigger = ""
	st.LastMode = ""
	st.LastSourceTokens = 0
	st.LastResultTokens = 0
	st.LastCompactionCost = 0
	if st.LastReceipt != nil {
		st.BlockedInputHash = ""
		st.BlockedReason = ""
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	err = fileutil.AtomicWriteFileStrict(path, b, 0o644)
	// tl1651 打点 d (save-side anchor): every sidecar publish is stamped so the
	// shutdown/save ordering against the transcript snapshot can be read
	// straight off the log timeline (the 20261114→15 session's sidecar was
	// written ~14h before the restart; knowing WHICH publish produced it rules
	// the shutdown-flush hypothesis in or out directly). Low frequency (fold
	// commits, lineage rebinds): Info is proportionate.
	if err == nil {
		slog.Info("agent: context sidecar saved",
			"writer", SessionWriterID(),
			"projection_version", st.Projection.ProjectionVersion,
			"covered_count", st.Projection.CoveredCount,
			"transcript_version", st.TranscriptVersion,
			"sidecar_msg_count", len(st.Projection.Messages),
			"per_msg_hashes", len(st.Projection.CoveredMessageHashes),
			"bytes", len(b),
			"path", path)
	}
	return err
}

// RemoveCompactionState deletes a corrupt or invalidated projection sidecar.
func RemoveCompactionState(sessionPath string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	path := ContextStatePath(sessionPath)
	if path == "" {
		return nil
	}
	err := os.Remove(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// summaryContentHash fingerprints a compaction summary for projection metadata.
// tl1938: normalize UTF-8 before hashing (tl1459F2 parity, zero-alloc on valid UTF-8).
func summaryContentHash(summary string) string {
	if summary == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(NormalizeDigestInput(summary)))
	return hex.EncodeToString(sum[:16])
}

// coveredPrefixHash fingerprints the current model-visible prefix of msgs[:n].
// Tool Content is the stable bounded provider representation; RawContent is
// local-only. SanitizeToolPairing applies the same deterministic repair used on
// the wire, keeping hashes stable when LoadSession repairs a transcript.
func coveredPrefixHash(msgs []provider.Message, n int) string {
	if n <= 0 || n > len(msgs) {
		return ""
	}
	visible := modelInputMessages(msgs[:n])
	return providerVisibleFingerprint(provider.SanitizeToolPairing(visible))
}

// sanitizedPipeline is the shared fingerprint pipeline (tl1831c): the
// provider-visible view of msgs[:n] after the exact wire preparation
// coveredPrefixHash fingerprints (modelInputMessages → SanitizeToolPairing).
// Every per-message comparison reads slots from THIS pipeline — never from the
// canonical transcript — because the two orders drift apart exactly when
// sanitize drops LocalOnly records or repairs tool pairing.
func sanitizedPipeline(msgs []provider.Message, n int) []provider.Message {
	if n <= 0 || n > len(msgs) {
		return nil
	}
	return provider.SanitizeToolPairing(modelInputMessages(msgs[:n]))
}

// perMessageFingerprints fingerprints each pipeline slot individually; slot i
// of the output corresponds to visible[i].
func perMessageFingerprints(visible []provider.Message) []string {
	out := make([]string, len(visible))
	for i := range visible {
		out[i] = providerVisibleFingerprint(visible[i : i+1])
	}
	return out
}

// coveredMessageFingerprints (tl1651) fingerprints each message of the
// sanitized covered prefix individually, through the exact pipeline
// coveredPrefixHash uses (modelInputMessages → SanitizeToolPairing), so a
// whole-prefix mismatch can be narrowed to the first edited message. The
// per-message hashes are read side by side against the sidecar's persisted
// CoveredMessageHashes; the index where they diverge is the rewrite point.
func coveredMessageFingerprints(msgs []provider.Message, n int) []string {
	visible := sanitizedPipeline(msgs, n)
	if visible == nil {
		return nil
	}
	return perMessageFingerprints(visible)
}

// pipelineSourceMarkerPrefix marks the index-tagging twin inside
// pipelineCanonicalIndexes. \x00 keeps the marker out of any real transcript
// identity; the pipeline never reads Message.ID and
// providerVisibleFingerprint never serializes it.
const pipelineSourceMarkerPrefix = "\x00tl1831c-src:"

// pipelineCanonicalIndexes (tl1831c) maps each slot of the sanitized pipeline
// back to the index of its source message in the canonical transcript, so
// pipeline-slot observations (role gate, diff logs) can name the canonical
// message they are actually looking at. Sanitize drops LocalOnly records,
// drops orphan tool results, and fabricates placeholder results for
// unanswered calls — the 20261127 08:58 shape had 11 LocalOnly drops, which
// put a tool result at pipeline slot 2139 while canonical msgs[2139] was a
// user message, and the index-equality approximation misread the tl1785 role
// gate into rejecting a tolerable repair-drift mismatch. The mapping is built
// by re-running the REAL pipeline over an index-marked twin, so it cannot
// drift from the fingerprint pipeline by construction: Message.ID is local
// transcript identity that normalize decisions never read (they use Role,
// LocalOnly, and the ToolCalls/ToolCallID/Name fields) and
// providerVisibleFingerprint never serializes. Fabricated slots (placeholder
// results with no canonical source) map to -1.
func pipelineCanonicalIndexes(msgs []provider.Message, n int) []int {
	visible := sanitizedPipeline(markCanonicalIndexes(msgs, n), n)
	if visible == nil {
		return nil
	}
	out := make([]int, len(visible))
	for i := range visible {
		out[i] = -1
		if source, ok := strings.CutPrefix(visible[i].ID, pipelineSourceMarkerPrefix); ok {
			if v, err := strconv.Atoi(source); err == nil {
				out[i] = v
			}
		}
	}
	return out
}

// markCanonicalIndexes returns a copy of msgs[:n] whose Message.ID fields
// carry the pipelineSourceMarkerPrefix-tagged canonical index. Pure: the input
// slice is never mutated.
func markCanonicalIndexes(msgs []provider.Message, n int) []provider.Message {
	if n <= 0 || n > len(msgs) {
		return nil
	}
	twin := make([]provider.Message, n)
	copy(twin, msgs[:n])
	for i := range twin {
		twin[i].ID = pipelineSourceMarkerPrefix + strconv.Itoa(i)
	}
	return twin
}

// projectionMismatchEvidence is the tl1651 diagnosis of one hash_mismatch
// failure: which fail path fired, and — when a comparison corpus exists — the
// first diverging message with both sides' fingerprints. It is only ever
// logged, never persisted and never read back for decisions.
type projectionMismatchEvidence struct {
	StoredPrefixHash  string // sidecar's CoveredPrefixHash
	CurrentPrefixHash string // recomputed from the current transcript
	CoveredCount      int
	// Source names the corpus the per-message diff ran against:
	//   "load_repair"      — the pre-repair transcript (rawMessages) still
	//                        matches the stored hash, so the rewrite happened
	//                        during THIS process's LoadSession normalization.
	//   "persisted_hashes" — the sidecar's CoveredMessageHashes array.
	//   "none"             — no corpus; only the whole-prefix pair is known.
	Source         string
	DiffIndex      int    // first diverging index in the sanitized pipeline order; -1 unknown
	StoredMsgHash  string // stored fingerprint at DiffIndex ("" when unavailable)
	CurrentMsgHash string // current fingerprint at DiffIndex
	// DiffRole / DiffOrigin are the PIPELINE slot's own fields at DiffIndex
	// (tl1831c correction): the pre-tl1831c twin read canonical msgs[DiffIndex]
	// under the pipeline≈canonical approximation, which broke exactly when
	// sanitize dropped LocalOnly records (the 08:58 log printed diff_role=user
	// for what was really a tool slot).
	DiffRole   string
	DiffOrigin string
	// DiffCanonicalIndex is the canonical transcript index the diverging
	// pipeline slot maps to (tl1831c, pipelineCanonicalIndexes); -1 when the
	// slot is a sanitize-fabricated placeholder or the mapping is unavailable.
	DiffCanonicalIndex int
	StoredMsgLen       int // sanitized pipeline length the stored side describes
	CurrentMsgLen      int // sanitized pipeline length the current transcript produces
}

// diagnoseProjectionMismatch localizes a covered-prefix hash mismatch (tl1651
// 打点 b). It prefers the load-repair corpus (zero-cost, and it attributes the
// single most likely writer — LoadSession's NormalizeSession repair —
// directly), then the persisted per-message hashes, then degrades to the
// whole-prefix hash pair. Pure function: reads only its arguments.
//
// tl1831c: role/origin are read from the sanitized pipeline slot and the slot
// is mapped back to its canonical index, so the evidence stays truthful when
// sanitize dropped or fabricated earlier messages (the pipeline≈canonical
// approximation that misattributed the 08:58 diff_role is gone).
func diagnoseProjectionMismatch(st CompactionState, msgs, preRepair []provider.Message) projectionMismatchEvidence {
	n := st.Projection.CoveredCount
	ev := projectionMismatchEvidence{
		StoredPrefixHash:   st.Projection.CoveredPrefixHash,
		CurrentPrefixHash:  coveredPrefixHash(msgs, n),
		CoveredCount:       n,
		DiffIndex:          -1,
		DiffCanonicalIndex: -1,
	}
	visible := sanitizedPipeline(msgs, n)
	canonIdx := pipelineCanonicalIndexes(msgs, n)
	currentFP := perMessageFingerprints(visible)
	ev.CurrentMsgLen = len(currentFP)

	// B1: load-repair attribution. If the pre-repair transcript still hashes to
	// the stored value, the covered prefix was rewritten by THIS load's
	// normalization, and the first diverging pipeline slot names the repaired
	// message.
	if len(preRepair) > 0 && n > 0 && n <= len(preRepair) &&
		coveredPrefixHash(preRepair, n) == st.Projection.CoveredPrefixHash {
		ev.Source = "load_repair"
		preFP := coveredMessageFingerprints(preRepair, n)
		ev.StoredMsgLen = len(preFP)
		ev.StoredMsgHash, ev.DiffIndex, ev.DiffCanonicalIndex, ev.DiffRole, ev.DiffOrigin = firstFingerprintDivergence(preFP, currentFP, visible, canonIdx)
		ev.CurrentMsgHash = storedHashOr(currentFP, ev.DiffIndex)
		return ev
	}
	// B2: persisted per-message hashes from the sidecar.
	if stored := st.Projection.CoveredMessageHashes; len(stored) > 0 {
		ev.Source = "persisted_hashes"
		ev.StoredMsgLen = len(stored)
		ev.StoredMsgHash, ev.DiffIndex, ev.DiffCanonicalIndex, ev.DiffRole, ev.DiffOrigin = firstFingerprintDivergence(stored, currentFP, visible, canonIdx)
		ev.CurrentMsgHash = storedHashOr(currentFP, ev.DiffIndex)
		return ev
	}
	// B3: no corpus — the whole-prefix pair is all the evidence available.
	ev.Source = "none"
	return ev
}

// firstFingerprintDivergence returns the first index where stored and current
// per-message fingerprints differ, with the stored fingerprint at that slot,
// the pipeline slot's own role/origin, and the slot's canonical source index.
// A length mismatch is itself the divergence (structural insert/delete inside
// the covered prefix): the slot is the shorter length, i.e. the first position
// where one side has no counterpart. Role/origin come from the CURRENT
// sanitized pipeline slot (tl1831c) — truthful even when sanitization dropped
// or fabricated earlier messages; the returned canonical index is -1 for a
// sanitize-fabricated slot.
func firstFingerprintDivergence(stored, current []string, visible []provider.Message, canonIdx []int) (storedHash string, idx, canonicalIdx int, role, origin string) {
	idx = -1
	limit := len(stored)
	if len(current) < limit {
		limit = len(current)
	}
	for i := 0; i < limit; i++ {
		if stored[i] != current[i] {
			storedHash, idx = stored[i], i
			break
		}
	}
	if idx < 0 && len(stored) != len(current) {
		idx = limit
	}
	if idx < 0 {
		return "", -1, -1, "", ""
	}
	if idx < len(visible) {
		role = string(visible[idx].Role)
		origin = string(visible[idx].Origin)
	}
	if idx < len(canonIdx) {
		canonicalIdx = canonIdx[idx]
	} else {
		canonicalIdx = -1
	}
	return storedHashOr(stored, idx), idx, canonicalIdx, role, origin
}

func storedHashOr(stored []string, idx int) string {
	if idx >= 0 && idx < len(stored) {
		return stored[idx]
	}
	return ""
}

// boundedCoveredPrefixHash is the v3 bounded provider fingerprint. Keep the
// named helper for old sidecar and load-repair compatibility tests.
func boundedCoveredPrefixHash(msgs []provider.Message, n int) string {
	if n <= 0 || n > len(msgs) {
		return ""
	}
	visible := provider.ModelMessages(msgs[:n])
	return providerVisibleFingerprint(provider.SanitizeToolPairing(visible))
}

// promotedCoveredPrefixHash reproduces the temporary v3 behavior that promoted
// full tool RawContent into every provider request.
func promotedCoveredPrefixHash(msgs []provider.Message, n int) string {
	if n <= 0 || n > len(msgs) {
		return ""
	}
	promoted := append([]provider.Message(nil), msgs[:n]...)
	for i := range promoted {
		if promoted[i].Role == provider.RoleTool && promoted[i].RawContent != "" {
			promoted[i].Content = promoted[i].RawContent
		}
	}
	return providerVisibleFingerprint(provider.SanitizeToolPairing(provider.ModelMessages(promoted)))
}

// normalizePromotedProjectionToolBodies converts the provider-visible tool
// bodies persisted by the temporary RawContent-promoting implementation back
// to canonical bounded Content. Every tool message must match a canonical tool
// result exactly by identity and old provider-visible body. Duplicate call IDs
// are safe only when every matching candidate maps to the same bounded body.
func normalizePromotedProjectionToolBodies(projection, canonical []provider.Message, n int) ([]provider.Message, bool) {
	if n <= 0 || n > len(canonical) {
		return nil, false
	}
	normalized := append([]provider.Message(nil), projection...)
	for i, projected := range normalized {
		if projected.Role != provider.RoleTool {
			continue
		}
		visibleBody := projected.Content
		if projected.ProviderContent != "" {
			visibleBody = projected.ProviderContent
		}
		boundedBody := ""
		matched := false
		for _, candidate := range canonical[:n] {
			if candidate.Role != provider.RoleTool || candidate.ToolCallID != projected.ToolCallID || candidate.Name != projected.Name {
				continue
			}
			matchesBounded := visibleBody == candidate.Content
			matchesPromoted := candidate.RawContent != "" && visibleBody == candidate.RawContent
			if !matchesBounded && !matchesPromoted {
				continue
			}
			if matched && boundedBody != candidate.Content {
				return nil, false
			}
			boundedBody = candidate.Content
			matched = true
		}
		if !matched {
			return nil, false
		}
		normalized[i].Content = boundedBody
		normalized[i].RawContent = ""
		normalized[i].ProviderContent = ""
	}
	return normalized, true
}

// migratePromotedCoveredPrefixHash normalizes a sidecar written while full tool
// RawContent was model-visible. Migration is exact and atomic: both its hash and
// retained tool bodies must match the historical form. Unrelated, stale, or
// ambiguous sidecars stay invalid so callers drop only their projection body.
func migratePromotedCoveredPrefixHash(st *CompactionState, msgs []provider.Message) bool {
	if st == nil {
		return false
	}
	n := st.Projection.CoveredCount
	stored := st.Projection.CoveredPrefixHash
	currentHash := coveredPrefixHash(msgs, n)
	if stored == "" || currentHash == "" || stored == currentHash ||
		stored != promotedCoveredPrefixHash(msgs, n) {
		return false
	}
	normalizedMessages, ok := normalizePromotedProjectionToolBodies(st.Projection.Messages, msgs, n)
	if !ok {
		return false
	}
	st.Projection.Messages = normalizedMessages
	st.Projection.CoveredPrefixHash = currentHash
	// tl1651: keep the diagnostic per-message corpus in step with the migrated
	// prefix hash, so later mismatches localize against the migrated form.
	st.Projection.CoveredMessageHashes = coveredMessageFingerprints(msgs, n)
	if st.LastReceipt != nil && st.LastReceipt.CoveredPrefixHash == stored {
		receipt := *st.LastReceipt
		receipt.CoveredPrefixHash = currentHash
		st.LastReceipt = &receipt
	}
	return true
}

// legacyCoveredPrefixHash reproduces the v1.25.2 fingerprint. It is used only
// to migrate a sidecar whose persisted pre-repair transcript is still available;
// new checkpoints always use coveredPrefixHash.
func legacyCoveredPrefixHash(msgs []provider.Message, n int) string {
	if n <= 0 || n > len(msgs) {
		return ""
	}
	return providerVisibleFingerprint(provider.ModelMessages(msgs[:n]))
}

// migrateLegacyCoveredPrefixHash upgrades a v1.25.2 sidecar after LoadSession
// performed a deterministic provider-visible repair. It is deliberately strict:
// the stored legacy hash must match the exact pre-repair disk prefix, and that
// prefix's wire-safe form must equal the current prefix. A real history or
// system-prompt change therefore remains invalid.
func migrateLegacyCoveredPrefixHash(st *CompactionState, current, preRepair []provider.Message) bool {
	if st == nil || len(preRepair) == 0 {
		return false
	}
	n := st.Projection.CoveredCount
	stored := st.Projection.CoveredPrefixHash
	if stored == "" || legacyCoveredPrefixHash(preRepair, n) != stored {
		return false
	}
	preRepairWireHash := boundedCoveredPrefixHash(preRepair, n)
	currentHash := coveredPrefixHash(current, n)
	if currentHash == "" || preRepairWireHash != boundedCoveredPrefixHash(current, n) {
		return false
	}
	st.Projection.CoveredPrefixHash = currentHash
	// tl1651: repopulate the diagnostic corpus against the current transcript.
	st.Projection.CoveredMessageHashes = coveredMessageFingerprints(current, n)
	if st.LastReceipt != nil && st.LastReceipt.CoveredPrefixHash == stored {
		receipt := *st.LastReceipt
		receipt.CoveredPrefixHash = currentHash
		st.LastReceipt = &receipt
	}
	return true
}

// migrateLoadRepairedPrefixHash (tl1651 修复③ / 候选 A1) gives the
// load-repair rewrite a legitimate migration lane, symmetric to
// migrateLegacyCoveredPrefixHash. On an auto-resume, LoadSession's
// NormalizeSession rewrites provider-visible bytes of an interrupted turn; a
// sidecar sealed against the pre-repair bytes then fails first-load
// verification (hash_mismatch) and used to be discarded wholesale — the
// 20261116 incident's 1.21M-token full-canonical fallback. When the diagnosis
// proves the rewrite was THIS load's deterministic repair, re-anchoring the
// stored hash to the repaired transcript is safe.
//
// The gates are deliberately strict:
//  1. B1 attribution gate — the stored hash must equal the PRE-REPAIR disk
//     prefix. A third-party prefix rewrite (the tl1644 silent-rewrite family)
//     changes the on-disk bytes themselves, so the stored hash no longer
//     matches what this load read and the gate fails closed: real rewrites are
//     never legalized into a migrated fold.
//  2. Shared-prefix gate — the FIRST sanitized message must fingerprint
//     identically on both sides. LoadSession repairs never touch the leading
//     identity header; a mismatch there means the "repair" reshaped the
//     conversation's head, and migration refuses.
//
// On success the sidecar hash, the per-message diagnostic corpus, and a
// matching last receipt are all repointed at the repaired transcript, and the
// migration is logged (it carries the covered count — the repair-migrated
// fold then serves the wire instead of forcing a rebuild).
func migrateLoadRepairedPrefixHash(st *CompactionState, current, preRepair []provider.Message) bool {
	if st == nil || len(preRepair) == 0 {
		return false
	}
	n := st.Projection.CoveredCount
	if n <= 0 || n > len(current) || n > len(preRepair) {
		return false
	}
	stored := st.Projection.CoveredPrefixHash
	if stored == "" || stored != coveredPrefixHash(preRepair, n) {
		slog.Debug("agent: load-repair migration gate closed",
			"writer", SessionWriterID(),
			"gate", "b1_stored_matches_pre_repair",
			"covered_count", n)
		return false
	}
	currentHash := coveredPrefixHash(current, n)
	if currentHash == "" || currentHash == stored {
		return false
	}
	preFP := coveredMessageFingerprints(preRepair, n)
	curFP := coveredMessageFingerprints(current, n)
	if len(preFP) == 0 || len(curFP) == 0 || preFP[0] != curFP[0] {
		slog.Debug("agent: load-repair migration gate closed",
			"writer", SessionWriterID(),
			"gate", "shared_first_fingerprint",
			"covered_count", n)
		return false
	}
	st.Projection.CoveredPrefixHash = currentHash
	st.Projection.CoveredMessageHashes = coveredMessageFingerprints(current, n)
	if st.LastReceipt != nil && st.LastReceipt.CoveredPrefixHash == stored {
		receipt := *st.LastReceipt
		receipt.CoveredPrefixHash = currentHash
		st.LastReceipt = &receipt
	}
	slog.Info("agent: load-repaired covered prefix migrated",
		"writer", SessionWriterID(),
		"covered_count", n,
		"msgs", len(current))
	return true
}

// migrateGraftedPrependedPrefixHash (tl2106) gives the pre-repair-merge
// prepend a legitimate consumer-side migration lane, symmetric to the other
// migrate* lanes. GraftSessionExternalPrefix prepends the displaced backup
// chain onto the transcript head right after the identity preamble
// (graftPrefixOntoLines inserts at leadingSystemLineCount) — the sealed
// covered-prefix hash can then never match again (the prefix now STARTS with
// the grafted history), so first-load verification failed hash_mismatch and
// the body dropped to a full-history rebuild: the 新17 20261208 incident's
// 3.25M-token billed fallback and the compaction failures that ended the
// session. When the per-message corpus PROVES the old covered history is
// intact inside the merged transcript (byte-identical through the exact
// fingerprint pipeline, just shifted past the grafted block), re-anchoring
// the fold to the merged transcript is safe — the summary still describes
// exactly the content it was written for.
//
// The gates are deliberately strict (fail-closed against real rewrites):
//  1. Corpus gate — the tl1651 per-message corpus must exist; a legacy
//     sidecar without it cannot prove anything.
//  2. System-preamble gate — the merged transcript's leading system slots
//     must fingerprint identically against the corpus. The graft preserves
//     system lines byte-for-byte, so any difference means the head was
//     rewritten by something else and migration refuses.
//  3. Shift gate — the corpus's non-system covered slots must appear
//     CONTIGUOUSLY (slot-for-slot equal) somewhere strictly after the system
//     block, with at least one pipeline slot of grafted history before them.
//     A matched region that does not grow the covered count is not a prepend
//     shape; it belongs to the other lanes.
//  4. Canonical mapping gate — the aligned pipeline boundary must map back
//     to a real canonical message (pipelineCanonicalIndexes); fabricated
//     placeholder slots refuse (fail-closed).
//
// On success the covered region grows by the grafted block: the hash, the
// per-message corpus, and the pinned coverage hash all re-anchor to the
// merged transcript, and the grafted messages are inserted into the
// projection body after its leading system block — without that insertion
// the restored history would silently disappear behind a summary that does
// not describe it. A matching last receipt is repointed the same way. The
// caller republishes the sidecar through the established needsNormalization
// lane (same schema, re-anchored values — no format change).

// graftMigratedMaxMessages caps the merged-transcript allocation (tl2427,
// CodeQL go/allocation-size-overflow): the len(body)+len(grafted) make hint is
// clamped — behaviorally inert (append grows on demand); reachable inputs stay
// below the 400k replay-record bound (cf. historyChainMaxItems).
const graftMigratedMaxMessages = 500_000

// concatGraftedBody merges the grafted block into the projection body after
// its leading system block; the clamped hint never truncates output.
func concatGraftedBody(body, grafted []provider.Message) []provider.Message {
	bodySys := 0
	for bodySys < len(body) && body[bodySys].Role == provider.RoleSystem {
		bodySys++
	}
	hint := len(body) + len(grafted)
	if hint > graftMigratedMaxMessages {
		hint = graftMigratedMaxMessages
	}
	migrated := make([]provider.Message, 0, hint)
	migrated = append(migrated, body[:bodySys]...)
	migrated = append(migrated, grafted...)
	migrated = append(migrated, body[bodySys:]...)
	return migrated
}

func migrateGraftedPrependedPrefixHash(st *CompactionState, current []provider.Message) bool {
	if st == nil {
		return false
	}
	n := st.Projection.CoveredCount
	stored := st.Projection.CoveredPrefixHash
	corpus := st.Projection.CoveredMessageHashes
	if stored == "" || n <= 0 || n > len(current) || len(corpus) == 0 {
		return false
	}
	if len(st.Projection.Messages) == 0 {
		return false
	}
	if coveredPrefixHash(current, n) == stored {
		return false // not a mismatch: other lanes own this state
	}
	merged := sanitizedPipeline(current, len(current))
	if len(merged) == 0 {
		return false
	}
	slots := perMessageFingerprints(merged)
	sys := 0
	for sys < len(merged) && merged[sys].Role == provider.RoleSystem {
		sys++
	}
	if sys == 0 || sys >= len(corpus) {
		return false
	}
	for i := 0; i < sys; i++ {
		if slots[i] != corpus[i] {
			// System preamble differs from the sealed corpus: the head was
			// rewritten by something other than a graft. Fail closed.
			return false
		}
	}
	tail := len(corpus) - sys
	first := corpus[sys]
	for j := sys + 1; j+tail <= len(slots); j++ {
		if slots[j] != first {
			continue
		}
		matched := true
		for k := 1; k < tail; k++ {
			if slots[j+k] != corpus[sys+k] {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		canonIdx := pipelineCanonicalIndexes(current, len(current))
		last := canonIdx[j+tail-1]
		if last < 0 {
			continue // fabricated boundary slot: try the next alignment
		}
		newN := last + 1
		if newN <= n || newN > len(current) {
			continue // no growth: not the prepend shape, try the next alignment
		}
		sysCanon := 0
		for sysCanon < len(current) && current[sysCanon].Role == provider.RoleSystem {
			sysCanon++
		}
		graftStart := canonIdx[j]
		if graftStart < sysCanon || graftStart >= newN {
			continue
		}
		newHash := coveredPrefixHash(current, newN)
		if newHash == "" {
			continue
		}
		grafted := append([]provider.Message(nil), current[sysCanon:graftStart]...)
		migrated := concatGraftedBody(st.Projection.Messages, grafted)
		st.Projection.Messages = migrated
		st.Projection.CoveredCount = newN
		st.Projection.CoveredPrefixHash = newHash
		st.Projection.CoveredMessageHashes = coveredMessageFingerprints(current, newN)
		st.Projection.PinnedContextHash = pinnedContextCoverageHash(current, newN)
		if st.LastReceipt != nil && st.LastReceipt.CoveredPrefixHash == stored {
			receipt := *st.LastReceipt
			receipt.CoveredCount = newN
			receipt.CoveredPrefixHash = newHash
			st.LastReceipt = &receipt
		}
		slog.Info("agent: grafted covered prefix migrated (tl2106 pre-repair merge)",
			"writer", SessionWriterID(),
			"covered_count", n,
			"migrated_covered_count", newN,
			"grafted_messages", len(grafted),
			"canonical_messages", len(current))
		return true
	}
	return false
}

// projectionDriftKeepVerdict is the tl1831c structured form of the tl1785
// stale-keep decision: the keep slots when the repair-drift tolerance applies,
// or — when it refuses — WHICH gate refused and the class of the refusing
// difference, so the drop path can log 失配在哪条/哪类差异 (tl1651 修复方向 a)
// instead of an unattributable nil.
type projectionDriftKeepVerdict struct {
	// keep lists the diverging pipeline slots when the tolerance applies
	// (non-nil). Empty/nil means drop.
	keep []int
	// refusal names the gate that refused, "" when keep applies:
	//   "covered_overflow"        — covered_count past the transcript end
	//   "missing_corpus"          — no tl1651 per-message evidence corpus
	//   "structural"              — pipeline length ≠ corpus length (insert/
	//                               delete inside the covered prefix)
	//   "content"                 — a diverging slot sits on a user/system
	//                               slot: real divergence, never repair drift
	//   "no_divergence"           — whole-prefix mismatch with an all-equal
	//                               corpus (fingerprint-pipeline discrepancy)
	refusal string
	// detail* carry the first refusing slot's coordinates for the drop log.
	detailIndex int
	detailRole  string
	// storedLen/currentLen carry the two pipeline lengths for the structural
	// class.
	storedLen  int
	currentLen int
	// keepRoles / keepCanonIdx describe each kept slot: the pipeline slot's
	// own role and the slot's canonical source index (pipelineCanonicalIndexes;
	// -1 fabricated). Both are indexed parallel to keep.
	keepRoles    []string
	keepCanonIdx []int
}

// projectionRepairDriftKeep (tl1785, gates corrected by tl1831c) decides
// whether a first-load hash_mismatch is attributable to the transcript-repair
// rewrite family — NormalizeSession repairs accumulated across loads, or an
// installer upgrade's changed normalization rules (the tl1116 recurrence
// family, e.g. the 20261123 装机重启 incident: stored prefix 6bc3bee8 vs
// current 8c6106d0, whole body dropped, 2,011,859-token full-canonical
// fallback) — in which case the projection body is kept and marked stale
// instead of being discarded. The 20261127 08:58 incident (stored a3213691 vs
// current 59cadec5, 2.9M-token fallback) was this lane's double failure: the
// structural gate demanded pipeline length == covered_count, which no session
// whose sanitize pipeline dropped LocalOnly records can satisfy (2360 ≠
// 2371), and the role gate read canonical msgs[i] at pipeline index i, which
// misread a tool slot as user once the drops shifted the coordinates.
//
// The gates are deliberately fail-closed; every non-passing shape keeps the
// pre-tl1785 wholesale drop:
//
//  1. Evidence gate — the sidecar must carry the tl1651 per-message corpus
//     (CoveredMessageHashes). Without it there is nothing to attribute with.
//  2. Structural gate (tl1831c v2) — the current sanitized pipeline must have
//     the same length as the stored corpus, and the comparison is per-entry:
//     every slot before the first diverging fingerprint is proven intact
//     (历史条目原样保留), and only from the divergence point onward does the
//     background rebuild recompute anything. The old second clause (pipeline
//     length == covered_count) is GONE: sanitize shortens the pipeline
//     whenever LocalOnly records sit inside the covered prefix — that is the
//     norm, not a rewrite signal. A real structural rewrite still fails here,
//     because it changes the pipeline length against the sealed corpus.
//  3. Role gate (tl1831c v2) — every diverging slot must sit on an assistant
//     or tool PIPELINE slot. The repair family only rewrites assistant wire
//     bytes (tool-call name backfill #4727, truncated-argument repair #3953,
//     decision-receipt folding) and tool bytes (placeholder pairing); a user
//     or system edit is real divergence and still drops. The slot's role is
//     read from the sanitized pipeline itself, never from canonical
//     msgs[i] — the coordinate shift sanitize introduces is exactly what the
//     old read got wrong.
//
// This lane NEVER re-anchors the stored hash and never republishes the
// sidecar: the kept body stays content-invalid, so it serves only through the
// tl1203 bounded stale splice while a forced rebuild replaces it — a
// deliberate contrast with migrateLoadRepairedPrefixHash, whose stronger
// proof (stored == this load's pre-repair disk prefix) justifies restoring the
// fold as fully valid. The single-slot empty-shell corpus migration remains
// the tl1770 乙案 candidate and is intentionally NOT implemented here. The
// transient-block rewrite family (host-injected user-turn decoration
// re-rendered) is also intentionally NOT tolerated here: with only
// fingerprints on the stored side there is no way to prove a user-slot
// difference is transient-only rather than a prose edit, and the tl1203
// fail-closed line is a security钉 (the tl1831b ① dual-format vaccine owns
// that family and was separately downgraded).
func projectionRepairDriftKeepVerdict(st CompactionState, msgs []provider.Message) projectionDriftKeepVerdict {
	n := st.Projection.CoveredCount
	if n <= 0 || n > len(msgs) {
		return projectionDriftKeepVerdict{refusal: "covered_overflow", storedLen: n, currentLen: len(msgs)}
	}
	corpus := st.Projection.CoveredMessageHashes
	if len(corpus) == 0 {
		return projectionDriftKeepVerdict{refusal: "missing_corpus"}
	}
	visible := sanitizedPipeline(msgs, n)
	current := perMessageFingerprints(visible)
	// Structural gate v2: equal pipeline lengths — the per-entry comparison's
	// precondition. Pipeline ≠ covered_count is the LocalOnly norm.
	if len(current) != len(corpus) {
		return projectionDriftKeepVerdict{refusal: "structural", storedLen: len(corpus), currentLen: len(current)}
	}
	var diverging []int
	for i := 0; i < len(corpus); i++ {
		if corpus[i] == current[i] {
			continue
		}
		// Role gate v2: repair rewrites only ever land on assistant/tool
		// pipeline slots. The slot's own role is the truth; canonical
		// coordinates drift when sanitize dropped earlier messages.
		role := string(visible[i].Role)
		switch visible[i].Role {
		case provider.RoleAssistant, provider.RoleTool:
		default:
			return projectionDriftKeepVerdict{refusal: "content", detailIndex: i, detailRole: role, storedLen: len(corpus), currentLen: len(current)}
		}
		diverging = append(diverging, i)
	}
	if len(diverging) == 0 {
		// Whole-prefix hash mismatch with an all-equal per-message corpus is a
		// fingerprint-pipeline discrepancy — fail closed.
		return projectionDriftKeepVerdict{refusal: "no_divergence", storedLen: len(corpus), currentLen: len(current)}
	}
	verdict := projectionDriftKeepVerdict{keep: diverging, storedLen: len(corpus), currentLen: len(current)}
	canonIdx := pipelineCanonicalIndexes(msgs, n)
	for _, i := range diverging {
		verdict.keepRoles = append(verdict.keepRoles, string(visible[i].Role))
		idx := -1
		if i < len(canonIdx) {
			idx = canonIdx[i]
		}
		verdict.keepCanonIdx = append(verdict.keepCanonIdx, idx)
	}
	return verdict
}

// projectionRepairDriftKeep is the tl1785-shaped thin wrapper over
// projectionRepairDriftKeepVerdict: diverging pipeline indexes (non-empty
// when the keep applies), nil on every refusal. The preflight drop path uses
// the verdict form so the refusal keeps its class.
func projectionRepairDriftKeep(st CompactionState, msgs []provider.Message) []int {
	return projectionRepairDriftKeepVerdict(st, msgs).keep
}

type wireFingerprintCall struct {
	ID               string `json:"id,omitempty"`
	Name             string `json:"name,omitempty"`
	Arguments        string `json:"args,omitempty"`
	ThoughtSignature string `json:"ts,omitempty"`
}

type wireFingerprintMsg struct {
	Role               string                      `json:"r"`
	Content            string                      `json:"c,omitempty"`
	Images             []string                    `json:"img,omitempty"`
	Audio              []string                    `json:"aud,omitempty"`
	Video              []string                    `json:"vid,omitempty"`
	ReasoningContent   string                      `json:"rc,omitempty"`
	ReasoningID        string                      `json:"rid,omitempty"`
	ReasoningStatus    string                      `json:"rst,omitempty"`
	ReasoningSignature string                      `json:"rsig,omitempty"`
	ToolCallID         string                      `json:"tid,omitempty"`
	Name               string                      `json:"n,omitempty"`
	ToolCalls          []wireFingerprintCall       `json:"tc,omitempty"`
	ThinkingBlocks     []provider.ThinkingBlock    `json:"tb,omitempty"`
	ResponsesItems     []json.RawMessage           `json:"ri,omitempty"`
	ServerSearch       []provider.ServerSearchCall `json:"ss,omitempty"`
}

func normalizeDigestStringSlice(src []string) []string {
	if len(src) == 0 {
		return nil
	}
	out := make([]string, len(src))
	for i, s := range src {
		out[i] = NormalizeDigestInput(s)
	}
	return out
}

// buildWireFingerprintMsg constructs the provider-visible fingerprint record
// for one message with pre-marshal UTF-8 normalization (tl1938, reusing the
// tl1459F2 NormalizeDigestInput ruling). Go's encoding/json writes `\ufffd`
// (6 ASCII bytes) for raw invalid UTF-8 bytes in memory, whereas after a JSONL
// save/reload cycle json.Unmarshal decodes `\ufffd` into literal UTF-8 U+FFFD
// (3 bytes EF BF BD) which json.Marshal then emits verbatim. Without
// normalizing invalid UTF-8 to literal U+FFFD before json.Marshal, any live
// session whose tool output carried non-UTF-8 bytes (e.g. Windows GBK stdout)
// sealed a sidecar hash that could never match after restart. Valid UTF-8
// strings take NormalizeDigestInput's zero-alloc fast path and keep byte-for-
// byte identical hashes.
func buildWireFingerprintMsg(m provider.Message) wireFingerprintMsg {
	wm := wireFingerprintMsg{
		Role:               NormalizeDigestInput(string(m.Role)),
		Content:            NormalizeDigestInput(m.Content),
		Images:             normalizeDigestStringSlice(m.Images),
		Audio:              normalizeDigestStringSlice(m.Audio),
		Video:              normalizeDigestStringSlice(m.Video),
		ReasoningContent:   NormalizeDigestInput(m.ReasoningContent),
		ReasoningID:        NormalizeDigestInput(m.ReasoningID),
		ReasoningStatus:    NormalizeDigestInput(m.ReasoningStatus),
		ReasoningSignature: NormalizeDigestInput(m.ReasoningSignature),
		ToolCallID:         NormalizeDigestInput(m.ToolCallID),
		Name:               NormalizeDigestInput(m.Name),
	}
	for _, tc := range m.ToolCalls {
		wm.ToolCalls = append(wm.ToolCalls, wireFingerprintCall{
			ID:               NormalizeDigestInput(tc.ID),
			Name:             NormalizeDigestInput(tc.Name),
			Arguments:        NormalizeDigestInput(tc.Arguments),
			ThoughtSignature: NormalizeDigestInput(tc.ThoughtSignature),
		})
	}
	if len(m.ThinkingBlocks) > 0 {
		tb := append([]provider.ThinkingBlock(nil), m.ThinkingBlocks...)
		normalizeDigestStrings(reflect.ValueOf(&tb).Elem(), 0)
		wm.ThinkingBlocks = tb
	}
	if len(m.ResponsesItems) > 0 {
		wm.ResponsesItems = make([]json.RawMessage, len(m.ResponsesItems))
		for i, item := range m.ResponsesItems {
			wm.ResponsesItems[i] = append(json.RawMessage(nil), item...)
		}
	}
	if len(m.ServerSearch) > 0 {
		ss := make([]provider.ServerSearchCall, len(m.ServerSearch))
		for i, item := range m.ServerSearch {
			if len(item.Results) > 0 {
				item.Results = append([]provider.ServerSearchHit(nil), item.Results...)
			}
			ss[i] = item
		}
		normalizeDigestStrings(reflect.ValueOf(&ss).Elem(), 0)
		wm.ServerSearch = ss
	}
	return wm
}

// providerVisibleFingerprint is the stable hash of fields that reach a provider.
func providerVisibleFingerprint(msgs []provider.Message) string {
	wire := make([]wireFingerprintMsg, 0, len(msgs))
	for _, m := range msgs {
		wire = append(wire, buildWireFingerprintMsg(m))
	}
	b, err := json.Marshal(wire)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

var (
	utf8ReplacementBytes = []byte("\uFFFD")
	jsonEscapedFFFDBytes = []byte(`\ufffd`)
)

// migrateInvalidUTF8PrefixHash (tl1938) provides consumer-side compatibility for
// pre-fix sidecars whose hashes were sealed while in-memory tool outputs held
// raw invalid UTF-8 bytes (which Go's json.Marshal encoded as `\ufffd`, whereas
// the reloaded transcript holds literal U+FFFD `EF BF BD`).
//
// Security / fail-closed proof (two independent 128-bit SHA-256 checks):
//  1. Per-slot corpus proof: every diverging slot in CoveredMessageHashes must
//     match bit-for-bit when literal UTF-8 U+FFFD in its marshaled wire record
//     is replaced with `\ufffd` (non-U+FFFD edits can never pass).
//  2. Whole-prefix proof: reassembling the full JSON array with `\ufffd`
//     applied ONLY to those proven diverging slots and literal UTF-8 kept on
//     unchanged slots must match st.Projection.CoveredPrefixHash bit-for-bit.
//
// Only when both proofs match does the lane re-anchor the sidecar's hashes to
// the canonical UTF-8 form, avoiding an unnecessary stale-keep/fallback/rebuild
// cycle across upgrades. Any genuine content or structural edit fails closed.
func migrateInvalidUTF8PrefixHash(st *CompactionState, current []provider.Message) bool {
	if st == nil {
		return false
	}
	n := st.Projection.CoveredCount
	if n <= 0 || n > len(current) {
		return false
	}
	stored := st.Projection.CoveredPrefixHash
	corpus := st.Projection.CoveredMessageHashes
	if stored == "" || len(corpus) == 0 {
		return false
	}
	visible := sanitizedPipeline(current, n)
	if len(visible) != len(corpus) {
		return false
	}
	curFP := perMessageFingerprints(visible)
	diverging := make(map[int]bool)
	for i := range corpus {
		if corpus[i] != curFP[i] {
			diverging[i] = true
		}
	}
	if len(diverging) == 0 {
		return false
	}

	// Proof 1: every diverging slot must match corpus[i] under U+FFFD -> \ufffd.
	for i := range diverging {
		slotJSON, err := json.Marshal([]wireFingerprintMsg{buildWireFingerprintMsg(visible[i])})
		if err != nil || !bytes.Contains(slotJSON, utf8ReplacementBytes) {
			return false
		}
		escaped := bytes.ReplaceAll(slotJSON, utf8ReplacementBytes, jsonEscapedFFFDBytes)
		sum := sha256.Sum256(escaped)
		if hex.EncodeToString(sum[:16]) != corpus[i] {
			return false
		}
	}

	// Proof 2: hybrid whole-prefix JSON array (escaped ONLY on proven diverging
	// slots, verbatim UTF-8 on unchanged slots) must equal stored prefix hash.
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i := range visible {
		if i > 0 {
			buf.WriteByte(',')
		}
		elemJSON, err := json.Marshal(buildWireFingerprintMsg(visible[i]))
		if err != nil {
			return false
		}
		if diverging[i] {
			elemJSON = bytes.ReplaceAll(elemJSON, utf8ReplacementBytes, jsonEscapedFFFDBytes)
		}
		buf.Write(elemJSON)
	}
	buf.WriteByte(']')
	hybridSum := sha256.Sum256(buf.Bytes())
	if hex.EncodeToString(hybridSum[:16]) != stored {
		return false
	}

	currentHash := coveredPrefixHash(current, n)
	if currentHash == "" || currentHash == stored {
		return false
	}
	st.Projection.CoveredPrefixHash = currentHash
	st.Projection.CoveredMessageHashes = curFP
	if st.LastReceipt != nil && st.LastReceipt.CoveredPrefixHash == stored {
		receipt := *st.LastReceipt
		receipt.CoveredPrefixHash = currentHash
		st.LastReceipt = &receipt
	}
	slog.Info("agent: invalid-utf8 round-trip covered prefix migrated",
		"writer", SessionWriterID(),
		"covered_count", n,
		"migrated_slots", len(diverging),
		"msgs", len(current))
	return true
}

// projectionValid reports whether st can be reused for the current transcript.
// 任务638: validity is content-authoritative. The lineage key (workspace |
// branch | model ref) names a prompt-cache namespace, not a validity gate — a
// key change such as a model hot switch rebinds the namespace (see
// rebindProjectionLineage, the runtime twin of LoadProjectionSidecar's
// key-change fallback) instead of invalidating the fold, while real content
// drift still fails closed through the covered-prefix hash inside
// projectionContentValid.
func projectionValid(st CompactionState, msgs []provider.Message) bool {
	if len(st.Projection.Messages) == 0 {
		return false
	}
	return projectionContentValid(st, msgs)
}

// tl1651 fail-path labels for projectionContentValid. Before tl1651 every
// failure below was reported as the single opaque "projection_body_invalid",
// which made the 20261116 14:45 restart incident (projection dropped to a
// 1.21M-token full-canonical view) impossible to attribute. These strings are
// observability-only: they never gate behavior.
const (
	projectionFailNone            = "" // valid
	projectionFailBodyEmpty       = "projection_body_empty"
	projectionFailCoveredOverflow = "covered_count_overflow"
	projectionFailLegacyNoHash    = "legacy_no_hash"
	projectionFailPinned          = "pinned_provenance"
	projectionFailHashMismatch    = "hash_mismatch"
	// tl1983: the paired transcript is PROVABLY a different lineage than the
	// one the state's covered prefix was sealed against — a validation-source
	// mismatch, not staleness. The state must not be destroyed (its own
	// lineage's read paths still own it) and the foreign fold must not serve
	// as a stale fold.
	projectionFailForeignPairing = "foreign_transcript_pairing"
)

// projectionContentValid reports whether st's projection body still matches the
// canonical transcript, independent of provider/model lineage. The covered hash
// is authoritative, except for leading system messages: those live outside the
// folded region and may be refreshed independently after a compaction.
func projectionContentValid(st CompactionState, msgs []provider.Message) bool {
	return projectionInvalidReason(st, msgs) == projectionFailNone
}

// projectionInvalidReason is the tl1651 diagnostic twin of
// projectionContentValid: it returns why the projection body cannot serve the
// wire, with one distinct label per failure exit. The two functions share a
// single logic source — projectionContentValid is exactly "reason is empty" —
// so the labels can never drift from the actual gates. Zero behavior change:
// every branch below mirrors the pre-tl1651 projectionContentValid verbatim.
// tl1644 merge note: tl1644's parallel projectionContentInvalidReason
// (string-literal six-branch variant) was resolved INTO this function as the
// single logic source — tl1644's sidecar-drop WARN consumer reads these
// constants instead. Do not reintroduce a second verdict function.
func projectionInvalidReason(st CompactionState, msgs []provider.Message) string {
	if len(st.Projection.Messages) == 0 {
		return projectionFailBodyEmpty
	}
	n := st.Projection.CoveredCount
	if n <= 0 || n > len(msgs) {
		// tl1983 校验源锚定: covered above the paired transcript's length has
		// two disjoint causes. (a) A genuine truncation INTO the covered
		// region — the rewind/cancel/diet-retire semantics that MUST keep
		// invalidating. (b) A foreign-lineage pairing — the state was sealed
		// on one transcript lineage (the disk canonical) while the read path
		// holds another (a forked tab view); the overflow verdict is the
		// pairing's artifact, not staleness, and destroying the state on it
		// killed a healthy sidecar (the 20261203 13:21 shape: covered=783 of
		// the 800-canonical validated against a 279-message tab view). The
		// sealed per-message corpus separates the two provably; without
		// corpus, fail closed to the historical overflow verdict.
		if foreignTranscriptPairing(st, msgs) {
			return projectionFailForeignPairing
		}
		return projectionFailCoveredOverflow
	}
	// Prefix hash is required; legacy sidecars without it are rebuilt.
	if st.Projection.CoveredPrefixHash == "" {
		return projectionFailLegacyNoHash
	}
	// Readers before v4 did not authenticate pinned revision provenance. Their
	// projections may summarize or omit active pinned state, so fail closed and
	// rebuild a v4 checkpoint from the canonical transcript.
	if st.SchemaVersion < compactionStateSchemaV4 && containsPinnedContextRevision(msgs[:n]) {
		return projectionFailPinned
	}
	if st.SchemaVersion >= compactionStateSchemaV4 &&
		st.Projection.PinnedContextHash != pinnedContextCoverageHash(msgs, n) {
		return projectionFailPinned
	}
	if coveredPrefixHash(msgs, n) == st.Projection.CoveredPrefixHash {
		return projectionFailNone
	}
	if projectionMatchesAfterSystemRefresh(st, msgs, n) {
		return projectionFailNone
	}
	return projectionFailHashMismatch
}

// foreignTranscriptPairing (tl1983) reports whether the validation pairing is
// PROVEN cross-lineage: st's sealed covered prefix cannot be an ancestor of
// msgs. Only the overflow shape (CoveredCount > len(msgs)) can carry the
// proof — a shorter transcript is either a genuine truncation into the
// covered region or a different lineage entirely. Evidence: the sealed
// per-message corpus (CoveredMessageHashes, the tl1651 diagnostic corpus). A
// genuine truncation keeps the overlap byte-identical through the exact
// fingerprint pipeline, so any non-system slot divergence in the overlap
// proves msgs is a different history. Leading system slots are excluded (the
// system-refresh lane — projectionMatchesAfterSystemRefresh semantics: they
// may be refreshed independently of lineage). No corpus (legacy sidecars),
// an empty non-system overlap, or a fully matching overlap cannot prove
// foreignness: the function returns false and the caller keeps the historical
// covered_count_overflow verdict (fail closed). Pure function: reads only its
// arguments. Runs only on the rare overflow shape, at the same cost class as
// the coveredPrefixHash the validation already computes.
func foreignTranscriptPairing(st CompactionState, msgs []provider.Message) bool {
	n := st.Projection.CoveredCount
	if n <= 0 || n <= len(msgs) {
		return false
	}
	stored := st.Projection.CoveredMessageHashes
	if len(stored) == 0 {
		return false
	}
	visible := sanitizedPipeline(msgs, len(msgs))
	if len(visible) == 0 {
		return false
	}
	current := perMessageFingerprints(visible)
	limit := len(stored)
	if len(current) < limit {
		limit = len(current)
	}
	for i := 0; i < limit; i++ {
		if visible[i].Role == provider.RoleSystem {
			continue // system-refresh lane: never proof of foreignness
		}
		if stored[i] != current[i] {
			return true
		}
	}
	// Fully matching overlap (genuine truncation) or an overlap with no
	// non-system slot: nothing proves foreignness either way — fail closed.
	return false
}

// prefixMatchesIgnoringLeadingSystems is the shared system-refresh lane core
// (tl2126): it verifies a prefix mismatch by substituting the SEALED leading
// system messages back into the CURRENT prefix before re-hashing. A match
// proves that only the dynamic system prompt changed — memory/instruction
// refreshes rewrite those slots mid-flight and live outside every fold — so
// the two sealed against each other describe the same conversation. Any user,
// assistant, tool, image, or signed-reasoning edit, any length change, or a
// sealed counterpart that is not system still fails closed.
//
// Single logic source: projectionMatchesAfterSystemRefresh (projection-body
// validation) and the compaction commit/snapshot reconciliation
// (commitSummaryProjection, explicitCompressionSnapshotCurrent) share this
// verdict, so the three judges of "did the conversation change" can never
// drift apart on the system-refresh lane again.
func prefixMatchesIgnoringLeadingSystems(sealed, current []provider.Message, n int, sealedHash string) bool {
	if n <= 0 || n > len(current) {
		return false
	}
	candidate := append([]provider.Message(nil), current[:n]...)
	systems := 0
	for systems < len(candidate) && candidate[systems].Role == provider.RoleSystem {
		if systems >= len(sealed) || sealed[systems].Role != provider.RoleSystem {
			return false
		}
		candidate[systems] = sealed[systems]
		systems++
	}
	if systems == 0 || (systems < len(sealed) && sealed[systems].Role == provider.RoleSystem) {
		return false
	}
	return coveredPrefixHash(candidate, len(candidate)) == sealedHash
}

// projectionMatchesAfterSystemRefresh verifies a covered-prefix mismatch by
// substituting the projection's previous leading system messages into the
// current canonical prefix. A match proves that only the dynamic system prompt
// changed; any user, assistant, tool, image, or signed-reasoning edit still
// fails closed.
func projectionMatchesAfterSystemRefresh(st CompactionState, msgs []provider.Message, n int) bool {
	if n <= 0 || n > len(msgs) || len(st.Projection.Messages) == 0 {
		return false
	}
	return prefixMatchesIgnoringLeadingSystems(st.Projection.Messages, msgs, n, st.Projection.CoveredPrefixHash)
}

// modelVisibleFromProjection splices the projection with any messages appended
// after it was built. LocalOnly messages stay excluded via ModelMessages later.
// tl2152: the canonical tail splice dedups summary copies BY KEY (硬伤② 对策)
// — the canonical-authority summary appended after the body was sealed already
// rides the body; splicing the canonical copy verbatim would serve the digest
// twice (尾部追加 + canonical[C:] 拼接把尾部摘要再拼一次). Dedup is by key,
// not by position: the canonical copy's index moves with every fold.
func modelVisibleFromProjection(proj ContextProjection, canonical []provider.Message) []provider.Message {
	if len(proj.Messages) == 0 {
		return nil
	}
	out := append([]provider.Message(nil), proj.Messages...)
	// Leading system messages are outside every fold. Refresh them from canonical
	// so memory/tool/environment prompt updates do not serve a stale prefix or
	// force a full-history replay.
	for i := 0; i < len(canonical) && i < len(out) && canonical[i].Role == provider.RoleSystem && out[i].Role == provider.RoleSystem; i++ {
		out[i] = canonical[i]
	}
	if proj.CoveredCount >= 0 && proj.CoveredCount < len(canonical) {
		out = append(out, spliceCanonicalTailDedupSummary(proj.Messages, canonical[proj.CoveredCount:])...)
	}
	return out
}

// spliceCanonicalTailDedupSummary filters the canonical tail splice: summary
// messages whose content key already exists in the projection body are
// skipped (the body copy is the one the view serves — 摘要提到 sys 之后、尾部
// 之前的重排在体内已成立). The hot path pays one cheap prefix scan until the
// tail actually contains a summary (zero summaries = zero behavior change for
// 存量会话). The scan also guards WITHIN the tail: two identical copies in one
// tail collapse to one.
func spliceCanonicalTailDedupSummary(body, tail []provider.Message) []provider.Message {
	hasSummary := false
	for _, m := range tail {
		if isCompactionSummary(m) {
			hasSummary = true
			break
		}
	}
	if !hasSummary {
		return tail
	}
	keys := summaryContentKeys(body)
	filtered := make([]provider.Message, 0, len(tail))
	for _, m := range tail {
		if isCompactionSummary(m) {
			key := summaryContentKey(m)
			if keys[key] {
				continue
			}
			if keys == nil {
				keys = map[string]bool{}
			}
			keys[key] = true
		}
		filtered = append(filtered, m)
	}
	return filtered
}

// summaryContentKey keys a summary message by its exact content bytes — the
// body copy and the canonical copy are byte-identical by construction (one
// formatSummaryMessageCovered call, two destinations), so content equality is
// the identity.
func summaryContentKey(m provider.Message) string {
	return summaryContentHash(m.Content)
}

func summaryContentKeys(msgs []provider.Message) map[string]bool {
	var keys map[string]bool
	for _, m := range msgs {
		if isCompactionSummary(m) {
			if keys == nil {
				keys = map[string]bool{}
			}
			keys[summaryContentKey(m)] = true
		}
	}
	return keys
}

// coalesceProjectionUserRuns keeps provider request copies compatible with
// providers that require strict user/assistant alternation. Projection
// sidecars retain logical user-turn boundaries; only the outbound copy is
// merged, leaving canonical history and range anchors untouched.
func coalesceProjectionUserRuns(msgs []provider.Message) []provider.Message {
	if len(msgs) < 2 {
		return msgs
	}
	out := make([]provider.Message, 0, len(msgs))
	for _, msg := range msgs {
		if len(out) == 0 || msg.Role != provider.RoleUser || out[len(out)-1].Role != provider.RoleUser {
			clone := msg
			clone.Images = append([]string(nil), msg.Images...)
			clone.Audio = append([]string(nil), msg.Audio...)
			clone.Video = append([]string(nil), msg.Video...)
			clone.ToolCalls = append([]provider.ToolCall(nil), msg.ToolCalls...)
			clone.ResponsesItems = append([]json.RawMessage(nil), msg.ResponsesItems...)
			clone.ServerSearch = append([]provider.ServerSearchCall(nil), msg.ServerSearch...)
			out = append(out, clone)
			continue
		}

		prev := &out[len(out)-1]
		if isCompactionSummary(msg) && !isCompactionSummary(*prev) {
			prev.Content = strings.TrimRight(msg.Content, "\n") + "\n\n" + prev.Content
		} else {
			prev.Content = strings.TrimRight(prev.Content, "\n") + "\n\n" + msg.Content
		}
		prev.Images = append(prev.Images, msg.Images...)
		prev.Audio = append(prev.Audio, msg.Audio...)
		prev.Video = append(prev.Video, msg.Video...)
		prev.ToolCalls = append(prev.ToolCalls, msg.ToolCalls...)
		prev.ResponsesItems = append(prev.ResponsesItems, msg.ResponsesItems...)
		prev.ServerSearch = append(prev.ServerSearch, msg.ServerSearch...)
	}
	return out
}

// formatSummaryMessage builds the stable user-turn wrapper around a digest.
// tl2128 part 3a: kind names what the digest covers — SummaryKindFull for a
// full compaction summary (its coverage reaches the conversation beginning,
// so it can anchor a recovery/fold view) and SummaryKindRange for a ranges
// note (it represents only its own segment). The marker rides the first line
// inside the wrapper (an explicit kind is trusted directly, 结构不符不推翻),
// so the isCompactionSummary prefix match and every legacy reader stay
// byte-compatible; kind-less messages keep the structural fallback judge.
func formatSummaryMessage(kind, summary string) provider.Message {
	return formatSummaryMessageCovered(kind, summary, -1)
}

// summaryCoveredMarkerPrefix (tl2152 摘要持久化权威迁移) names the coverage
// metadata line of a canonical-authority summary: the canonical message count
// the digest represents (summaryProjectionCommit.covered at write time). It
// sits after the kind line, before the lead header — another self-describing
// text line inside the wrapper (the tl2128 kind-line pattern: 不触 schema，
// 哈希口径不变), so canonical alone carries every number projection recovery
// used to read from the sidecar. The ranges lane (compact_ranges) never adds
// it — 局部摘要照旧只写侧车（注意项④）.
const summaryCoveredMarkerPrefix = "compaction-summary-covered:"

func summaryCoveredLine(covered int) string {
	return fmt.Sprintf("%s %d", summaryCoveredMarkerPrefix, covered)
}

// summaryCoveredOf parses the coverage metadata line of a wrapped summary
// message. 0 = absent or invalid (tl2128-era wrappers) — the caller falls back
// to the lane that does not need it (bookmark recovery). Parsing stops at the
// first non-metadata line after the open tag, so digest text quoting the
// marker can never be read as coverage.
func summaryCoveredOf(m provider.Message) int {
	if !isCompactionSummary(m) {
		return 0
	}
	for _, line := range strings.Split(m.Content, "\n") {
		line = strings.TrimSpace(line)
		if line == summaryTagOpen {
			continue
		}
		if covered, ok := strings.CutPrefix(line, summaryCoveredMarkerPrefix); ok {
			n, err := strconv.Atoi(strings.TrimSpace(covered))
			if err != nil || n <= 0 {
				return 0
			}
			return n
		}
		if !strings.HasPrefix(line, summaryMetadataLinePrefix) {
			return 0
		}
	}
	return 0
}

// formatSummaryMessageCovered is the wrapper builder behind both writers.
// covered >= 0 adds the tl2152 coverage metadata line (the canonical-authority
// full-compression summaries); covered < 0 reproduces formatSummaryMessage
// byte-for-byte. The tl2152 write path constructs the message ONCE and embeds
// the same object in the sidecar body and the canonical transcript, so the two
// copies stay byte-identical and the wire dedup matches keys (硬伤② 对策).
func formatSummaryMessageCovered(kind, summary string, covered int) provider.Message {
	marker := ""
	if kind == SummaryKindFull || kind == SummaryKindRange {
		marker = summaryKindLine(kind) + "\n"
	}
	coverage := ""
	if covered >= 0 {
		coverage = summaryCoveredLine(covered) + "\n"
	}
	return provider.Message{
		Role: provider.RoleUser, Origin: provider.MessageOriginHost,
		Content: summaryTagOpen + "\n" +
			marker + coverage +
			"Summary of earlier conversation (older messages were compacted to save context):\n" +
			summary + "\n" +
			summaryTagClose,
	}
}
