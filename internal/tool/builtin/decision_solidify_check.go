package builtin

import (
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strings"
)

// 决策模式的「定期淘汰检查」（2026-12-08 落地）：文档只增不减会堆积同题条目，
// 合并只能治已存在的重复，防不住下一轮再堆积。check 动作扫出疑似同题的条目对，
// 给出合并建议——**只提示、不自动改文档**：判据保守，误合并比漏合并代价高
// （误合并会把两条不同纪律揉成一条，注入时模型拿到的是稀释过的规则）。
//
// 判定口径：
//   - 场景 + 决策的关键词重合度（Jaccard 相似度）≥ 阈值 ⇒ 报为 suspect
//   - 来源记忆完全相同 ⇒ 作为**加强理由**附加，不作独立触发
//     （早期版本让来源独立触发，真实文档上凭空多报 5 对主题不同的条目）
//   - 两两比较里若一条与多条都高，保留最高配对（每条最多参与一个配对）
//
// 本文件是**消费侧只读检查**，不改文档：合并动作仍走 write/人工编辑路径。

// decisionPatternEntry 是文档里解析出的一条决策模式。
type decisionPatternEntry struct {
	ID       string
	Title    string
	Scene    string
	Decision string
	Source   string
}

// decisionPatternSuspect 是一对疑似同题的条目。
type decisionPatternSuspect struct {
	A           string `json:"a"`
	B           string `json:"b"`
	Similarity  float64 `json:"similarity"`
	SharedTerms []string `json:"sharedTerms"`
	SameSource  bool     `json:"sameSource"`
	Reason      string   `json:"reason"`
}

// decisionPatternCheckResult 是 check 动作的输出载荷。
type decisionPatternCheckResult struct {
	FilePath       string                    `json:"filePath"`
	TotalEntries   int                       `json:"totalEntries"`
	SuspectPairs   []decisionPatternSuspect  `json:"suspectPairs"`
	Threshold      float64                   `json:"similarityThreshold"`
	Recommendation string                    `json:"recommendation"`
}

// decisionPatternCheckThreshold 是判定疑似同题的相似度阈值。
// 0.62 是保守取值：宁可漏报（人工再看）也不误报（自动合并错条目）。
const decisionPatternCheckThreshold = 0.62

// check 扫描决策模式文件，输出疑似同题的条目对与合并建议（只读）。
func (t decisionSolidifyTool) check() (string, error) {
	raw, err := os.ReadFile(t.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			out, _ := json.MarshalIndent(decisionPatternCheckResult{
				FilePath:       t.filePath,
				SuspectPairs:   []decisionPatternSuspect{},
				Threshold:      decisionPatternCheckThreshold,
				Recommendation: "文件尚不存在，无可检查条目。",
			}, "", "  ")
			return string(out), nil
		}
		return "", err
	}
	entries := parseDecisionPatternEntries(string(raw))
	suspects := findSuspectDecisionPatternPairs(entries, decisionPatternCheckThreshold)
	recommendation := "未发现疑似同题条目，无需合并。"
	if len(suspects) > 0 {
		recommendation = "发现疑似同题条目，建议人工核对后合并：合并时保留旧编号承载合并内容（被合并方的编号退役），" +
			"不要新建重复条目；判不准就不合并——误合并会把两条不同纪律揉成一条。"
	}
	out, err := json.MarshalIndent(decisionPatternCheckResult{
		FilePath:       t.filePath,
		TotalEntries:   len(entries),
		SuspectPairs:   suspects,
		Threshold:      decisionPatternCheckThreshold,
		Recommendation: recommendation,
	}, "", "  ")
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// decisionPatternHeadingRe 匹配条目标题。
var decisionPatternHeadingRe = regexp.MustCompile(`^## (DP-\d+)`)

// parseDecisionPatternEntries 解析文档里的全部条目（含无场景/决策 bullet 的
// 段落也解析出来——它们同样可能与别的条目同题）。
func parseDecisionPatternEntries(content string) []decisionPatternEntry {
	var out []decisionPatternEntry
	var cur *decisionPatternEntry
	flush := func() {
		if cur != nil {
			out = append(out, *cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if m := decisionPatternHeadingRe.FindStringSubmatch(trimmed); m != nil {
			flush()
			cur = &decisionPatternEntry{ID: m[1], Title: trimmed}
			continue
		}
		if cur == nil {
			continue
		}
		switch {
		case cur.Scene == "" && strings.HasPrefix(trimmed, "- 场景"):
			cur.Scene = decisionPatternBulletValue(trimmed, "- 场景")
		case cur.Decision == "" && strings.HasPrefix(trimmed, "- 决策"):
			cur.Decision = decisionPatternBulletValue(trimmed, "- 决策")
		case cur.Source == "" && strings.HasPrefix(trimmed, "- 来源"):
			cur.Source = decisionPatternBulletValue(trimmed, "- 来源")
		}
	}
	flush()
	return out
}

// decisionPatternBulletValue 取 bullet 前缀后的正文（去掉中英文冒号）。
func decisionPatternBulletValue(trimmed, prefix string) string {
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
	rest = strings.TrimPrefix(rest, "：")
	rest = strings.TrimPrefix(rest, ":")
	return strings.TrimSpace(rest)
}

// decisionPatternStopTerms 是判定关键词时忽略的高频虚词与英文停用词。
var decisionPatternStopTerms = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "that": true, "this": true,
	"from": true, "are": true, "was": true, "not": true, "but": true, "has": true,
	"have": true, "you": true, "your": true, "when": true, "then": true, "all": true,
	"一个": true, "一条": true, "这个": true, "那个": true, "如果": true, "或者": true,
	"以及": true, "并且": true, "但是": true, "因为": true, "所以": true, "不是": true,
	"就是": true, "这样": true, "那样": true, "什么": true, "怎么": true, "需要": true,
	"可以": true, "应该": true, "必须": true, "不要": true, "直接": true, "一律": true,
	"先": true, "再": true, "就": true, "都": true, "也": true, "并": true,
}

// decisionPatternTerms 从一段中文/混合文本里抽出判定用的关键词集合。
// 中文按 2-gram 切分（无需分词器，对同题判定足够），英文/数字按词切分。
func decisionPatternTerms(text string) map[string]bool {
	terms := map[string]bool{}
	lower := strings.ToLower(text)
	// 英文与数字词
	for _, w := range regexp.MustCompile(`[a-z0-9_]{2,}`).FindAllString(lower, -1) {
		if !decisionPatternStopTerms[w] {
			terms[w] = true
		}
	}
	// 中文 2-gram（逐字滑窗，跨标点也算——标点差异不该让同题漏判）
	cn := regexp.MustCompile(`[\p{Han}]+`).FindAllString(lower, -1)
	for _, run := range cn {
		runes := []rune(run)
		for i := 0; i+1 < len(runes); i++ {
			gram := string(runes[i : i+2])
			if !decisionPatternStopTerms[gram] {
				terms[gram] = true
			}
		}
	}
	return terms
}

// findSuspectDecisionPatternPairs 两两比较条目，找出疑似同题的对。
// 保守取向：只报高相似度对，且每条最多参与一个配对（取其最高相似者）。
func findSuspectDecisionPatternPairs(entries []decisionPatternEntry, threshold float64) []decisionPatternSuspect {
	type scored struct {
		a, b         string
		sim          float64
		shared       []string
		sourceShared bool
	}
	var candidates []scored

	termsCache := make(map[string]map[string]bool, len(entries))
	sourceKey := func(e decisionPatternEntry) string {
		// 用**完整来源串**（去空白后）作同题信号。早期实现取「首段」
		// （按 - 切分的第一段），在真实文档上误报严重：「用户决策思路六条判据-…」
		// 这类前缀被多条共享，但它们主题完全不同（实测真实文档凭空多报 5 对，
		// 相似度低至 0.012）。完整串相同才是「同一来源记忆被固化两次」的准信号。
		return strings.Join(strings.Fields(e.Source), "")
	}

	for i := range entries {
		for j := i + 1; j < len(entries); j++ {
			a, b := entries[i], entries[j]
			if a.Scene == "" && a.Decision == "" {
				continue
			}
			if b.Scene == "" && b.Decision == "" {
				continue
			}
			ta, ok := termsCache[a.ID]
			if !ok {
				ta = decisionPatternTerms(a.Scene + " " + a.Decision)
				termsCache[a.ID] = ta
			}
			tb, ok := termsCache[b.ID]
			if !ok {
				tb = decisionPatternTerms(b.Scene + " " + b.Decision)
				termsCache[b.ID] = tb
			}
			sim, shared := jaccard(ta, tb)
			sk := sourceKey(a)
			sourceShared := sk != "" && sk == sourceKey(b)
			// 触发条件只有一个：**文本相似度达标**。
			// 来源相同只作**加强理由**，不作独立触发——早期版本让它独立触发，
			// 结果在真实文档上把主题完全不同、仅共享来源前缀的条目判成同题
			// （误报代价高：会把两条不同纪律揉成一条）。
			// 相似度**不因来源相同而被抬成 1.0**——那会掩盖真实文本差距，
			// 让输出里的数值失去参考价值。
			if sim < threshold {
				continue
			}
			candidates = append(candidates, scored{a: a.ID, b: b.ID, sim: sim, shared: shared, sourceShared: sourceShared})
		}
	}

	// 每条最多参与一个配对：按相似度降序贪心选取。
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].sim > candidates[j].sim })
	used := map[string]bool{}
	// 用空切片而非 nil：nil 序列化成 JSON 的 null，模型读 null 与 [] 语义不同
	// （前者像「没这个字段」）。下游按数组遍历，空数组才是「确实没有」。
	out := make([]decisionPatternSuspect, 0, len(candidates))
	for _, c := range candidates {
		if used[c.a] || used[c.b] {
			continue
		}
		used[c.a] = true
		used[c.b] = true
		reason := "场景+决策关键词高度重合"
		if c.sourceShared {
			reason = "来源记忆相同 + 场景/决策高度重合"
		}
		out = append(out, decisionPatternSuspect{
			A: c.a, B: c.b, Similarity: c.sim, SharedTerms: c.shared,
			SameSource: c.sourceShared, Reason: reason,
		})
	}
	return out
}

// jaccard 返回两个词项集合的 Jaccard 相似度与共有词项。
func jaccard(a, b map[string]bool) (float64, []string) {
	if len(a) == 0 || len(b) == 0 {
		return 0, nil
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0, nil
	}
	shared := make([]string, 0, inter)
	for k := range a {
		if b[k] {
			shared = append(shared, k)
		}
	}
	sort.Strings(shared)
	if len(shared) > 12 {
		shared = shared[:12]
	}
	return float64(inter) / float64(union), shared
}
