package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"reasonix/internal/fileutil"
	fileencoding "reasonix/internal/fileutil/encoding"
	"reasonix/internal/provider"
	"reasonix/internal/store"
	"strconv"
	"strings"
)

const (
	sessionEventSchemaVersion = 1
	sessionEventTypeReplace   = "replace"
	sessionEventTypeAppend    = "append"
	// tl1430: head_switch records a version-switch decision (which transcript
	// became the conversation's authoritative main line). It carries no
	// transcript messages - replay skips it - so the event log stays
	// append-only history: a switch never rewrites, moves, or deletes prior
	// events on either side of the switch.
	sessionEventTypeHeadSwitch = "head_switch"
	// sessionEventReplayMaxBytes caps decoder input before encoding/json can
	// allocate an arbitrarily large record. The ceiling still accommodates
	// image-bearing histories while keeping corrupt logs from exhausting RAM.
	// A byte limit alone is insufficient: a compact JSON array can expand into
	// a much larger graph of messages and event records after decoding.
	// 400k: a real 467MB session (task 187 follow-up, 2026-09-20) carries 100,001
	// records and hit the old 100k cap on every tab switch - the replay ran to
	// record 100001, failed, and the switch stalled for seconds each time. The
	// byte hard ceiling (1 GiB) remains the real memory gate; these caps only
	// need to stay above what a sub-1GiB log can legitimately contain.
	sessionEventReplayMaxRecords         = 400_000
	sessionEventReplayMaxMessages        = 400_000
	sessionEventReplayMaxCollectionItems = 400_000
	sessionEventProbeMaxBytes            = int64(4 << 10)
	// sessionEventReplayCompactHeadroom keeps the records-aware compaction
	// trigger (task 193) ahead of the replay caps: Save compacts at 50% of
	// the record cap so a live turn's remaining appends never push the log
	// past the replay gate. Widened from 40_000 (90% trigger) to 200_000
	// (50% trigger) on 2026-09-27 user decision - folding at 360k records
	// was too late; the byte-side gate below is untouched.
	sessionEventReplayCompactHeadroom = 200_000
	// sessionEventLogCompactFloor is the smallest log size that can trigger
	// event-log maintenance, so short sessions never pay a checkpoint rewrite.
	sessionEventLogCompactFloor = int64(256 << 10)
	// sessionEventLogCompactFactor bounds the log at this multiple of the live
	// transcript's encoded size; past it the log is rewritten to one replace
	// event so replace-heavy histories (rewind and recovery) cannot grow the
	// file without bound.
	sessionEventLogCompactFactor = int64(4)
)

// defaultSessionEventReplayMaxBytes is the ordinary ceiling for decoder input.
// A var rather than a const so tests can lower it and exercise the adaptive path with a
// small file. The adaptive allowance only applies while this is the effective budget, so
// without this the real situation - a log larger than the default - needs a 128 MiB fixture.
var defaultSessionEventReplayMaxBytes = int64(128 << 20)

// sessionEventReplayMaxBytes is a var, not a const: the repair override below
// adjusts it at startup.
var sessionEventReplayMaxBytes = defaultSessionEventReplayMaxBytes

// sessionEventReplayMaxMBEnv raises that ceiling for one run, in mebibytes.
//
// A recovery copy that no longer takes the full save path never runs the fold
// check (it lives on the save path), so its event log can grow past the ceiling
// without ever being folded. The loader then refuses the session on purpose - it
// must not fall back to an older checkpoint, because the log may hold newer turns -
// which leaves a session that cannot be opened by any normal action and whose
// newest content is invisible.
//
// This override is the way out of that deadlock without touching any session file:
// open the session once with a raised ceiling, save it, and the fold on the save
// path rewrites the log to a normal size. It is deliberately an environment
// variable rather than a setting, because it is a repair tool, not a preference.
const sessionEventReplayMaxMBEnv = "REASONIX_SESSION_REPLAY_MAX_MB"

func init() {
	raw := strings.TrimSpace(os.Getenv(sessionEventReplayMaxMBEnv))
	if raw == "" {
		return
	}
	mb, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || mb <= 0 {
		return
	}
	sessionEventReplayMaxBytes = mb << 20
}

// ErrSessionReplayLimitExceeded identifies a session that was left untouched
// because replaying it would exceed the process safety budget. Callers must not
// fall back to an older checkpoint: the event log may contain newer turns.
var ErrSessionReplayLimitExceeded = errors.New("session history exceeds safe replay limits")

// SessionReplayLimitError carries machine-readable diagnostics while keeping
// Error free of local paths for Desktop surfaces that display startup errors.
type SessionReplayLimitError struct {
	Path     string
	Resource string
	Value    int64
	Limit    int64
}

func (e *SessionReplayLimitError) Error() string {
	if e == nil {
		return ErrSessionReplayLimitExceeded.Error()
	}
	return fmt.Sprintf("%s: %s=%d, limit=%d; session files were left unchanged",
		ErrSessionReplayLimitExceeded, e.Resource, e.Value, e.Limit)
}

func (e *SessionReplayLimitError) Unwrap() error {
	return ErrSessionReplayLimitExceeded
}

type sessionReplayLimits struct {
	maxBytes           int64
	maxRecords         int
	maxMessages        int
	maxCollectionItems int
}

var defaultSessionReplayLimits = sessionReplayLimits{
	maxBytes:           sessionEventReplayMaxBytes,
	maxRecords:         sessionEventReplayMaxRecords,
	maxMessages:        sessionEventReplayMaxMessages,
	maxCollectionItems: sessionEventReplayMaxCollectionItems,
}

// SessionReplayLimits is the exported mirror of the private replay budget so a
// desktop-panel test can narrow it without a 1 GiB fixture (task 1039: the
// panel must degrade when the replay is refused, not fail the whole page).
type SessionReplayLimits struct {
	MaxBytes           int64
	MaxRecords         int
	MaxMessages        int
	MaxCollectionItems int
}

// DefaultSessionReplayLimitsForTest returns the current process-wide replay
// budget as the exported mirror.
func DefaultSessionReplayLimitsForTest() SessionReplayLimits {
	return SessionReplayLimits{
		MaxBytes:           defaultSessionReplayLimits.maxBytes,
		MaxRecords:         defaultSessionReplayLimits.maxRecords,
		MaxMessages:        defaultSessionReplayLimits.maxMessages,
		MaxCollectionItems: defaultSessionReplayLimits.maxCollectionItems,
	}
}

// SetSessionReplayLimitsForTest swaps the process-wide replay budget for one
// test and returns the restore func. Production callers never touch it.
func SetSessionReplayLimitsForTest(l SessionReplayLimits) (restore func()) {
	saved := defaultSessionReplayLimits
	defaultSessionReplayLimits = sessionReplayLimits{
		maxBytes:           l.MaxBytes,
		maxRecords:         l.MaxRecords,
		maxMessages:        l.MaxMessages,
		maxCollectionItems: l.MaxCollectionItems,
	}
	return func() { defaultSessionReplayLimits = saved }
}

// sessionReplayMaxBytesHard is the ceiling the adaptive allowance below will not
// exceed, so a corrupt or absurdly large file still cannot exhaust memory.
const sessionReplayMaxBytesHard = int64(1024 << 20)

// limitsForSessionLog raises the byte limit to fit the log actually on disk.
//
// The limit exists so a damaged log cannot exhaust memory by decoding into a much
// larger graph. Its default is sized for ordinary histories, but a session that
// grows past it loses everything: the loader must not fall back to an older
// checkpoint, because the log may hold newer turns, so exceeding the limit means
// the session cannot be opened at all and its newest content is invisible.
//
// The file size is known before decoding, so the limit can be sized to the file
// rather than refusing it - an allowance of the file plus a quarter, never above
// the hard ceiling. The record and message caps still apply, so a small file that
// expands into a huge graph is still refused.
func limitsForSessionLog(path string, limits sessionReplayLimits) sessionReplayLimits {
	// Only the default budget adapts. A caller that set maxBytes itself did so deliberately -
	// a test pinning that the budget is enforced, or a deliberately tight allowance - and
	// enlarging it would quietly make that setting a no-op. A caller using the default has
	// expressed no size, which is exactly what this exists to supply.
	if limits.maxBytes != defaultSessionEventReplayMaxBytes {
		return limits
	}
	// tl 1172 L2: the read-path materialization chokepoint. Every replay budget
	// flows through here (probe/load/health/selfheal/replay), so a compressed-
	// at-rest log (.events.jsonl.zst only) materializes before its size is
	// measured and the budget below is sized on the same plaintext world as
	// before the archive existed. 明文在时一次 stat 短路，热路径零增量。
	if _, err := ensureSessionEventLogPlain(path); err != nil {
		return limits
	}
	size := sessionEventLogSize(path)
	if size <= 0 {
		return limits
	}
	want := size + size/4
	if want <= limits.maxBytes {
		return limits
	}
	if want > sessionReplayMaxBytesHard {
		want = sessionReplayMaxBytesHard
	}
	limits.maxBytes = want
	return limits
}

// replayFromTrailingReplace salvages an oversized log by replaying only its
// trailing replace event (a full-transcript snapshot). It scans the tail of the
// file backwards for the last replace record, decodes that single record under
// the same limits, and - on success - returns it as the replay result. Any
// failure (no replace found, oversized snapshot, decode error) reports ok=false
// so the caller falls back to the original refusal; this path never weakens the
// memory gate for logs without a snapshot to stand on.
func replayFromTrailingReplace(ctx context.Context, path string, limits sessionReplayLimits) (sessionEventReplay, bool) {
	const tailChunk = 16 << 20
	f, err := os.Open(path)
	if err != nil {
		return sessionEventReplay{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() <= 0 {
		return sessionEventReplay{}, false
	}
	read := int64(tailChunk)
	if read > info.Size() {
		read = info.Size()
	}
	buf := make([]byte, read)
	n, err := f.ReadAt(buf, info.Size()-read)
	if b := startupReads(ctx); b != nil && n > 0 {
		b.files++
		b.rescue += int64(n)
	}
	if err != nil {
		return sessionEventReplay{}, false
	}
	// Drop the partial trailing line (the file is append-only jsonl).
	if end := len(buf) - 1; end >= 0 && buf[end] == '\n' {
		buf = buf[:end]
	}
	lines := strings.Split(string(buf), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || !strings.Contains(line, `"type":"`+sessionEventTypeReplace+`"`) {
			continue
		}
		var rec struct {
			sessionEventRecord
			MessagesRaw json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return sessionEventReplay{}, false
		}
		if rec.SchemaVersion != sessionEventSchemaVersion || rec.Type != sessionEventTypeReplace {
			return sessionEventReplay{}, false
		}
		// Replay the snapshot together with every append that followed it -
		// replaying the snapshot alone would silently drop those appends. The
		// tail (snapshot + appends) is re-replayed through the same limits via
		// a temp file; if the tail alone still exceeds the caps, give up.
		tail := strings.Join(lines[i:], "\n")
		if strings.Count(tail, "type") > limits.maxRecords {
			return sessionEventReplay{}, false
		}
		tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".selfheal-*")
		if err != nil {
			return sessionEventReplay{}, false
		}
		tmpName := tmp.Name()
		defer os.Remove(tmpName)
		if _, err := tmp.WriteString(tail); err != nil {
			tmp.Close()
			return sessionEventReplay{}, false
		}
		if err := tmp.Close(); err != nil {
			return sessionEventReplay{}, false
		}
		recovered, err := replaySessionEventLogWithLimits(tmpName, limits, nil)
		if err != nil {
			return sessionEventReplay{}, false
		}
		slog.Warn("session: recovered oversized log by replaying from its trailing replace snapshot",
			"path", path, "recoveredMessages", len(recovered.msgs), "snapshotRevision", rec.Revision)
		recovered.recoveredFromReplace = true
		return recovered, true
	}
	return sessionEventReplay{}, false
}

func sessionReplayLimitError(path, resource string, value, limit int64) error {
	err := &SessionReplayLimitError{Path: path, Resource: resource, Value: value, Limit: limit}
	slog.Warn("session: refusing unsafe event-log replay",
		"path", path, "resource", resource, "value", value, "limit", limit)
	return err
}

type sessionEventRecord struct {
	SchemaVersion int                `json:"schema_version"`
	Type          string             `json:"type"`
	Revision      int64              `json:"revision,omitempty"`
	BaseRevision  int64              `json:"base_revision,omitempty"`
	MessageIndex  int                `json:"message_index,omitempty"`
	Messages      []provider.Message `json:"messages,omitempty"`
	ContentDigest string             `json:"content_digest,omitempty"`
	WriterID      string             `json:"writer_id,omitempty"`
	Reason        string             `json:"reason,omitempty"`
	// tl1430 head_switch bookkeeping: which transcript gave up and which
	// became the authoritative main line. Empty on replace/append events;
	// old readers ignore the unknown fields, so the wire format stays
	// forward-compatible.
	HeadFrom  string    `json:"head_from,omitempty"`
	HeadTo    string    `json:"head_to,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// sessionEventWireRecord keeps the messages array encoded until the replay
// budget has been checked. Decoding directly into sessionEventRecord would
// materialize every provider.Message before replay could enforce maxMessages.
type sessionEventWireRecord struct {
	SchemaVersion int             `json:"schema_version"`
	Type          string          `json:"type"`
	Revision      int64           `json:"revision,omitempty"`
	BaseRevision  int64           `json:"base_revision,omitempty"`
	MessageIndex  int             `json:"message_index,omitempty"`
	Messages      json.RawMessage `json:"messages,omitempty"`
	ContentDigest string          `json:"content_digest,omitempty"`
	WriterID      string          `json:"writer_id,omitempty"`
	Reason        string          `json:"reason,omitempty"`
	HeadFrom      string          `json:"head_from,omitempty"`
	HeadTo        string          `json:"head_to,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
}

type sessionEventIndex struct {
	SchemaVersion int       `json:"schema_version"`
	LogSize       int64     `json:"log_size"`
	MessageCount  int       `json:"message_count"`
	Revision      int64     `json:"revision"`
	ContentDigest string    `json:"content_digest"`
	WriterID      string    `json:"writer_id"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func SessionEventLogPath(sessionPath string) string {
	return store.SessionEventLog(sessionPath)
}

func SessionEventIndexPath(sessionPath string) string {
	return store.SessionEventIndex(sessionPath)
}

// sessionEventLogSize reports the size of the event log for a session. Callers pass either
// shape of path: the session path, or the already-resolved log path that sessionEventLogState
// carries as st.path. Since task 475 the either-shape normalization lives in
// store.ResolveSessionEventLog; before that, the inline suffix branch here was
// the incident site - store.SessionEventLog appends its suffix unconditionally,
// so applying it to "x.events.jsonl" yielded "x.events.events.jsonl", which
// stats as missing and reported zero.
//
// That zero was not harmless. limitsForSessionLog reads a non-positive size as "nothing to
// size against", so it kept the default budget and the adaptive allowance silently became a
// no-op for every caller holding a resolved path - which is why the oversize session needed
// four attempts (task 104).
//
// Deliberately not a fallback chain over both candidates: while a legacy session is being
// migrated the log does not exist yet but the legacy .jsonl does, and counting the legacy
// file as the log would size a budget for the wrong file.
func sessionEventLogSize(sessionPath string) int64 {
	if sessionPath == "" {
		return 0
	}
	// 任务 475（X6 模式 J）：两种入参形态（会话路径 / 已解析事件日志路径）统一
	// 在 store.ResolveSessionEventLog 归一——这里的后缀分支就是 task 104 事故
	// （x.events.events.jsonl 计出 0）的原发地，现已收口。
	path := store.ResolveSessionEventLog(sessionPath)
	if path == "" {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return 0
	}
	return info.Size()
}

// sessionEventIndexNearCap reports whether the persisted event index shows a
// message count approaching the replay record caps (task 193 long fix). The
// replay caps count every event line; messages are their dominant component in
// schema-2 streams (patches/rewinds/meta are a few percent), so the index's
// MessageCount scaled by a small safety factor is a cheap stand-in for a count
// that would otherwise require re-reading the whole log. A missing or damaged
// index is conservative: it reports false and lets the byte-size gate decide.
func sessionEventIndexNearCap(sessionPath string) bool {
	idx, err := readSessionEventIndex(sessionPath)
	if err != nil || idx == nil || idx.MessageCount <= 0 {
		return false
	}
	estimated := int(float64(idx.MessageCount) * 1.05)
	return estimated > sessionEventReplayMaxRecords-sessionEventReplayCompactHeadroom
}

// sessionEventLogOversized reports whether the automatic gate should rotate
// the event log. The task-333 rotation mode decides the judgment: "off" never
// rotates and leaves a greppable per-session WARN when the log is over the
// built-in limit, "manual" (default) keeps today's built-in factor judgment
// exactly, and "auto" applies the configured factor plus the optional MiB cap
// (OR). path is only attributed in the off-mode WARN so the skip is
// diagnosable per session (review finding, 2026-09-28).
// 任务 373 R4 备料：跳过 WARN 的按路径限频（warnRotateSkipOnce，现用于
// off 模式跳过条目）。auto cap 之下「fold 不回本」的会话（live 内容本身超
// cap，瘦身救不了）每次保存都命中同一条 WARN，2026-10-10 实测单日 847 行、
// 峰值 20 行/分钟——该条已由 710 的 size-regime 限频接管（下段）。
//
// 任务 710: the "fold would not shrink it" WARN used to fire on every full
// save — 847 lines over 7.4h on fork开发-新5 — turning a one-time diagnosis
// into log noise on top of the IO storm. The condition is a property of the
// log/content size pair, not of the save: warn once per size regime instead
// (re-warn when the log grows ≥10% past the last warned size), and carry the
// remediation in the message so the operator has an exit, not just a verdict.
func sessionEventLogOversized(path string, logSize, contentBytes int64) bool {
	cfg := currentEventsRotation()
	switch cfg.mode {
	case eventsRotationOff:
		if eventsLogAboveFactor(logSize, contentBytes, float64(sessionEventLogCompactFactor)) {
			warnRotateSkipOnce(path, "session: oversized event log left in place (events auto rotation off)",
				"path", path, "logSize", logSize, "contentBytes", contentBytes)
		}
		return false
	case eventsRotationAuto:
		if eventsLogAboveFactor(logSize, contentBytes, cfg.factor) {
			return true
		}
		if cfg.capMB > 0 && logSize > cfg.capMB<<20 {
			// Upstream #10970 fold discipline (task 339): fold only when the
			// fold actually shrinks the log. Over the configured cap but not
			// over the factor, the folded log (~content) would land at or above
			// the size it replaced - rewriting it on every save is pure IO.
			if EventsFoldProfitable(logSize, contentBytes) {
				return true
			}
			// tl 1285: the estimate saying "<10%" is no longer the verdict.
			// (a) Probe: authorize the real maintenance fold and judge by the
			//     caller-reported measurement (noteSessionFoldOutcome) — the
			//     estimate and the actual product can diverge, and only a
			//     measurement settles it. The 1073 P1-a inner rescue that used
			//     to sit here (EventsFoldProfitable(logSize*8/10, ·)) required
			//     content ≤ 0.72·log inside a content > 0.9·log branch:
			//     contradictory, provably dead, removed.
			// (b) Floor: foldProbeMaxStrikes consecutive measured no-gains prove
			//     the fold floor; only then does this regime skip the fold, with
			//     the greppable WARN, while the save tail engages the lossless
			//     zstd floor archive so the on-disk size still comes down. A
			//     ~10% regrowth re-arms the ladder — the old estimate-only
			//     "left in place" exemption (pinned forever; 107.3MB WARN
			//     incident 20261026, replay-cost harm tl1279/tl1284) is gone.
			if foldProbeFloorReached(path, logSize) {
				// Hand this save's floor verdict to the save tail: the lossless
				// floor archive consumes it there, decoupled from the post-write
				// log size (a schema-1 floor save appends a full replace record
				// and roughly doubles the log after this judgment).
				foldProbeNoteFloorSeen(path)
				warnFoldWouldNotShrink(path, logSize, contentBytes, cfg.capMB)
				return false
			}
			return true
		}
		return false
	default: // manual: today's built-in gate
		return eventsLogAboveFactor(logSize, contentBytes, float64(sessionEventLogCompactFactor))
	}
}

// 任务 373 R4 备料：over-size 跳过 WARN 的限频（键=路径+文案）。瘦不动的会话
// （live 超 cap、fold 不回本）每逢保存必命中同一条 WARN，重复条目不携带任何
// 新信息，反而把 desktop.log 里真正的新事件淹没——限频不是静音：首次必发，
// 冷却期内同键只累计抑制数，下次发出时随行带出（304 纪律：抑制了多久、多少
// 条，有据可查，与桌面侧 perfWarnGate 同一语义）。文案入键：换文案（如轮换
// 模式变更）视为新信息，各得一次首警。
const (
	eventsRotateWarnCooldown = 15 * time.Minute
	// 路径数以会话数为上界，4096 只是防御性帽：万一被病态调用方撑大，整体
	// 重置（代价是冷却状态清零、至多一波重发），不做逐条淘汰猜测。
	eventsRotateWarnMaxPaths = 4096
)

var (
	eventsRotateWarnMu   sync.Mutex
	eventsRotateWarnMemo = make(map[string]eventsRotateWarnState)
)

type eventsRotateWarnState struct {
	lastAt     time.Time
	suppressed int
}

// warnRotateSkipOnce emits msg for path at most once per cooldown window;
// suppressed repeats are counted and carried into the next emission. The
// cooldown key is (path, msg): identical repeats carry no new information and
// are what the gate exists for, while a different message on the same session
// (a rotation-mode change) is new information and gets its own first emission.
func warnRotateSkipOnce(path, msg string, fields ...any) {
	key := path + "\x00" + msg
	now := time.Now()
	eventsRotateWarnMu.Lock()
	if len(eventsRotateWarnMemo) >= eventsRotateWarnMaxPaths {
		eventsRotateWarnMemo = make(map[string]eventsRotateWarnState)
	}
	memo := eventsRotateWarnMemo[key]
	if now.Sub(memo.lastAt) < eventsRotateWarnCooldown {
		memo.suppressed++
		eventsRotateWarnMemo[key] = memo
		eventsRotateWarnMu.Unlock()
		return
	}
	suppressed := memo.suppressed
	eventsRotateWarnMemo[key] = eventsRotateWarnState{lastAt: now}
	eventsRotateWarnMu.Unlock()
	if suppressed > 0 {
		fields = append(fields, "suppressed", int64(suppressed))
	}
	slog.Warn(msg, fields...)
}

// foldNoShrinkWarnState is the per-path rate limiter for the "fold would not
// shrink it" WARN. The guard map is bounded: sessions are few, and when the
// bound is hit the oldest entry is dropped — a re-warned stale session is a
// cosmetic cost, an unbounded map is a leak.
type foldNoShrinkWarnState struct {
	mu       sync.Mutex
	lastSize map[string]int64
}

var foldNoShrinkWarn = foldNoShrinkWarnState{lastSize: map[string]int64{}}

// foldNoShrinkReWarnGrowth is the log growth fraction that re-arms the WARN:
// below it the condition is unchanged, so repeating it every save would only
// repeat the storm's log noise (847× on the 710 incident session).
const foldNoShrinkReWarnGrowth = 1.10

func warnFoldWouldNotShrink(path string, logSize, contentBytes, capMB int64) {
	foldNoShrinkWarn.mu.Lock()
	last, seen := foldNoShrinkWarn.lastSize[path]
	if seen && float64(logSize) < float64(last)*foldNoShrinkReWarnGrowth {
		foldNoShrinkWarn.mu.Unlock()
		return
	}
	if len(foldNoShrinkWarn.lastSize) > 64 {
		foldNoShrinkWarn.lastSize = map[string]int64{path: logSize}
	} else {
		foldNoShrinkWarn.lastSize[path] = logSize
	}
	foldNoShrinkWarn.mu.Unlock()
	// The message text up to the closing paren is a grep contract (task 339
	// rescue tests and on-device log triage key on "fold would not shrink it");
	// the remediation rides in structured attrs, not in the prefix.
	// tl 1285: this WARN now fires only at the MEASURED fold floor
	// (foldProbeMaxStrikes consecutive no-gain probe folds), and the save tail
	// archives the log losslessly right after — "left in place" is a per-regime
	// state, never the permanent verdict it used to be.
	slog.Warn("session: oversized event log left in place (fold would not shrink it)",
		"path", path, "logSize", logSize, "contentBytes", contentBytes, "capMB", capMB,
		"reason", "live content is at least nine tenths of the log and measured probe folds freed <10% twice in a row, so folding history cannot get under the cap",
		"remedy", "the save tail archives this log losslessly (zstd) once per growth regime; or compact/redact the transcript (SaveRewriteCompact path), archive to a new session, or raise events rotation capMB")
}

// sessionEventReplay is the result of a tolerant event-log replay: the
// transcript up to the last cleanly applied record, plus enough bookkeeping
// for writers to self-heal a torn tail.
type sessionEventReplay struct {
	msgs []provider.Message
	// recoveredFromReplace marks a replay salvaged from the log's trailing
	// replace snapshot after the live record count exceeded the replay caps.
	recoveredFromReplace bool
	// collectionItems counts the elements in every JSON array nested below a
	// live message. Keeping this alongside msgs bounds slices such as tool calls,
	// images, memory citations, and interrupted-turn recovery metadata without
	// coupling replay safety to today's provider.Message field list.
	collectionItems int
	// times mirrors msgs with each message's record CreatedAt. Replace events
	// collapse per-turn history, so their messages get the zero time and
	// callers fall back to coarser timestamps.
	times []time.Time
	// records counts cleanly applied events.
	records int
	// lastRevision is the Revision field of the last cleanly applied record —
	// the ledger position the log itself encodes. tl1383: the branch-meta
	// sidecar IS the CAS ledger, so a meta whose revision disagrees with this
	// value is a wrong-generation sidecar (a promote that moved a fork's meta
	// under the main name), and reconciliation aligns the meta to it.
	lastRevision int64
	// lastGoodEnd is the byte offset just past the last cleanly applied
	// record; truncating the log here drops only undecodable bytes.
	lastGoodEnd int64
	// size is the log size that was replayed.
	size int64
	// damaged is set when replay stopped early on a torn/corrupt record or a
	// broken append chain. The prefix in msgs is still a valid historical
	// state.
	damaged bool
}

// replaySessionEventLog decodes an event log tolerantly: decoding stops at the
// first record that fails to parse or chain, and the state up to that point is
// returned with damaged=true so writers can self-heal. Unsupported schema
// versions and unknown event types stay hard errors — they mean a newer writer
// owns this log, and truncating it would discard that writer's data.
func replaySessionEventLog(path string) (sessionEventReplay, error) {
	return replaySessionEventLogWithLimits(path, defaultSessionReplayLimits, nil)
}

func replaySessionEventLogWithLimits(path string, limits sessionReplayLimits, hasher *sessionTranscriptHasher) (sessionEventReplay, error) {
	// Size the byte budget to the file before deciding anything about it. The budget exists so a
	// damaged log cannot exhaust memory while decoding, and the size is known here - refusing an
	// oversize log instead of sizing to it left sessions that were fractions of a percent over
	// the default permanently unopenable (task 104). Applied at every entry that has a path, so
	// no caller has to remember; the record, message and collection caps are untouched and the
	// adaptive allowance keeps its own 1 GiB ceiling.
	limits = limitsForSessionLog(path, limits)
	return replaySessionEventLogWithContext(context.Background(), path, limits, hasher)
}

func replaySessionEventLogWithContext(ctx context.Context, path string, limits sessionReplayLimits, hasher *sessionTranscriptHasher) (sessionEventReplay, error) {
	// This is the implementation every caller funnels into, so the sizing lives here as well
	// as on the wrappers above: a caller that reaches past them (session_load.go does, to pass a
	// context) would otherwise decide the budget from the default instead of the file. Idempotent
	// where the levels nest - limitsForSessionLog returns the input unchanged when the file fits.
	limits = limitsForSessionLog(path, limits)
	return replaySessionEventLogResumed(ctx, path, 0, sessionEventReplay{}, limits, hasher)
}

// replaySessionEventLogResumed is the tl2169 generalization of the schema-1
// replay: it applies every record from byte offset `from` onward on top of
// `base`, so an append-only log whose cached prefix is still good only pays
// the decode of the new tail (the magpie contract: "a file that only grew is
// read from where it was left"). from=0 with an empty base is exactly the
// historical full replay — replaySessionEventLogWithContext is that call — so
// save/recovery/index consumers keep their byte-identical behavior without
// knowing the resume form exists.
//
// Resume safety is inherited from the append-chain contract the writer already
// upholds: every append record must carry MessageIndex == len(replay.msgs), so
// a resumed replay that starts on bytes which are not a pure continuation of
// base fails the chain the same way a full replay would, and the caller falls
// back to a full replay (session_replay_cache.go does exactly that on any
// damaged/error delta). A replace record inside the delta is NOT a divergence:
// it redefines the transcript from scratch, so applying it resets msgs, times,
// collectionItems and the hasher exactly like the full replay would, and both
// forms converge on identical bytes again.
//
// base.msgs/base.times are treated as read-only: the resumed replay copies
// them into fresh backing arrays before its first append, so a cached prefix
// (or a concurrent reader's snapshot) is never mutated in place.
func replaySessionEventLogResumed(ctx context.Context, path string, from int64, base sessionEventReplay, limits sessionReplayLimits, hasher *sessionTranscriptHasher) (sessionEventReplay, error) {
	if err := ctx.Err(); err != nil {
		return sessionEventReplay{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return sessionEventReplay{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return sessionEventReplay{}, err
	}
	// Resume on fresh backing arrays (tl2169): base slices may alias the
	// replay cache; append must never write past their len into shared memory.
	resumed := sessionEventReplay{
		msgs:            make([]provider.Message, len(base.msgs), len(base.msgs)+8),
		times:           make([]time.Time, len(base.times), len(base.times)+8),
		records:         base.records,
		collectionItems: base.collectionItems,
		lastRevision:    base.lastRevision,
		lastGoodEnd:     base.lastGoodEnd,
	}
	copy(resumed.msgs, base.msgs)
	copy(resumed.times, base.times)
	replay := resumed
	replay.size = info.Size()
	if info.Size() > limits.maxBytes {
		return replay, sessionReplayLimitError(path, "encoded_bytes", info.Size(), limits.maxBytes)
	}
	if from > 0 {
		if from > info.Size() {
			return replay, fmt.Errorf("decode session event log %s: resume offset %d beyond log size %d", path, from, info.Size())
		}
		if _, err := f.Seek(from, io.SeekStart); err != nil {
			return replay, err
		}
	}
	// Stat and read are not atomic across processes. LimitReader keeps a log
	// that grows after Stat inside the same byte budget. The resumed form
	// counts its budget from the resume offset, so the delta decode can never
	// exceed what a full replay of the same file would have been allowed.
	limited := &io.LimitedReader{R: &contextReader{ctx: ctx, reader: f}, N: limits.maxBytes + 1 - from}
	if b := startupReads(ctx); b != nil {
		bytes := &b.full
		if from > 0 {
			bytes = &b.tail
		}
		limited.R = &startupDecoderReader{Reader: limited.R, batch: b, bytes: bytes}
	}
	dec := json.NewDecoder(limited)
	for {
		if err := ctx.Err(); err != nil {
			return replay, err
		}
		var rec sessionEventWireRecord
		if err := dec.Decode(&rec); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return replay, ctxErr
			}
			if limited.N == 0 {
				return replay, sessionReplayLimitError(path, "encoded_bytes", limits.maxBytes+1, limits.maxBytes)
			}
			if errors.Is(err, io.EOF) {
				return replay, nil
			}
			replay.damaged = true
			return replay, nil
		}
		if rec.SchemaVersion != sessionEventSchemaVersion {
			return replay, fmt.Errorf("decode session event log %s: unsupported schema version %d", path, rec.SchemaVersion)
		}
		if replay.records >= limits.maxRecords {
			// Task 193: refusing outright freezes the session - every later open
			// re-replays the same 400k+ records and dies at the same line, so the
			// transcript stays unreachable no matter how many times the user
			// retries. A trailing replace event is a full-snapshot replay on its
			// own, so try to salvage the session from it before giving up.
			if recovered, ok := replayFromTrailingReplace(ctx, path, limits); ok {
				return recovered, nil
			}
			return replay, sessionReplayLimitError(path, "event_records", int64(replay.records+1), int64(limits.maxRecords))
		}
		ok, hardErr := applySessionEventWireRecord(ctx, path, rec, &replay, limits, hasher)
		if hardErr != nil {
			return replay, hardErr
		}
		if !ok {
			replay.damaged = true
			return replay, nil
		}
		replay.records++
		if rec.Type != sessionEventTypeHeadSwitch {
			replay.lastRevision = rec.Revision
		}
		// tl2169: absolute offset — the decoder counts from the resume seek
		// position, and lastGoodEnd must stay an absolute byte offset (the
		// cache and the schema-2 resume path both seek on it directly).
		replay.lastGoodEnd = from + dec.InputOffset()
	}
}

// applySessionEventWireRecord folds one decoded wire record into replay.
// The single fold for every replay consumer — the full pass
// (replaySessionEventLogWithContext) and the tl2132 R2 tail extension
// (replaySessionEventLogTailWithContext) share it, so the two loops cannot
// drift apart (failure-mode ①: one fold, two loops, never two folds).
//
// ok=false marks an undecodable record (the caller stops with damaged=true);
// hardErr is reserved for ctx cancellation, replay-limit breaches and
// unsupported event types — the same precedence the inline switch always had.
func applySessionEventWireRecord(ctx context.Context, path string, rec sessionEventWireRecord, replay *sessionEventReplay, limits sessionReplayLimits, hasher *sessionTranscriptHasher) (ok bool, hardErr error) {
	switch rec.Type {
	case sessionEventTypeReplace:
		msgs, collectionItems, err := decodeSessionEventMessages(ctx, path, rec.Messages, 0, 0, limits)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return false, ctxErr
			}
			if errors.Is(err, ErrSessionReplayLimitExceeded) {
				return false, err
			}
			return false, nil
		}
		replay.msgs = msgs
		replay.collectionItems = collectionItems
		replay.times = make([]time.Time, len(replay.msgs))
		hasher.rehash(msgs)
	case sessionEventTypeAppend:
		if rec.MessageIndex != len(replay.msgs) {
			return false, nil
		}
		msgs, collectionItems, err := decodeSessionEventMessages(ctx, path, rec.Messages, len(replay.msgs), replay.collectionItems, limits)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return false, ctxErr
			}
			if errors.Is(err, ErrSessionReplayLimitExceeded) {
				return false, err
			}
			return false, nil
		}
		// tl1642: an append record is the wall clock every message in its
		// batch was persisted with. Stamp it onto messages that predate
		// per-message CreatedAt (legacy rows carry createdAt=0) so a later
		// full-state rewrite — replace/fold/migration/recovery lanes all
		// re-persist the replayed transcript — cannot launder the times
		// away: replace-event replay collapses per-record times, and an
		// unstamped row then had no time left but the rewrite instant,
		// which every panel then showed as a batch ("2026-11-16 14:44 装
		// 机重启修复" 实测). CreatedAt sits outside transcript identity
		// (messageForSessionIdentity) and every digest/equality funnel, so
		// this changes no digest, no storage equality, no provider bytes.
		if !rec.CreatedAt.IsZero() {
			stampedAt := rec.CreatedAt.UnixMilli()
			for i := range msgs {
				if msgs[i].CreatedAt == 0 {
					msgs[i].CreatedAt = stampedAt
				}
			}
		}
		replay.msgs = append(replay.msgs, msgs...)
		replay.collectionItems = collectionItems
		for range msgs {
			replay.times = append(replay.times, rec.CreatedAt)
		}
		hasher.addAll(msgs)
	case sessionEventTypeHeadSwitch:
		// tl1430: a switch decision carries no transcript messages, so
		// replay keeps the messages accumulated so far untouched - the
		// transcript a reader sees comes from the events BEFORE this
		// record plus whatever is appended after it on the new main
		// line. It also stays transparent to the revision ledger below:
		// head_switch records carry no revision of their own, and the
		// save path's append baseline must not see it as a revision
		// bump (otherwise the next save would fall back to a full
		// replace write).
		if rec.HeadFrom == "" || rec.HeadTo == "" {
			return false, nil
		}
	default:
		return false, fmt.Errorf("decode session event log %s: unsupported event type %q", path, rec.Type)
	}
	return true, nil
}

// replaySessionEventLogTailWithContext extends a previously replayed prefix
// with the records in [from, EOF) of the same log (tl2132 R2). `from` must be
// a record boundary a prior replay recorded as lastGoodEnd; the wire records
// are self-validating across that seam (an append record's MessageIndex must
// equal the prefix message count, a replace resets), so the extension is
// exactly as tamper-evident as the full replay it replaces — no separate
// offset trust is introduced. The base is cloned first: the caller's cached
// entry and every previously returned transcript keep their own arrays.
// Damaged tail bytes (a torn mid-write line) still yield the valid prefix
// with damaged=true — identical semantics to a full replay over the same
// bytes — but the caller must not cache a damaged extension.
func replaySessionEventLogTailWithContext(ctx context.Context, path string, from int64, base sessionEventReplay, limits sessionReplayLimits, hasher *sessionTranscriptHasher) (sessionEventReplay, error) {
	// tl2176 (CodeQL go/path-injection): DotDotCheck-shaped barrier on the
	// log path itself (tl1999 #342 / tl2021 #348-351 / tl2052 #353-354 same
	// recipe) ahead of the os.Open sink below. The tail replay is only ever
	// entered with a log path a prior full replay already resolved
	// (absolute, cleaned upstream); a traversal-shaped path returns the same
	// hard-error shape as any unreadable log, and the prefix-cache caller
	// takes its honest miss into the full replay — behaviorally a no-op on
	// every reachable real input.
	if strings.Contains(path, "..") {
		return sessionEventReplay{}, fmt.Errorf("session event log %s: tail replay refuses a traversal-shaped path", path)
	}
	limits = limitsForSessionLog(path, limits)
	if err := ctx.Err(); err != nil {
		return sessionEventReplay{}, err
	}
	if from <= 0 {
		return sessionEventReplay{}, fmt.Errorf("session event log %s: tail replay needs a positive record boundary", path)
	}
	replay := cloneSessionEventReplay(base)
	f, err := os.Open(path)
	if err != nil {
		return sessionEventReplay{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return sessionEventReplay{}, err
	}
	if info.Size() < from {
		return sessionEventReplay{}, fmt.Errorf("session event log %s: shrank below the cached record boundary", path)
	}
	if info.Size() > limits.maxBytes {
		return sessionEventReplay{}, sessionReplayLimitError(path, "encoded_bytes", info.Size(), limits.maxBytes)
	}
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return sessionEventReplay{}, err
	}
	// Stat and read are not atomic across processes/appends: the reader may
	// see records the stat never did, which is fine — the next load extends
	// past them — and a torn mid-write line lands in the damaged branch the
	// full replay uses for exactly that shape.
	limited := &io.LimitedReader{R: &contextReader{ctx: ctx, reader: f}, N: limits.maxBytes + 1 - from}
	if b := startupReads(ctx); b != nil {
		limited.R = &startupDecoderReader{Reader: limited.R, batch: b, bytes: &b.tail}
	}
	dec := json.NewDecoder(limited)
	for {
		if err := ctx.Err(); err != nil {
			return sessionEventReplay{}, err
		}
		var rec sessionEventWireRecord
		if err := dec.Decode(&rec); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return sessionEventReplay{}, ctxErr
			}
			if limited.N == 0 {
				return sessionEventReplay{}, sessionReplayLimitError(path, "encoded_bytes", limits.maxBytes+1, limits.maxBytes)
			}
			if errors.Is(err, io.EOF) {
				break
			}
			replay.damaged = true
			return replay, nil
		}
		if rec.SchemaVersion != sessionEventSchemaVersion {
			return sessionEventReplay{}, fmt.Errorf("decode session event log %s: unsupported schema version %d", path, rec.SchemaVersion)
		}
		if replay.records >= limits.maxRecords {
			// The full replay owns the trailing-replace salvage; the tail
			// form declines and the caller falls through to it.
			return sessionEventReplay{}, sessionReplayLimitError(path, "event_records", int64(replay.records+1), int64(limits.maxRecords))
		}
		ok, hardErr := applySessionEventWireRecord(ctx, path, rec, &replay, limits, hasher)
		if hardErr != nil {
			return sessionEventReplay{}, hardErr
		}
		if !ok {
			replay.damaged = true
			return replay, nil
		}
		replay.records++
		if rec.Type != sessionEventTypeHeadSwitch {
			replay.lastRevision = rec.Revision
		}
		replay.lastGoodEnd = from + dec.InputOffset()
	}
	replay.size = info.Size()
	return replay, nil
}

// cloneSessionEventReplay copies the replay bookkeeping with fresh msgs/times
// backing arrays. Message payloads stay struct-shared — the codebase norm for
// transcript hand-off (Session.Snapshot shares the same way) — because the
// fold above never mutates an existing message in place beyond the tl1642
// CreatedAt stamp, which runs on freshly decoded rows only.
func cloneSessionEventReplay(base sessionEventReplay) sessionEventReplay {
	out := base
	out.msgs = append([]provider.Message(nil), base.msgs...)
	out.times = append([]time.Time(nil), base.times...)
	return out
}

// readSessionEventLogBytesAt reads len(buf) bytes of the log at offset 0 —
// the tl2132 R2 prefix-cache identity probe. The single tiny bounded read
// lets a cache guard answer "are these still the bytes I saw" without
// re-decoding the log.
func readSessionEventLogBytesAt(logPath string, buf []byte) (int, error) {
	// tl2176 (CodeQL go/path-injection): DotDotCheck-shaped barrier on the
	// log path itself (tl1999 #342 / tl2021 #348-351 same recipe) ahead of
	// the os.Open sink below. Both callers (prefix-cache Put and the head
	// probe) turn a read error into their honest refusal/miss — the full
	// replay owns the salvage semantics — so the guard is behaviorally a
	// no-op on every reachable real input.
	if strings.Contains(logPath, "..") {
		return 0, fmt.Errorf("session event log %s: refuses a traversal-shaped path", logPath)
	}
	f, err := os.Open(logPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	n, err := io.ReadFull(f, buf)
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return n, nil
	}
	return n, err
}

// decodeSessionEventMessages preflights both the top-level message count and
// every nested JSON collection before constructing provider.Message values.
// The token walk is independent of today's provider.Message fields, so future
// slice fields inherit the same aggregate object-graph bound automatically.
func decodeSessionEventMessages(
	ctx context.Context,
	path string,
	raw json.RawMessage,
	existingMessages, existingCollectionItems int,
	limits sessionReplayLimits,
) ([]provider.Message, int, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, existingCollectionItems, nil
	}
	messageCount, collectionItems, err := preflightSessionEventMessages(
		ctx, path, trimmed, existingMessages, existingCollectionItems, limits,
	)
	if err != nil {
		return nil, existingCollectionItems, err
	}
	dec := json.NewDecoder(&contextReader{ctx: ctx, reader: bytes.NewReader(trimmed)})
	tok, err := dec.Token()
	if err != nil {
		return nil, existingCollectionItems, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '[' {
		return nil, existingCollectionItems, fmt.Errorf("messages must be an array")
	}
	msgs := make([]provider.Message, 0, messageCount)
	for dec.More() {
		if err := ctx.Err(); err != nil {
			return nil, existingCollectionItems, err
		}
		var msg provider.Message
		if err := dec.Decode(&msg); err != nil {
			return nil, existingCollectionItems, err
		}
		msgs = append(msgs, msg)
	}
	if _, err := dec.Token(); err != nil {
		return nil, existingCollectionItems, err
	}
	// tl1875 读盘 hydrate 随特性退役（tl1904 方案B彻底删，20261201 用户拍板）。
	return msgs, collectionItems, nil
}

// repairSessionEventLogTail truncates undecodable bytes left by a crash or
// disk-full append so the next append cannot bury them mid-log where replay
// would stop forever. Callers must hold the session file lock. The event
// index's LogSize doubles as a cheap intact check so the common case never
// re-reads the log.
func repairSessionEventLogTail(sessionPath string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	path := store.SessionEventLog(sessionPath)
	if path == "" {
		return nil
	}
	// tl2296 path-injection barrier: guard the exact sink-reaching variable.
	if strings.Contains(path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.IsDir() || info.Size() == 0 {
		return nil
	}
	if idx, err := readSessionEventIndex(sessionPath); err == nil && idx != nil && idx.LogSize == info.Size() {
		return nil
	}
	// Adaptive limits here too. This path runs *before* the loader that already adapts
	// (limitsForSessionLog), so it was the one that refused an oversize log first - the
	// session could not be opened at all, and the repair that rewrites the log to a normal
	// size never got the chance to run. A log just over the default byte budget was
	// therefore permanently unopenable even though the loader had a fix for exactly that
	// (task 104). The record, message and collection caps still apply, and the adaptive
	// allowance keeps its own 1 GiB ceiling, so a damaged log still cannot exhaust memory.
	replay, err := replaySessionEventLogWithLimits(path, limitsForSessionLog(path, defaultSessionReplayLimits), nil)
	if err != nil {
		return err
	}
	if replay.lastGoodEnd >= replay.size {
		return nil
	}
	// Salvage the bytes the truncation below discards. A torn tail is usually
	// one partial record, but replay also stops at a buried undecodable or
	// out-of-order record (e.g. two runtimes interleaving appends on one log) —
	// then everything past it, including intact turns, would be silently and
	// permanently lost (#6607). Preservation is best-effort: it must not block
	// the repair (the log has to become appendable again either way), and its
	// most likely failure — a full disk — is the same condition that tears
	// tails in the first place.
	if preserveErr := preserveDamagedEventLogTail(sessionPath, path, replay.lastGoodEnd, replay.size); preserveErr != nil {
		slog.Warn("session: could not preserve damaged event log tail; truncating anyway",
			"path", path, "from", replay.lastGoodEnd, "size", replay.size, "err", preserveErr)
	}
	if err := os.Truncate(path, replay.lastGoodEnd); err != nil {
		return err
	}
	if replay.lastGoodEnd == 0 {
		return nil
	}
	// The truncation point sits exactly at the end of a JSON value; restore
	// the trailing newline so the file stays line-oriented for external tools.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write([]byte{'\n'}); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// preserveDamagedEventLogTail appends the about-to-be-truncated byte range of
// the event log to the .damaged salvage sidecar, prefixed with a one-line JSON
// header recording when and where the bytes came from. The sidecar is a
// forensic artifact for recovery, never replayed by the loader, and is removed
// with the session's other sidecars on delete.
func preserveDamagedEventLogTail(sessionPath, logPath string, from, to int64) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	if strings.Contains(logPath, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", logPath)
	}
	if to <= from {
		return nil
	}
	src, err := os.Open(logPath)
	if err != nil {
		return err
	}
	defer src.Close()
	if _, err := src.Seek(from, io.SeekStart); err != nil {
		return err
	}
	dst, err := os.OpenFile(store.SessionEventLogDamaged(sessionPath), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	header := fmt.Sprintf("{\"damaged_tail\":true,\"preserved_at\":%q,\"log_offset\":%d,\"bytes\":%d}\n",
		time.Now().UTC().Format(time.RFC3339), from, to-from)
	if _, err := dst.WriteString(header); err != nil {
		dst.Close()
		return err
	}
	if _, err := io.CopyN(dst, src, to-from); err != nil && !errors.Is(err, io.EOF) {
		dst.Close()
		return err
	}
	if _, err := dst.WriteString("\n"); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}

func appendSessionEvent(sessionPath string, rec sessionEventRecord, sync bool) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	path := store.SessionEventLog(sessionPath)
	if path == "" {
		return fmt.Errorf("empty session event log path")
	}
	// tl2296 path-injection barrier: guard the exact sink-reaching variable.
	if strings.Contains(path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	fileutil.Crash("wal-append", path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	rec.SchemaVersion = sessionEventSchemaVersion
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	if rec.WriterID == "" {
		rec.WriterID = SessionWriterID()
	}
	buf, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("encode session event: %w", err)
	}
	buf = append(buf, '\n')
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open session event log: %w", err)
	}
	// The event log carries the complete transcript. Chmod after opening so
	// upgrading a pre-v0.53-boundary 0644 sidecar tightens the existing inode
	// before any unredacted message is appended; OpenFile's perm only applies
	// when the file is newly created.
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("protect session event log: %w", err)
	}
	if _, err := f.Write(buf); err != nil {
		_ = f.Close()
		return fmt.Errorf("append session event: %w", err)
	}
	if sync {
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return err
		}
	}
	return f.Close()
}

func appendSessionReplaceEvent(sessionPath string, msgs []provider.Message, digest [sha256.Size]byte, baseRevision int64, reason string) error {
	// Replace events carry the whole transcript and mark intentional history
	// rewrites; they are rare and fsynced so a power cut cannot lose one.
	return appendSessionEvent(sessionPath, sessionEventRecord{
		Type:          sessionEventTypeReplace,
		Revision:      baseRevision + 1,
		BaseRevision:  baseRevision,
		MessageIndex:  0,
		Messages:      msgs,
		ContentDigest: digestString(digest),
		Reason:        reason,
	}, true)
}

func appendSessionAppendEvent(sessionPath string, messageIndex int, msgs []provider.Message, digest [sha256.Size]byte, baseRevision int64) error {
	if len(msgs) == 0 {
		return nil
	}
	return appendSessionEvent(sessionPath, sessionEventRecord{
		Type:          sessionEventTypeAppend,
		Revision:      baseRevision + 1,
		BaseRevision:  baseRevision,
		MessageIndex:  messageIndex,
		Messages:      msgs,
		ContentDigest: digestString(digest),
	}, true)
}

// AppendSessionHeadSwitchEvent records one version-switch decision on the
// event log of the transcript that BECOMES the main line (sessionPath). The
// record carries no messages and no revision: replay treats it as a marker,
// so prior events on this log and on the transcript that gave up stay
// byte-identical - a switch is a pointer move recorded as appended history,
// never a rewrite (tl1430 semantics: append-only events, projection follows
// the head). Callers invoke it only after the switch itself succeeded, so a
// reader can trust that head_to is the authoritative main line from this
// record on.
func AppendSessionHeadSwitchEvent(sessionPath, fromPath, toPath string) error {
	sessionPath = strings.TrimSpace(sessionPath)
	fromPath = strings.TrimSpace(fromPath)
	toPath = strings.TrimSpace(toPath)
	if sessionPath == "" || fromPath == "" || toPath == "" {
		return fmt.Errorf("head switch event needs the adopted transcript and both sides of the switch")
	}
	// The archive form is a storage shape, not a separate log: appending to a
	// session whose log is still zst-compressed would create a plaintext stub
	// holding only the marker while the transcript stays archived - a split
	// log. Materialize first (tl1172 discipline: the same entry every reader
	// and writer funnels through before touching the plaintext path).
	if _, err := ensureSessionEventLogPlain(sessionPath); err != nil {
		return err
	}
	return appendSessionEvent(sessionPath, sessionEventRecord{
		Type:     sessionEventTypeHeadSwitch,
		HeadFrom: fromPath,
		HeadTo:   toPath,
		Reason:   "version switch",
	}, true)
}

// compactSessionEventLog rewrites the log as a single replace event via an
// atomic tmp+fsync+rename, so readers observe either the old log or the
// compacted one and never a partial state. It also heals a damaged log by
// construction.
func compactSessionEventLog(sessionPath string, msgs []provider.Message, digest [sha256.Size]byte, baseRevision int64, reason string) error {
	path := store.SessionEventLog(sessionPath)
	if path == "" {
		return fmt.Errorf("empty session event log path")
	}
	rec := sessionEventRecord{
		SchemaVersion: sessionEventSchemaVersion,
		Type:          sessionEventTypeReplace,
		Revision:      baseRevision + 1,
		BaseRevision:  baseRevision,
		Messages:      msgs,
		ContentDigest: digestString(digest),
		WriterID:      SessionWriterID(),
		Reason:        reason,
		CreatedAt:     time.Now().UTC(),
	}
	buf, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("encode session event: %w", err)
	}
	buf = append(buf, '\n')
	return fileutil.AtomicWriteFile(path, buf, 0o600)
}

func readSessionEventIndex(sessionPath string) (*sessionEventIndex, error) {
	path := store.SessionEventIndex(sessionPath)
	if path == "" {
		return nil, nil
	}
	b, err := fileencoding.ReadFileUTF8(path)
	if err != nil {
		return nil, err
	}
	var idx sessionEventIndex
	if err := json.Unmarshal(b, &idx); err != nil {
		return nil, err
	}
	if idx.SchemaVersion != sessionEventSchemaVersion {
		return nil, fmt.Errorf("unsupported session event index schema %d", idx.SchemaVersion)
	}
	return &idx, nil
}

// SessionEventIndexSummary is the desktop-facing projection of the event index
// sidecar: the authoritative message count, the ledger-aligned identity, and
// the log size the index was published against. 任务 836: the cold-history
// tail-window first paint uses it to translate the window's relative message
// indexes back into absolute provider-message indexes and to prove — before
// any window read — that the index still describes the log on disk. Reading it
// is one small sidecar decode; message bodies are never touched.
type SessionEventIndexSummary struct {
	MessageCount int
	// Revision/RevisionKnown carry the listing index's revision. The schema-2
	// head index records no revision; callers then bind the identity by
	// ContentDigest alone.
	Revision      int64
	RevisionKnown bool
	DigestHex     string
	LogSize       int64
}

// SessionEventIndexSummaryOf reads the event index sidecar. ok=false means the
// sidecar is missing (legacy sessions have none); an unreadable or
// unsupported sidecar surfaces as an error so callers can keep their
// synchronous path instead of guessing. Both published shapes are accepted:
// the schema-2 head index a schema-2 log writes and the schema-1 listing index —
// whichever the save chain last published at the shared sidecar path.
func SessionEventIndexSummaryOf(sessionPath string) (SessionEventIndexSummary, bool, error) {
	if head, err := ReadSessionHeadIndex(sessionPath); err != nil {
		return SessionEventIndexSummary{}, false, err
	} else if head != nil && head.SchemaVersion == sessionEventLogSchemaVersion {
		return SessionEventIndexSummary{
			MessageCount: head.MessageCount,
			DigestHex:    head.ContentDigest,
			LogSize:      head.LogSize,
		}, true, nil
	}
	idx, err := readSessionEventIndex(sessionPath)
	if err != nil || idx == nil {
		return SessionEventIndexSummary{}, false, err
	}
	return SessionEventIndexSummary{
		MessageCount:  idx.MessageCount,
		Revision:      idx.Revision,
		RevisionKnown: true,
		DigestHex:     idx.ContentDigest,
		LogSize:       idx.LogSize,
	}, true, nil
}

func writeSessionEventIndex(path string, msgs []provider.Message, digest [sha256.Size]byte, revision int64) error {
	return writeSessionEventIndexContext(context.Background(), path, msgs, digest, revision)
}

func writeSessionEventIndexContext(ctx context.Context, path string, msgs []provider.Message, digest [sha256.Size]byte, revision int64) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	indexPath := store.SessionEventIndex(path)
	if indexPath == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	logInfo, err := os.Stat(store.SessionEventLog(path))
	if err != nil {
		if os.IsNotExist(err) {
			// No log means nothing for the index to describe; drop a stale
			// index left by migration or manual sidecar cleanup.
			if err := os.Remove(indexPath); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		return err
	}
	idx := sessionEventIndex{
		SchemaVersion: sessionEventSchemaVersion,
		LogSize:       logInfo.Size(),
		MessageCount:  len(msgs),
		Revision:      revision,
		ContentDigest: digestString(digest),
		WriterID:      SessionWriterID(),
		UpdatedAt:     time.Now().UTC(),
	}
	b, err := marshalJSONIndentContext(ctx, idx)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return atomicWriteFileContext(ctx, indexPath, ".session-event-index.*.tmp", "event-index", b, 0o600, false)
}
