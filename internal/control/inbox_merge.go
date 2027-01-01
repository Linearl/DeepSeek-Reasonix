package control

import (
	"encoding/json"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"reasonix/internal/sessioninbox"
	"reasonix/internal/textutil"
)

// Task 221: drain-time inbox merge. The tri-state lives in config
// (collab_inbox_merge: off | same_sender | all) and is armed once per process
// at host boot; the dispatcher reads it at admission time. "off" is the
// current behaviour to the letter — one item per dispatch, no extra reads.

const (
	// CollabInboxMergeOff keeps the FIFO one-item-per-dispatch behaviour.
	CollabInboxMergeOff = "off"
	// CollabInboxMergeSameSender merges queued items sharing an envelope
	// Source (one collaborating session, or one frontend).
	CollabInboxMergeSameSender = "same_sender"
	// CollabInboxMergeAll merges every queued item in the drain group.
	CollabInboxMergeAll = "all"
)

var collabInboxMergeMode atomic.Value // string

// SetCollabInboxMergeMode arms the drain-time merge for every controller in
// this process. Unknown values read as "off", so a bad config write can never
// arm a mode the dispatcher does not implement.
func SetCollabInboxMergeMode(mode string) {
	collabInboxMergeMode.Store(NormalizeCollabInboxMergeMode(mode))
}

// CollabInboxMergeMode reports the armed merge mode; "off" before anyone arms
// it (the zero value must stay the zero behaviour).
func CollabInboxMergeMode() string {
	if v, ok := collabInboxMergeMode.Load().(string); ok {
		return v
	}
	return CollabInboxMergeOff
}

// NormalizeCollabInboxMergeMode mirrors config.NormalizeCollabInboxMerge for
// the process-level setter (kept local so control does not import config).
func NormalizeCollabInboxMergeMode(mode string) string {
	switch mode {
	case CollabInboxMergeSameSender, CollabInboxMergeAll:
		return mode
	default:
		return CollabInboxMergeOff
	}
}

// mergeSegmentHeader prefixes one merged segment with its provenance so every
// original stays addressable from the merged body (task 221: 原文留痕).
func mergeSegmentHeader(meta sessioninbox.InboxItemMeta) string {
	var b strings.Builder
	b.WriteString(mergedSegmentHeaderPrefix)
	b.WriteString(meta.ID)
	if meta.Source != "" {
		b.WriteString("（来源 ")
		b.WriteString(meta.Source)
		b.WriteString("）")
	}
	b.WriteString(mergedSegmentHeaderSuffix)
	return b.String()
}

// Task 543: the settle-side inverse of the writer above. P15's residue matcher
// compared a manifest row's single body against receipt texts by exact
// equality — but a merged consumption injects one "[合并消息 ×N]" body while
// each member row still holds its own single text, so merged-consumed residue
// could never match and replayed after every restart. Parsing the segment
// headers recovers the authoritative member ids (plus each segment body as a
// text fallback), so the matcher can settle member rows again.

const (
	// mergedSegmentHeaderPrefix/Suffix bracket one mergeSegmentHeader line;
	// writer and reader share these literals so the format cannot drift.
	mergedSegmentHeaderPrefix = "── 合并自 inbox 条目 "
	mergedSegmentHeaderSuffix = " ──"
	// mergedSegmentSourceSep introduces the optional provenance part the
	// writer adds only when the member row had a Source.
	mergedSegmentSourceSep = "（来源 "
)

// parseMergedSegmentHeader decodes one mergeSegmentHeader line into the member
// item id: "── 合并自 inbox 条目 <id>（来源 <src>） ──" or, when the member had
// no source, "── 合并自 inbox 条目 <id> ──".
func parseMergedSegmentHeader(line string) (id string, ok bool) {
	id, _, ok = parseMergedSegmentHeaderFull(line)
	return id, ok
}

// parseMergedSegmentHeaderFull (tl2151) additionally returns the member's
// provenance source so a flattened leaf segment (task 1106) — whose original
// InboxItemMeta is long gone from the queue — still carries its source into
// the structured segments stamp. The parse logic is byte-identical to
// parseMergedSegmentHeader's (they share this one implementation; the id-only
// variant stays for its existing callers).
func parseMergedSegmentHeaderFull(line string) (id, source string, ok bool) {
	rest, found := strings.CutPrefix(line, mergedSegmentHeaderPrefix)
	if !found {
		return "", "", false
	}
	rest, found = strings.CutSuffix(rest, mergedSegmentHeaderSuffix)
	if !found {
		return "", "", false
	}
	if before, after, hasSource := strings.Cut(rest, mergedSegmentSourceSep); hasSource {
		rest = before
		source = strings.TrimSuffix(strings.TrimSpace(after), "）")
	}
	id = strings.TrimSpace(rest)
	return id, source, id != ""
}

// parseMergedSteerSegments splits a merged steer body (task 221 format, see
// mergeInboxEnvelope) back into its member segments. ids lists every member
// item id found in a segment header; bodies lists each segment's trimmed body
// text (everything between one header and the next — the "[合并消息 ×N]" title
// line belongs to no segment). ok reports whether at least one segment header
// was recognised — a plain, never-merged steer body yields nil, nil, false.
// The title line is not required: the segment header literal is distinctive
// enough on its own and being lenient keeps older or hand-reassembled
// receipts settleable.
func parseMergedSteerSegments(text string) (ids []string, bodies []string, ok bool) {
	var body strings.Builder
	flush := func() {
		if trimmed := strings.TrimSpace(body.String()); trimmed != "" {
			bodies = append(bodies, trimmed)
		}
		body.Reset()
	}
	for _, line := range strings.Split(text, "\n") {
		if id, isHeader := parseMergedSegmentHeader(strings.TrimSpace(line)); isHeader {
			flush()
			ids = append(ids, id)
			ok = true
			continue
		}
		if ok { // lines before the first header belong to no segment
			body.WriteString(line)
			body.WriteByte('\n')
		}
	}
	flush()
	if !ok {
		return nil, nil, false
	}
	return ids, bodies, ok
}

// Task 1106: a merge carrier can re-enter a merge group. When a merged
// dispatch fails to admit (busy turn, unpublished runtime, crash recovery) the
// carrier STAYS queued holding the full merged body; the next dispatch that
// picks it up with more company merged it again verbatim — title and segment
// headers ended up duplicated inside the message body while the data itself
// was never lost. flattenMergedBody unpacks such a member back into its leaf
// segments so a merged body is always ONE title plus exactly one header per
// original inbox item, no matter how many times a carrier re-enters a group.

// mergedTitleLineRe matches the "[合并消息 ×N]" title line mergeInboxEnvelope
// writes; writer and reader share the literal shape so the format cannot drift.
var mergedTitleLineRe = regexp.MustCompile(`^\[合并消息 ×\d+\]$`)

// mergedLeafSegment is one flattened segment: a single original inbox item's
// header line and body, ready to be written into a merged envelope.
type mergedLeafSegment struct {
	header string // full "── 合并自 inbox 条目 <id>… ──" line
	id     string // item id parsed from the header ("" when unparsable)
	body   string
	// tl2151 structured-stamp fields. Top-level members carry them from their
	// InboxItemMeta; flattened leaves only recover source from the header —
	// intent/createdAt died with the original queue row, so they stay zero and
	// are omitted from the JSON (只加不改: consumers degrade per field).
	source      string
	intent      string
	createdAtMs int64
}

// flattenMergedSegments splits one already-merged body into leaf segments,
// recursing through nested merged bodies (a carrier merged into a carrier).
// Plain text yields ok=false so the caller treats it as one ordinary segment.
func flattenMergedSegments(text string) ([]mergedLeafSegment, bool) {
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || !mergedTitleLineRe.MatchString(strings.TrimSpace(lines[0])) {
		return nil, false
	}
	var segs []mergedLeafSegment
	var current *mergedLeafSegment
	var body strings.Builder
	flush := func() {
		if current != nil {
			current.body = strings.TrimSpace(body.String())
			segs = append(segs, *current)
			current = nil
		}
		body.Reset()
	}
	for _, line := range lines[1:] {
		if id, source, isHeader := parseMergedSegmentHeaderFull(strings.TrimSpace(line)); isHeader {
			flush()
			current = &mergedLeafSegment{header: strings.TrimSpace(line), id: id, source: source}
			continue
		}
		if current != nil {
			body.WriteString(line)
			body.WriteByte('\n')
		}
	}
	flush()
	// A nested merged body replaces its carrier shell: the shell's own header
	// names no original item, its members do. Recursion depth is bounded by
	// how often carriers stacked up before this fix (each layer was one failed
	// admission), so it always terminates on real data.
	flat := make([]mergedLeafSegment, 0, len(segs))
	for _, seg := range segs {
		if inner, ok := flattenMergedSegments(seg.body); ok {
			flat = append(flat, inner...)
			continue
		}
		flat = append(flat, seg)
	}
	return flat, true
}

// mergeInboxEnvelope concatenates the members' bodies in dispatch order —
// flattening any member that already carries a merged body (task 1106) — with
// one header per original inbox item and no duplicated item id. The merged
// body is mechanical — no summarisation, no rephrasing — so nothing is lost
// and the model reads every original verbatim under its own header.
func mergeInboxEnvelope(metas []sessioninbox.InboxItemMeta, envelopes []sessioninbox.PromptEnvelope, mode string) sessioninbox.PromptEnvelope {
	var segments []mergedLeafSegment
	seen := make(map[string]struct{}, len(envelopes))
	appendSegment := func(seg mergedLeafSegment) {
		if seg.id != "" {
			if _, dup := seen[seg.id]; dup {
				return // one original item, one header — never twice (tl 1106)
			}
			seen[seg.id] = struct{}{}
		}
		segments = append(segments, seg)
	}
	for i, env := range envelopes {
		text := strings.TrimSpace(textutil.FirstTrimmed(env.SubmitText, env.RawText, env.DisplayText))
		if leaves, ok := flattenMergedSegments(text); ok {
			for _, leaf := range leaves {
				appendSegment(leaf)
			}
			continue
		}
		appendSegment(mergedLeafSegment{
			header:      mergeSegmentHeader(metas[i]),
			id:          metas[i].ID,
			body:        text,
			source:      metas[i].Source,
			intent:      string(metas[i].Intent),
			createdAtMs: createdAtMillis(metas[i].CreatedAt),
		})
	}
	var b strings.Builder
	b.WriteString("[合并消息 ×")
	b.WriteString(strconv.Itoa(len(segments)))
	b.WriteString("]\n")
	for _, seg := range segments {
		b.WriteString("\n")
		b.WriteString(seg.header)
		b.WriteString("\n")
		b.WriteString(seg.body)
		b.WriteString("\n")
	}
	merged := strings.TrimSpace(b.String())
	first := envelopes[0]
	// A carrier keeps its first sender for display, but only an unambiguous
	// batch can pass the original delivery identity to approval routing.
	for _, env := range envelopes[1:] {
		if env.Source != first.Source || env.CollabMailTo != first.CollabMailTo || strings.TrimSpace(env.CollabMsgID) == "" {
			first.CollabMsgID, first.CollabMailTo = "", ""
			break
		}
	}
	extra := mergeExtra(leafIDs(segments), mode)
	mergeSkillLoads(extra, envelopes)
	// tl2151: structured segments stamp — 只加不改. The legacy three keys
	// (mergedFrom/mergeMode/mergeSource) stay byte-identical (task 543 settle
	// face reads them); the merged body TEXT is unchanged too (the tl2108
	// golden contract pins it). The JSON rides Extra into the carrier blob and
	// then the delivery chain (emitInboxUserInput → user_input wire event), so
	// the merged card can render per-segment inherited faces (per-segment
	// time/copy/fold) without re-deriving everything from the text.
	if v1 := mergedSegmentsV1JSON(segments); v1 != "" {
		extra[mergedSegmentsExtraKey] = v1
	}
	return sessioninbox.PromptEnvelope{
		DisplayText:    merged,
		RawText:        merged,
		SubmitText:     merged,
		Format:         first.Format,
		Source:         first.Source,
		CollabMsgID:    first.CollabMsgID,
		CollabMailTo:   first.CollabMailTo,
		Invocations:    first.Invocations,
		Refs:           first.Refs,
		FrozenRefBlock: first.FrozenRefBlock,
		FrozenImages:   first.FrozenImages,
		ExplicitRefs:   first.ExplicitRefs,
		Extra:          extra,
	}
}

// mergedSegmentsExtraKey (tl2151) names the structured segments stamp in the
// envelope Extra map. Versioned key: a future shape change adds a new key and
// never mutates this one (只加不改).
const mergedSegmentsExtraKey = "mergedSegmentsV1"

// createdAtMillis guards the stamp against zero-time meta (a hand-migrated
// or legacy row without createdAt): UnixMilli on the zero time yields a large
// negative number that omitempty would still serialize — a bogus 1970 face.
// Zero stays zero, which both the JSON encoder omits and the consumer's
// CardTime renders as no time (逐字段降级).
func createdAtMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// mergedSegmentMetaV1 is one structured segment's stamp metadata. Fields are
// omitempty everywhere so a flattened leaf whose original queue row is gone
// (task 1106 re-merge) degrades to id+source only. Deliberately absent in v1:
// turn/checkpoint (queued members have no turn yet — the carrier's own turn
// is the single rewind target once admitted) and imSource (the member body
// text is verbatim and the display-side parser collabAsImSource already
// derives sender/chat from it — stamping a Go-side copy would create a second
// truth for the same semantic).
type mergedSegmentMetaV1 struct {
	ID          string `json:"id,omitempty"`
	Source      string `json:"source,omitempty"`
	Intent      string `json:"intent,omitempty"` // followup | steer (sessioninbox.InboxIntent)
	CreatedAtMs int64  `json:"createdAtMs,omitempty"`
}

// mergedSegmentsV1JSON serializes the segments' structured metadata in
// dispatch order; "" when no segment carries an id (nothing worth stamping).
func mergedSegmentsV1JSON(segments []mergedLeafSegment) string {
	metas := make([]mergedSegmentMetaV1, 0, len(segments))
	for _, seg := range segments {
		if seg.id == "" {
			continue
		}
		metas = append(metas, mergedSegmentMetaV1{ID: seg.id, Source: seg.source, Intent: seg.intent, CreatedAtMs: seg.createdAtMs})
	}
	if len(metas) == 0 {
		return ""
	}
	b, err := json.Marshal(metas)
	if err != nil {
		return ""
	}
	return string(b)
}

// leafIDs lists the deduplicated item ids of the flattened segments in order;
// mergeExtra's mergedFrom stays the authoritative member list for residue
// settling (task 543), which reads these very ids out of the segment headers.
func leafIDs(segments []mergedLeafSegment) []sessioninbox.InboxItemMeta {
	metas := make([]sessioninbox.InboxItemMeta, 0, len(segments))
	for _, seg := range segments {
		metas = append(metas, sessioninbox.InboxItemMeta{ID: seg.id})
	}
	return metas
}

// envelopeBodiesAllEmpty reports that every member renders to nothing but the
// merge scaffolding — all three text slots empty on every envelope (invocation
// metadata does not count as content for the merged body).
func envelopeBodiesAllEmpty(envelopes []sessioninbox.PromptEnvelope) bool {
	for _, env := range envelopes {
		if strings.TrimSpace(textutil.FirstTrimmed(env.SubmitText, env.RawText, env.DisplayText)) != "" {
			return false
		}
	}
	return true
}

// mergedFromExtraKey names the folded-member stamp mergeExtra writes into the
// carrier's envelope Extra (task 221): comma-joined original item ids in
// dispatch order. The tl2260 consume boundary parses it to retire every
// member by id — the single definition point keeps writer and readers on one
// literal (anti-dual-source).
const mergedFromExtraKey = "mergedFrom"

// mergedMemberIDsFromExtra extracts the folded member ids from a carrier
// envelope's Extra map. Empty for a never-merged envelope.
func mergedMemberIDsFromExtra(extra map[string]string) []string {
	raw := extra[mergedFromExtraKey]
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, id := range parts {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeExtra(metas []sessioninbox.InboxItemMeta, mode string) map[string]string {
	ids := make([]string, 0, len(metas))
	for _, m := range metas {
		ids = append(ids, m.ID)
	}
	return map[string]string{
		mergedFromExtraKey: strings.Join(ids, ","),
		"mergeMode":        mode,
		"mergeSource":      "task221",
	}
}

// maybeMergeInboxDispatchGroup applies the armed merge mode to the item the
// dispatcher just picked. It returns the id to admit — usually first itself,
// the carrier of the merged body when a merge happened. Merging never waits
// for more messages: whatever is already queued at dispatch time is the whole
// group, so a single arriving message is injected immediately either way.
func (c *Controller) maybeMergeInboxDispatchGroup(first sessioninbox.InboxItemMeta) sessioninbox.InboxItemMeta {
	mode := CollabInboxMergeMode()
	if mode == CollabInboxMergeOff {
		return first
	}
	st, err := c.ensureInbox()
	if err != nil {
		slog.Warn("inbox merge: open store", "err", err)
		return first
	}
	queued := st.QueuedDispatchItems()
	group := mergeGroupFor(mode, first, queued)
	if len(group) < 2 {
		return first
	}
	metas := make([]sessioninbox.InboxItemMeta, 0, len(group))
	envelopes := make([]sessioninbox.PromptEnvelope, 0, len(group))
	for _, meta := range group {
		_, env, err := st.ReadItem(meta.ID)
		if err != nil {
			slog.Warn("inbox merge: read member", "id", meta.ID, "err", err)
			return first // a half-readable group degrades to no merge, never to a lossy one
		}
		// A chip belongs to one task and one durable invocation ID. Text
		// concatenation would either discard it or apply it to other tasks.
		if hasInboxInvocations(env) {
			return first
		}
		metas = append(metas, meta)
		envelopes = append(envelopes, env)
	}
	// Task 243 A5 (sub-report 01-④5): "宁可留队列不写空消息". A group whose
	// bodies are all empty would merge into a header-only shell and consume
	// the queue doing it. Leave everything queued for a human to fill in —
	// the single-item twin of this defence is Enqueue's ErrEmpty rejection
	// (sessioninbox store.go), so both drain paths refuse empty renders.
	if envelopeBodiesAllEmpty(envelopes) {
		slog.Warn("inbox merge: group bodies all empty, leaving queue untouched",
			"carrier", first.ID, "members", len(metas), "mode", mode)
		return first
	}
	merged := mergeInboxEnvelope(metas, envelopes, mode)
	if _, err := st.UpdateItem(first.ID, merged); err != nil {
		slog.Warn("inbox merge: write carrier", "id", first.ID, "err", err)
		return first
	}
	// The members' bodies are now verbatim inside the carrier blob. Remove them
	// from the queue so the merged turn is the only thing admitted; if a removal
	// fails, park the member as blocked with the carrier id so it can never be
	// dispatched twice — a human can still read or restore it.
	for _, meta := range metas[1:] {
		if err := st.DeleteItem(meta.ID); err != nil {
			slog.Warn("inbox merge: retire member", "id", meta.ID, "err", err)
			if stateErr := st.SetState(meta.ID, sessioninbox.StateBlocked, "merged into "+first.ID); stateErr != nil {
				slog.Error("inbox merge: park member after failed delete", "id", meta.ID, "err", stateErr)
			}
		}
	}
	slog.Info("inbox merge: drained group as one item", "carrier", first.ID, "members", len(metas), "mode", mode)
	return first
}

// mergeGroupFor picks the members that merge into first (which is always
// members[0]): same Source for same_sender, everything queued for all.
func mergeGroupFor(mode string, first sessioninbox.InboxItemMeta, queued []sessioninbox.InboxItemMeta) []sessioninbox.InboxItemMeta {
	group := []sessioninbox.InboxItemMeta{first}
	for _, meta := range queued {
		if meta.ID == first.ID {
			continue
		}
		if mode == CollabInboxMergeAll || meta.Source == first.Source {
			group = append(group, meta)
		}
	}
	return group
}
