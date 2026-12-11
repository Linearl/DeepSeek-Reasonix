package agent

import "testing"

// tl2155：reasonix-image-context 块注册补齐（tl2133 同族，防御性）。
//
// 发射点 internal/imageinput/summary_content.go:32 visionSummaryContext →
// AppendSummary（尾部 append：接缝 "\n\n" 在块前、闭合标签后无 "\n\n" 家族
// 尾缝字面量，故 tl2133 的 seam 签名扫描器 TestSeamSignatureEmittersAreRegistered
// 不覆盖该发射面——这就是漏注册逃过全量扫描的机制）。
//
// 生成链条件可达：仅当模型不支持原生图片输入（agent native=false /
// controller imageInputEnabled=false）且有图时，control.prepareVisionTurn
// （internal/control/vision_summary.go:30）与 agent.processToolImages
// （internal/agent/imageinput.go:39）才把块 append 进 provider 文本并随
// userMessage.Content 落盘（internal/agent/run_loop.go）；默认原生视觉模型
// 配置下三条路径全部短路，块不生成。
//
// 显示侧显式分流：带文字发图轮 RawContent=用户原文（WithVisionSummary 注释
// 自认 "keeping RawContent as the user-visible text"，UserMessageText 优先
// RawContent），主显示路径块不可见=主泄露面不存在。本注册表条目兜的是
// fallback 面：纯图零文字轮 RawContent 为空时显示退到 UserPreviewText →
// StripTransientUserBlocks，notice 通道（desktop history_notice_rows.go 直接
// StripTransientUserBlocks）与前端折叠分类（HOST_BLOCK_TAGS 镜像）同源——
// 未注册时兜底面把整块 XML 渲染成正文（tl2133 同族形态）。

// tl2155ImageContextBlock mirrors summary_content.go:32 的发射形态
// （version/untrusted 属性 + 摘要正文），纯图零文字轮落盘 Content 即此块
// （TrimLeft 空白后块在 leading 位，属本注册表「前导块」剥离语义面）。
var tl2155ImageContextBlock = "<reasonix-image-context version=\"1\" untrusted=\"true\">\n" +
	"Image understanding summary from vision-model:\n" +
	"图表显示 Revenue 42。\n" +
	"</reasonix-image-context>"

// 破坏即红（红证）：注册表漏 reasonix-image-context 时本断言输出=整块 XML
// 正文（兜底面泄漏形态）。补注册后剥离结果必须为空（纯图轮无用户正文可保留）。
func TestStripTransientUserBlocksTakesImageContextBlock(t *testing.T) {
	if got := StripTransientUserBlocks(tl2155ImageContextBlock); got != "" {
		t.Fatalf("image-context block survived strip (注册表漏 tl2155): %q", got)
	}
}

// 预览/标题派生面同源断言（UserPreviewText 内部走 StripTransientUserBlocks；
// 纯图零文字轮显示退到本路径）。
func TestUserPreviewTextCleanOfImageContextBlock(t *testing.T) {
	if got := UserPreviewText("\n\n" + tl2155ImageContextBlock); got != "" {
		t.Fatalf("preview leaked image-context block: %q", got)
	}
}

// 家族语义对偶：带文字发图轮块 append 在用户文字尾部（AppendSummary 语义），
// 但该形态显示走 RawContent 不经 strip；strip 家族只锚 leading——用户文字
// 在前时尾块不是本注册表语义面，strip 不得改动正文。防止未来把 strip 放宽成
// 全局删除误伤用户正文（tl2133 对偶同源）。
func TestStripTransientUserBlocksKeepsTextWithTrailingImageContext(t *testing.T) {
	in := "帮我看这张图\n\n" + tl2155ImageContextBlock
	if got := StripTransientUserBlocks(in); got != in {
		t.Fatalf("text-bearing turn was altered by strip: got %q, want %q", got, in)
	}
}

// 对偶：用户正文提及标签名不误伤（tl2133 对偶同款，无块形态）。
func TestStripTransientUserBlocksSparesInlineImageContextMention(t *testing.T) {
	in := "帮我对比 <reasonix-image-context> 与 <session-context> 这两个标签的用法"
	if got := StripTransientUserBlocks(in); got != in {
		t.Fatalf("inline mention was stripped: got %q, want %q", got, in)
	}
}
