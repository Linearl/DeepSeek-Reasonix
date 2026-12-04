package agent

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"reasonix/internal/provider"
)

// tl1993: ranges 折叠段纳入召回检索——消费侧兼容（零 sidecar 新字段）。
//
// 机制背景（复现实证，见交付报告 §0）：ranges 折叠经 commitSummaryProjection
// 把折叠段完整纳入 CoveredCount，折叠段本就在 recall 的 canonical[:covered]
// 搜索域内；真正错位的是 tl1992 E7 笔记的 #n 源引用——它们按折叠当时的
// 可见视图编号（rangesNoteInstruction 的 segStart/segEnd 是可见视图下标），
// 而 recall 的 positions 语义是 canonical 坐标。本文件提供两层消费侧修正：
//
//  1. folded/visible 分解：指纹多集差分（tl1651 管线复用）把 canonical[:covered]
//     分成「真折叠」与「kept 可见」两个位置集，搜索排除可见段（搜它无意义
//     且白烧预算）；
//  2. 笔记 ref 诚实寻址：pos ≥ covered 且落在笔记 ref 区间 → 不再误报
//     「仍在上下文」（假命题——ref 语义指向的内容已折叠），改报诚实引导。
//
// 已知边界（登记不修）：笔记 ref < covered 的静默读错文无锚不可检测，
// 精确翻译需 sidecar 每折登记字段，属候拍板降级方案（交付报告 候拍板1）。

// pointerIndexMarker 是 tl1691 零摘要指针文档的标记：指针里的 #n 是
// canonical 坐标（recall 直接可读），不得按笔记视图坐标处理。
const pointerIndexMarker = "Folded work index"

// refInterval 是一个闭区间 [lo, hi] 的 canonical/视图位置段。
type refInterval struct {
	lo, hi int
}

// noteRefPattern 匹配笔记 bullet 行里的 #n 与 #n-m（#3-#7 或 #3-7）源引用。
var noteRefPattern = regexp.MustCompile(`#(\d+)(?:\s*-\s*#?(\d+))?`)

// parseRecallNoteRefs 扫投影体，收集 ranges 笔记（摘要包装、非指针文档）
// bullet 行里的源引用区间。规则：
//   - 只认 isCompactionSummary 的消息（ranges 笔记经 formatSummaryMessage 装入）；
//   - 指针文档（含 pointerIndexMarker）跳过——其 #n 是 canonical 坐标；
//   - 只认 "-" / "*" 开头的 bullet 行——笔记指令要求 bullet + 行尾 #n，
//     指针索引行以 "#n " 开头天然不匹配，正文散文里的散落 #n 不误收。
//
// 返回合并后的有序区间；无笔记或无引用返回 nil（零行为变化）。
func parseRecallNoteRefs(body []provider.Message) []refInterval {
	var flat []refInterval
	for _, m := range body {
		if !isCompactionSummary(m) || strings.Contains(m.Content, pointerIndexMarker) {
			continue
		}
		for _, line := range strings.Split(m.Content, "\n") {
			trimmed := strings.TrimLeft(line, " \t")
			if !strings.HasPrefix(trimmed, "-") && !strings.HasPrefix(trimmed, "*") {
				continue
			}
			for _, loc := range noteRefPattern.FindAllStringSubmatch(trimmed, -1) {
				lo, err := strconv.Atoi(loc[1])
				if err != nil {
					continue
				}
				hi := lo
				if loc[2] != "" {
					if v, err := strconv.Atoi(loc[2]); err == nil {
						hi = v
					}
				}
				if hi < lo {
					lo, hi = hi, lo
				}
				flat = append(flat, refInterval{lo: lo, hi: hi})
			}
		}
	}
	if len(flat) == 0 {
		return nil
	}
	sort.Slice(flat, func(i, j int) bool {
		if flat[i].lo != flat[j].lo {
			return flat[i].lo < flat[j].lo
		}
		return flat[i].hi < flat[j].hi
	})
	merged := flat[:1]
	for _, iv := range flat[1:] {
		last := &merged[len(merged)-1]
		// 相接（hi+1 >= lo）也合并：连续编号段语义上是一段。
		if iv.lo <= last.hi+1 {
			if iv.hi > last.hi {
				last.hi = iv.hi
			}
			continue
		}
		merged = append(merged, iv)
	}
	return merged
}

// refIntervalsContain 报告 p 是否落在任一区间内。
func refIntervalsContain(ivs []refInterval, p int) bool {
	for _, iv := range ivs {
		if p >= iv.lo && p <= iv.hi {
			return true
		}
	}
	return false
}

// recallVisibleBelowCovered 用指纹多集差分找出 canonical[:covered] 中内容
// 仍然逐字可见于投影体（kept 保留消息等）的位置集。指纹走 tl1651 管线
// （sanitizedPipeline：modelInputMessages 剥 Origin + SanitizeToolPairing），
// 内容确定——kept 逐字副本指纹必然重合；摘要/笔记是新内容，不与 canonical
// 槽位重合，天然不误标。多集语义：同文多条各配各的，超出投影体出现次数的
// canonical 副本仍算折叠。
//
// 返回 nil = 退化为旧语义（[:covered) 全按折叠处理）：投影体为空、无覆盖、
// 或管线无输出（含 legacy 形态）时自然发生，零行为变化。
func recallVisibleBelowCovered(canonical []provider.Message, covered int, body []provider.Message) map[int]bool {
	if covered <= 0 || covered > len(canonical) || len(body) == 0 {
		return nil
	}
	canonicalFPs := coveredMessageFingerprints(canonical, covered)
	bodyFPs := perMessageFingerprints(sanitizedPipeline(body, len(body)))
	if len(canonicalFPs) == 0 || len(bodyFPs) == 0 {
		return nil
	}
	pool := make(map[string]int, len(bodyFPs))
	for _, fp := range bodyFPs {
		pool[fp]++
	}
	visible := make(map[int]bool)
	for i, fp := range canonicalFPs {
		if pool[fp] > 0 {
			pool[fp]--
			visible[i] = true
		}
	}
	if len(visible) == 0 {
		return nil
	}
	return visible
}

// recallNoteRefRefusal 是笔记 ref ≥ covered 时的诚实拒因：不假称「仍在
// 上下文」（ref 语义指向的内容已折叠，去那里读不可能），并给出已存在的
// 下一步（query 搜索——其命中自带 canonical 地址）。
func recallNoteRefRefusal(pos int) error {
	return fmt.Errorf("recall: #%d is a source reference from a folded-work note, which numbers messages as they were laid out when the note was written, not transcript positions — there is no transcript message #%d to read. Search the folded region with a query instead; its hits carry real transcript addresses", pos, pos)
}
