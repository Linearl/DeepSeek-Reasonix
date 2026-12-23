// tl2366 前插覆盖重锚：graft/promote 前插族写口的摘要覆盖映射落盘与恢复侧解析。
//
// 故障（诊断 20261219 §4.5）：GraftSessionExternalPrefix 在 system 后插入 K 条
// 原文后，主记录摘要 wrapper 的 covered 声明仍指旧坐标——侧车缺失/换模型时
// canonical 恢复吞前插块（两条都缺）+重放旧段+对新原文算校验值，假绿。
// 修法：graft 写口同一原子事务里平移 covered 声明 N→N+K 并累计写前插声明行
// compaction-summary-prepended: K（tl2128/tl2152 同款自描述行，三面向后兼容）；
// 恢复侧读声明行放回前插原文。
package agent

import (
	"encoding/json"
	"log/slog"
	"os"
	"strconv"
	"strings"

	fileencoding "reasonix/internal/fileutil/encoding"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// canonicalFullAnchorCoverage returns the coverage declaration of the NEWEST
// full-kind canonical summary (the same anchor the tl2152 canonical recovery
// reads). ok=false when the transcript carries no usable full anchor with
// coverage metadata — 存量会话形态，调用方保留各自的既有语义。
func canonicalFullAnchorCoverage(canonical []provider.Message) (covered, idx int, ok bool) {
	for i := len(canonical) - 1; i >= 0; i-- {
		m := canonical[i]
		if !canonicalSummaryIdentity(m) {
			continue
		}
		if explicitSummaryKind(m) != SummaryKindFull {
			continue
		}
		c := summaryCoveredOf(m)
		if c > 0 && c <= i {
			return c, i, true
		}
	}
	return 0, -1, false
}

// prependGraftEventReasons names the replace-record reasons of every prepend
// family write mouth (graft/promote 前插族) — the durable trace that a
// transcript was once prepended onto.
var prependGraftEventReasons = map[string]bool{
	"external-prefix-graft": true,
	"promote-prefix-graft":  true,
}

// sessionHasPrependGraftTrace scans the session event log for a prepend-family
// replace record. 本修复（tl2366）之前发生的 graft 不写前插声明行 — 这类历史
// 样本的 covered 声明仍指旧坐标，canonical 恢复按它拼装会吞前插块+重放旧段
// 且校验假绿。事件痕迹 = 区分"从未前插（声明缺失自洽）"与"修复前前插（声明
// 缺失可疑）"的既有持久事实（graft 本就折叠为一条 replace 记录，reason 保留
// 于折叠链）。日志缺失/损坏读不到痕迹 → 按无痕迹走现状路径（不因日志损坏
// 放大拒绝面；历史样本的假绿恢复与现状同级）。
func sessionHasPrependGraftTrace(sessionPath string) bool {
	path := store.SessionEventLog(sessionPath)
	if path == "" {
		return false
	}
	raw, err := fileencoding.ReadFileUTF8(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var rec sessionEventRecord
		if json.Unmarshal([]byte(trimmed), &rec) != nil {
			continue
		}
		if rec.Type == sessionEventTypeReplace && prependGraftEventReasons[rec.Reason] {
			return true
		}
	}
	return false
}

// reanchorSummaryCoverageLines rewrites every wrapped summary's coverage
// metadata across the merged transcript lines for a prepend of prepended
// conversation messages. 行层操作：只有摘要 wrapper 的 JSON 行被重编码，其余
// 行逐字节保留（graft 只增不改契约的破坏面收窄到摘要元数据本身）。返回新行
// 集与重锚的 wrapper 数。
func reanchorSummaryCoverageLines(lines []string, prepended int) ([]string, int) {
	if prepended <= 0 {
		return lines, 0
	}
	reanchored := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var m provider.Message
		if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
			continue // 不可解码行不动：graft 不修内容，只重锚自描述元数据
		}
		re, ok := reanchorSummaryWrapperContent(m, prepended)
		if !ok {
			continue
		}
		b, err := json.Marshal(re)
		if err != nil {
			continue // marshal 失败保留原行：声明保持旧值，读侧痕迹门兜底
		}
		lines[i] = string(b)
		reanchored++
	}
	return lines, reanchored
}

// auditGraftSummaryReanchor (tl2257 写后核对同族，tl2366) re-reads the merged
// transcript after the atomic write and verifies every wrapped summary's
// coverage declaration actually shifted by prepended. 只观测：核对失败降级为
// 历史样本形态（无声明行），读侧的事件痕迹门会拒绝假绿恢复——绝不静默。
func auditGraftSummaryReanchor(sessionPath string, prepended int) {
	if prepended <= 0 {
		return
	}
	raw, err := os.ReadFile(sessionPath)
	if err != nil {
		slog.Warn("agent: graft summary re-anchor audit could not re-read the transcript",
			"writer", SessionWriterID(), "path", sessionPath, "err", err)
		return
	}
	checked := 0
	for _, line := range splitTranscriptLines(raw) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var m provider.Message
		if json.Unmarshal([]byte(trimmed), &m) != nil || !isCompactionSummary(m) {
			continue
		}
		covered := summaryCoveredOf(m)
		if covered <= 0 {
			continue
		}
		checked++
		if got := summaryPrependedOf(m); got < prepended {
			slog.Warn("agent: graft summary re-anchor audit found a stale prepend declaration",
				"writer", SessionWriterID(),
				"path", sessionPath,
				"covered", covered,
				"prepended_declared", got,
				"prepended_expected_min", prepended)
		}
	}
	slog.Info("agent: graft summary re-anchor audit",
		"writer", SessionWriterID(),
		"path", sessionPath,
		"prepended", prepended,
		"covered_wrappers_checked", checked)
}

// migrateSidecarForGraft (tl2366) re-anchors the on-disk sidecar INSIDE the
// graft transaction when its body can prove the prepend shape — the tl2106
// corpus lane run at write time instead of the next open（任务书边界①：前插
// 当场处理可证明的映射，不能只在下次打开时修缓存）。失败不回滚 graft：侧车
// 保持旧值，读路径迁移道与主记录声明行兜底。
func migrateSidecarForGraft(mainPath string, mergedMsgs []provider.Message, prepended int) {
	if prepended <= 0 {
		return
	}
	st, ok, err := LoadCompactionState(mainPath)
	if err != nil {
		slog.Warn("agent: graft sidecar re-anchor could not load the sidecar",
			"writer", SessionWriterID(), "path", mainPath, "err", err)
		return
	}
	if !ok {
		return // 侧车缺失：主记录声明行独力承担恢复（canonical lane）
	}
	// tl2366: 侧车投影体里的摘要 wrapper 与主记录同步重锚——声明行平移改变
	// wrapper 内容（key 漂移），侧车体保持旧字节会让出站视图携带两份摘要。
	// SummaryHash 不受影响：它取 unwrapSummaryText（元数据行不算原文）。
	for i := range st.Projection.Messages {
		if re, reanchored := reanchorSummaryWrapperContent(st.Projection.Messages[i], prepended); reanchored {
			st.Projection.Messages[i] = re
		}
	}
	if !migrateGraftedPrependedPrefixHash(&st, mergedMsgs) {
		// 证明不了前插形状（无语料/无投影体）— 保留旧侧车不动，fail-closed。
		return
	}
	if err := SaveCompactionState(mainPath, st); err != nil {
		slog.Warn("agent: graft sidecar re-anchor persist failed",
			"writer", SessionWriterID(), "path", mainPath, "err", err)
	}
}

// summaryPrependedMarkerPrefix (tl2366) names the prepend declaration line of
// a canonical-authority summary: how many conversation messages a graft/promote
// prepend inserted after the system preamble while this wrapper's coverage was
// live, cumulative across repeated prepends. It sits inside the wrapper's
// metadata block (same family as the kind line and the coverage line), so the
// digest text quoting the marker can never be read as a declaration.
const summaryPrependedMarkerPrefix = "compaction-summary-prepended:"

func summaryPrependedLine(k int) string {
	return summaryPrependedMarkerPrefix + " " + strconv.Itoa(k)
}

// summaryPrependedOf parses the prepend declaration line of a wrapped summary
// message. 0 = absent or invalid (从未前插的会话、legacy wrapper) — the caller
// keeps the established splice. Parsing shares summaryCoveredOf's discipline:
// metadata block only, first non-metadata line ends the scan, so digest text
// quoting the marker can never be read as a declaration.
func summaryPrependedOf(m provider.Message) int {
	if !isCompactionSummary(m) {
		return 0
	}
	for _, line := range strings.Split(m.Content, "\n") {
		line = strings.TrimSpace(line)
		if line == summaryTagOpen {
			continue
		}
		if raw, ok := strings.CutPrefix(line, summaryPrependedMarkerPrefix); ok {
			n, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil || n < 0 {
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

// summaryReanchorMaxLines caps the re-anchor output allocation (tl2427,
// CodeQL go/allocation-size-overflow): len(lines)+1 is an unbounded int
// expression feeding make, so the capacity hint is explicitly clamped to this
// named constant. The clamp is behaviorally inert — it only caps the hint and
// append grows as needed — and a real wrapper is a few dozen lines (one line
// per metadata field plus the digest body), far below the cap.
const summaryReanchorMaxLines = 1_000_000

// reanchorSummaryWrapperContent rewrites a summary wrapper's coverage metadata
// in place for a prepend of k conversation messages: the covered declaration
// shifts N → N+K (the represented region moves with the grafted block) and
// full-kind wrappers carry the cumulative prepend declaration P → P+K.
// ok=false leaves the message untouched — the graft then proceeds without a
// re-anchored declaration (写后核对会给出读数), never with a half-written one.
func reanchorSummaryWrapperContent(m provider.Message, k int) (provider.Message, bool) {
	if k <= 0 || !isCompactionSummary(m) {
		return m, false
	}
	lines := strings.Split(m.Content, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != summaryTagOpen {
		return m, false
	}
	// 元数据区 = open 行之后、第一条非族内行之前的全部行（kind/covered/
	// prepended 所在；与 summaryCoveredOf 的扫描纪律一致）。
	metaEnd := 1
	coveredVal, coveredSeen := 0, false
	prependedVal, prependedSeen := 0, false
	for metaEnd < len(lines) {
		line := strings.TrimSpace(lines[metaEnd])
		if !strings.HasPrefix(line, summaryMetadataLinePrefix) {
			break
		}
		if raw, ok := strings.CutPrefix(line, summaryCoveredMarkerPrefix); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n > 0 {
				coveredVal, coveredSeen = n, true
			}
		}
		if raw, ok := strings.CutPrefix(line, summaryPrependedMarkerPrefix); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n >= 0 {
				prependedVal, prependedSeen = n, true
			}
		}
		metaEnd++
	}
	if !coveredSeen {
		// 无 covered 声明的 wrapper（legacy 形态 / kind-less）没有可平移的
		// 覆盖映射 — 不动它（恢复侧本就不用它做锚）。
		return m, false
	}
	fullKind := explicitSummaryKind(m) == SummaryKindFull
	hint := len(lines) + 1
	if hint > summaryReanchorMaxLines {
		hint = summaryReanchorMaxLines
	}
	out := make([]string, 0, hint)
	out = append(out, lines[:1]...) // open 行
	inserted := false
	for _, line := range lines[1:metaEnd] {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, summaryCoveredMarkerPrefix):
			out = append(out, summaryCoveredLine(coveredVal+k))
		case strings.HasPrefix(trimmed, summaryPrependedMarkerPrefix):
			if fullKind {
				out = append(out, summaryPrependedLine(prependedVal+k))
			}
			// 非 full wrapper 丢弃旧声明行（声明只属于 full anchor）。
		default:
			out = append(out, line)
		}
	}
	if fullKind && !inserted && !prependedSeen {
		// 新声明插在 covered 行之后；covered 行是必有的（coveredSeen）。
		out = append(out, summaryPrependedLine(k))
	}
	out = append(out, lines[metaEnd:]...)
	m.Content = strings.Join(out, "\n")
	return m, true
}
