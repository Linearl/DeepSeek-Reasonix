package injectionvisibility

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tl2508 C1：SSOT 加载器与降级契约的破坏即红测试族。
// 规则层是纯优化层（失败模式总纲第九族）：任何加载/校验失败必须降级为
// 「没有这层」的行为（fail-open 全 visible），不得成为主路径致命源。

func mustParse(t *testing.T, data []byte) *Ruleset {
	t.Helper()
	rs, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse canonical rules: %v", err)
	}
	return rs
}

// 嵌入的权威文件必须始终可解析——构建期事故由本测试挡在出厂前。
func TestDefaultParsesEmbeddedCanonical(t *testing.T) {
	rs := Default()
	if rs.Version < 1 {
		t.Fatalf("Default().Version = %d, want >= 1", rs.Version)
	}
	if len(rs.Injections) == 0 {
		t.Fatal("Default().Injections is empty")
	}
	again := mustParse(t, CanonicalBytes())
	if again.Checksum() != rs.Checksum() {
		t.Fatalf("checksum unstable: %s vs %s", again.Checksum(), rs.Checksum())
	}
	if CanonicalChecksum() != rs.Checksum() {
		t.Fatal("CanonicalChecksum disagrees with Default().Checksum()")
	}
}

// 双端一致性锚点（验收③）：三类代表性注入的 action 在 SSOT 里的取值——
// serve 端点（GC 同读）与 rx 桌面行为（history 门/前端折叠分类器）都消费
// 同一取值，各自的测试以本表为共同契约。
func TestThreeInjectionClassActions(t *testing.T) {
	rs := Default()
	if got := rs.ActionForInjection(IDCompactionBriefing); got != ActionHidden {
		t.Fatalf("compaction_briefing action = %q, want hidden (机器契约不进 transcript)", got)
	}
	if got := rs.ActionForInjection(IDHostGuidance); got != ActionFolded {
		t.Fatalf("host_guidance action = %q, want folded (任务172 可见但折叠)", got)
	}
	if got := rs.ActionForInjection(IDSteer); got != ActionVisible {
		t.Fatalf("steer action = %q, want visible (用户插话完整可见)", got)
	}
	if got := rs.ActionForInjection(IDHostTransientBlock); got != ActionFolded {
		t.Fatalf("host_transient_block action = %q, want folded (泄漏面兜底)", got)
	}
	if got := rs.ActionForInjection(IDCompactionSummaryTag); got != ActionFolded {
		t.Fatalf("compaction_summary_tag action = %q, want folded (tl2501 消费)", got)
	}
}

// 锚点匹配语义：code 精确、lead 前缀、tag 名精确。
func TestAnchorMatchingSemantics(t *testing.T) {
	rs := Default()
	if a, ok := rs.ActionByCode("steer"); !ok || a != ActionVisible {
		t.Fatalf("ActionByCode(steer) = %q,%v", a, ok)
	}
	if _, ok := rs.ActionByCode("steer_unknown"); ok {
		t.Fatal("unknown code matched")
	}
	a, lead, ok := rs.ActionByLead("Compact the preceding conversation prefix into a durable resume briefing.\nWrite under these exact headings")
	if !ok || a != ActionHidden || !strings.HasPrefix(lead, "Compact") {
		t.Fatalf("ActionByLead(compaction text) = %q,%q,%v", a, lead, ok)
	}
	// 前缀命中但不等值——长文本携带 lead 头。
	if a, _, ok = rs.ActionByLead("[Feedback inbox nudge] 待领取反馈"); !ok || a != ActionFolded {
		t.Fatalf("ActionByLead(feedback nudge) = %q,%v", a, ok)
	}
	if _, _, ok = rs.ActionByLead("用户自己写的普通正文"); ok {
		t.Fatal("plain user text matched a lead")
	}
	if a, ok = rs.ActionByTag("decision-patterns"); !ok || a != ActionFolded {
		t.Fatalf("ActionByTag(decision-patterns) = %q,%v", a, ok)
	}
}

// 破坏即红（红证→降级绿）：各类损坏载荷必须 Parse 报错，且错误可读。
func TestParseRejectsCorruptPayloads(t *testing.T) {
	valid := CanonicalBytes()
	cases := map[string][]byte{
		"not json":            []byte("{{{not json"),
		"unknown field":       []byte(`{"version":1,"injections":[],"typo":"x"}`),
		"version zero":        []byte(`{"version":0,"injections":[{"id":"a","action":"visible","leads":["x"]}]}`),
		"empty injections":    []byte(`{"version":1,"injections":[]}`),
		"bad action":          []byte(`{"version":1,"injections":[{"id":"a","action":"collapse","leads":["x"]}]}`),
		"bad id uppercase":    []byte(`{"version":1,"injections":[{"id":"Bad","action":"visible","leads":["x"]}]}`),
		"dup id":              []byte(`{"version":1,"injections":[{"id":"a","action":"visible","leads":["x"]},{"id":"a","action":"folded","leads":["y"]}]}`),
		"no anchors":          []byte(`{"version":1,"injections":[{"id":"a","action":"visible"}]}`),
		"empty lead member":   []byte(`{"version":1,"injections":[{"id":"a","action":"visible","leads":[""]}]}`),
		"dup lead across":     []byte(`{"version":1,"injections":[{"id":"a","action":"visible","leads":["x"]},{"id":"b","action":"folded","leads":["x"]}]}`),
		"dup tag across":      []byte(`{"version":1,"injections":[{"id":"a","action":"visible","tags":["t"]},{"id":"b","action":"folded","tags":["t"]}]}`),
		"dup code across":     []byte(`{"version":1,"injections":[{"id":"a","action":"visible","codes":["c"]},{"id":"b","action":"folded","codes":["c"]}]}`),
		"truncated canonical": valid[:len(valid)/2],
	}
	for name, data := range cases {
		if _, err := Parse(data); err == nil {
			t.Fatalf("%s: Parse accepted corrupt payload", name)
		} else if !strings.Contains(err.Error(), "injectionvisibility:") {
			t.Fatalf("%s: error not prefixed: %v", name, err)
		}
	}
}

// 降级契约：SafeDefaults 对一切查找 fail-open 到 visible，绝不 panic。
func TestSafeDefaultsFailsOpen(t *testing.T) {
	rs := SafeDefaults()
	if got := rs.ActionForInjection(IDCompactionBriefing); got != ActionVisible {
		t.Fatalf("SafeDefaults ActionForInjection = %q, want visible (安全默认=显示)", got)
	}
	if got := rs.ActionForInjection("anything_unknown"); got != ActionVisible {
		t.Fatalf("unknown id action = %q, want visible", got)
	}
	if _, _, ok := rs.ActionByLead("Compact the preceding"); ok {
		t.Fatal("SafeDefaults matched a lead")
	}
	if _, ok := rs.ActionByCode("steer"); ok {
		t.Fatal("SafeDefaults matched a code")
	}
	if _, ok := rs.ActionByTag("session-context"); ok {
		t.Fatal("SafeDefaults matched a tag")
	}
}

// 生成件同步钉：desktop/frontend/src/lib/injectionVisibility.generated.json
// 必须与权威文件字节相等（C3 起前端消费生成件）。漂移即红，修复=重跑
// `go run scripts/generate-injection-visibility.go`。
func TestFrontendGeneratedCopyMatchesCanonical(t *testing.T) {
	path := filepath.Join("..", "..", "desktop", "frontend", "src", "lib", "injectionVisibility.generated.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read frontend generated copy (先跑 go run scripts/generate-injection-visibility.go): %v", err)
	}
	if string(raw) != string(CanonicalBytes()) {
		t.Fatalf("frontend generated copy drifted from rules.json; regenerate via go run scripts/generate-injection-visibility.go")
	}
	// 生成件自身必须可解析——前端拿到的就是合法规则。
	mustParse(t, raw)
}

// 元数据在位：所有权与契约说明必须随文件走（验收①：路径/格式/所有权明确）。
func TestCanonicalCarriesOwnershipMetadata(t *testing.T) {
	var meta struct {
		Version  int    `json:"version"`
		Owner    string `json:"owner"`
		Contract string `json:"contract"`
	}
	if err := json.Unmarshal(CanonicalBytes(), &meta); err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	if meta.Owner == "" || meta.Contract == "" {
		t.Fatal("rules.json missing owner/contract metadata")
	}
}
