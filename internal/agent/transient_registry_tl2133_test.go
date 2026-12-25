package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// tl2133：decision-patterns 注入块 UI 可见=注入泄露。
//
// 历史落盘形态（tl2136 前消息尾注入器，desktop/decision_patterns_inject.go@
// 5fa605839d~1 逐字节镜像）：块 + "\n\n---\n\n用户消息：\n" 接缝 + 用户文本。
// 接缝在标签外——仅注册标签会残留 "--- 用户消息：" 头，专属正则连缝消费。
// 现役注入面已改 system prompt 尾（tl2136，internal/agent/
// decision_pattern_block.go），不再经过本 strip；注册表条目只为历史转录的
// 剥离（display fallback / 预览 / 标题 / 模型 replay）。

const tl2133UserText = "帮我看看这个报错"

// tl2133HistFullPrefix mirrors the retired injector's full-content block plus
// its seam (decisionPatternsBlockBody@5fa605839d~1:155) — everything the
// injector put ahead of the user text.
const tl2133HistFullPrefix = "<decision-patterns>\n" +
	"以下是本工作区沉淀的决策模式（用户确认过的决策边界），处理本条消息时参考遵守；若与本条消息的明确指示冲突，以用户本条消息为准。\n\n" +
	"## DP-0001（2026-11-17 固化）\n" +
	"- 场景：发布前必须跑全量测试\n" +
	"- 决策：先跑包级测试再交分支\n" +
	"\n</decision-patterns>\n\n---\n\n用户消息：\n"

// tl2133HistFullForm mirrors the retired injector's full-content form
// prepended to a user turn (binds_turn.go@5fa605839d~1:1636: input = block + input).
const tl2133HistFullForm = tl2133HistFullPrefix + tl2133UserText

// tl2133HistLayeredForm mirrors the retired injector's tl1772 layered index
// form (decisionPatternsLayeredBlockBody@5fa605839d~1:124).
const tl2133HistLayeredForm = "<decision-patterns>\n" +
	"以下是本工作区沉淀的决策模式索引（每行一条：编号 场景关键词→决策一句话）。硬性要求：处理裁决类或用户纠正类消息时，必须先用文件读取工具读取对应 DP 全文（含完整理由/来源）再回复——全文见 /dp/decision-patterns.md，按行内 DP 编号定位对应条目。若与本条消息的明确指示冲突，以用户本条消息为准。\n\n" +
	"DP-0001 发布前→先跑包级测试\n" +
	"</decision-patterns>\n\n---\n\n用户消息：\n" +
	tl2133UserText

func assertCleanUserText(t *testing.T, name, got string) {
	t.Helper()
	if got != tl2133UserText {
		t.Fatalf("%s: strip output = %q, want bare user text %q", name, got, tl2133UserText)
	}
	for _, residue := range []string{"<decision-patterns>", "用户消息：", "\n---\n", "---\n"} {
		if strings.Contains(got, residue) {
			t.Fatalf("%s: strip output carries residue %q: %q", name, residue, got)
		}
	}
}

// 破坏即红（红证）：注册表漏 decision-patterns 时本组断言输出含整块注入正文
// （用户截图的泄漏形态）。补注册+接缝正则后必须还原用户原文。
func TestStripTransientUserBlocksTakesRetiredDecisionPatternsTurn(t *testing.T) {
	assertCleanUserText(t, "full form", StripTransientUserBlocks(tl2133HistFullForm))
	assertCleanUserText(t, "layered form", StripTransientUserBlocks(tl2133HistLayeredForm))
}

// 预览/标题派生面同源断言（UserPreviewText 内部走 StripTransientUserBlocks）。
func TestUserPreviewTextCleanOfRetiredDecisionPatternsTurn(t *testing.T) {
	assertCleanUserText(t, "preview", UserPreviewText(tl2133HistFullForm))
}

// fixpoint：历史块+seam 之后紧跟 memory compose 家族块（提交时 compose 先
// 拼家族块、注入器再外层前置，落盘即此序）时逐块清干净，用户文本保留。
func TestStripTransientUserBlocksFixpointOverMixedRetiredBlocks(t *testing.T) {
	in := tl2133HistFullPrefix + "<memory-update>\njust-written fact\n</memory-update>\n\n" + tl2133UserText
	assertCleanUserText(t, "mixed", StripTransientUserBlocks(in))
}

// 对偶（破坏即红反向）：用户正文中间（非 leading 位置）出现的
// <decision-patterns> 字样是用户自己打的正文，剥离不得误伤——strip 只锚
// leading 块，这是注册表全家族的共同语义。
func TestStripTransientUserBlocksSparesInlineDecisionPatternsMention(t *testing.T) {
	in := "帮我对比 <decision-patterns> 与 <memory-update> 这两个标签的用法"
	if got := StripTransientUserBlocks(in); got != in {
		t.Fatalf("inline mention was stripped: got %q, want %q", got, in)
	}
}

// 全量扫描断言①（tl2508 改版）：前端手工镜像（hostProtocolNotice.ts
// HOST_BLOCK_TAGS）已退役为 SSOT 生成件（injectionVisibility.generated.json
// ← rules.json 字节级复制）；本钉改钉「生成件 host_transient_block tags ==
// Go 注册表」——生成件↔权威文件字节相等由 injectionvisibility 包
// TestFrontendGeneratedCopyMatchesCanonical 钉死，本测试补注册表↔生成件直连，
// 两边漂移任一方向即红（tl2133 判例：两边同漏 decision-patterns）。
func TestFrontendHostBlockTagsMirrorRegistry(t *testing.T) {
	path := filepath.Join("..", "..", "desktop", "frontend", "src", "lib", "injectionVisibility.generated.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read frontend generated rules (先跑 go run scripts/generate-injection-visibility.go): %v", err)
	}
	m := regexp.MustCompile(`(?s)"id":\s*"host_transient_block",\s*"action":\s*"[a-z]+",\s*"tags":\s*\[(.*?)\]`).FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatalf("host_transient_block tags not found in %s", path)
	}
	front := map[string]bool{}
	for _, tag := range regexp.MustCompile(`"([a-z][a-z0-9-]*)"`).FindAllStringSubmatch(m[1], -1) {
		front[tag[1]] = true
	}
	registry := map[string]bool{}
	for _, tag := range TransientUserBlockTags {
		registry[tag] = true
	}
	var missingInFront, extraInFront []string
	for tag := range registry {
		if !front[tag] {
			missingInFront = append(missingInFront, tag)
		}
	}
	for tag := range front {
		if !registry[tag] {
			extraInFront = append(extraInFront, tag)
		}
	}
	if len(missingInFront) > 0 || len(extraInFront) > 0 {
		t.Fatalf("frontend generated rules drifted from TransientUserBlockTags: missing=%v extra=%v", missingInFront, extraInFront)
	}
}

// 全量扫描断言②（注册表↔发射族集合差=红，机械接缝签名非记忆抽样）：现役树
// internal/ + desktop/ 非 test Go 文件里，字符串字面量出现 `</tag>\n\n`
// （闭合标签+家族接缝，用户文本直连的家族 seam convention）即用户轮前置块
// 发射证据，该 tag 必须已注册。豁免清单必须逐项带归类证据（当前为空）。
func TestSeamSignatureEmittersAreRegistered(t *testing.T) {
	seamRe := regexp.MustCompile("</([a-z][a-z0-9]+(?:-[a-z0-9]+)+)>\\\\n\\\\n")
	// 非用户轮前置块的 seam 签名豁免（逐项归类证据，新增须先归类再入表）：
	// （当前为空——现役树全部 seam 签名标签均在注册表内）
	exempt := map[string]string{}
	roots := []string{filepath.Join("..", "..", "internal"), filepath.Join("..", "..", "desktop")}
	var leaked []string
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case "node_modules", "wailsjs", "dist", ".git":
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for i, line := range strings.Split(string(raw), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "//") || !strings.Contains(line, "\"") {
					continue // 注释行与无字符串字面量行不算发射证据
				}
				for _, m := range seamRe.FindAllStringSubmatch(line, -1) {
					tag := m[1]
					if !slices.Contains(TransientUserBlockTags, tag) {
						if _, ok := exempt[tag]; !ok {
							leaked = append(leaked, filepath.ToSlash(path)+":"+strconv.Itoa(i+1)+" <"+tag+">")
						}
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
	if len(leaked) > 0 {
		t.Fatalf("unregistered seam-signature emitters (发射面↔注册表差集=红):\n%s", strings.Join(leaked, "\n"))
	}
}
