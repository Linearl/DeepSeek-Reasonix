package main

import (
	"context"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
)

// 任务 1024（草稿优化）：输入栏改写按钮的桌面绑定面。
// 任务 1052：档位参数化——contextBudgetKB 是用户在弹窗里选的上下文长度档
// （2/5/10/20KB；0 = 默认 10KB），Agent 侧按同一档位二次裁剪并守住 20KB 上界。
// tl2596：风格参数化——style 由桌面在每次请求时从已保存的用户配置现读
// （热切换、重启保持），经 config.NormalizeDraftRewriteStyle 归一：缺省/
// 非法值/配置读不到一律折回空串（逐字沿用 1024 拼装）。
//
// 合同（前端 bridge.ts 同名方法）：
//   - 输入：当前 tab、用户草稿全文、前端裁好的最近上下文尾巴（≤所选档位，
//     Agent.DraftRewriteContextBudget 把关）、上下文档位 contextBudgetKB；
//   - 输出：改写后的草稿文本；失败/超时/只读页/无会话一律返回 ""，前端
//     静默降级为「不改写」（立项约束：失败不弹错、不打断输入）；
//   - 通道：控制端口 RewriteDraft → Agent.RewriteDraft —— 辅助模型通道，
//     不进主 turn 上下文、不产生 transcript 消息；结果只回填输入框，绝不
//     自动发送（用户确认后才走正常 submit）。
const draftRewriteTimeout = 60 * time.Second

// resolveDraftRewriteStyle reads the tl2596 style preference (config key
// experimental_draft_rewrite_style) at request time — hot-switchable, persisted
// across restarts. Any load failure degrades to the default style: a preference
// read must never turn a rewrite into an error (the rewrite contract is silent
// degradation). Normalize folds missing/unknown values onto the default so a
// hand-edited config can never smuggle a foreign style in.
func (a *App) resolveDraftRewriteStyle() string {
	cfg, _, err := a.loadDesktopUserConfigForView()
	if err != nil || cfg == nil {
		return config.NormalizeDraftRewriteStyle("")
	}
	return config.NormalizeDraftRewriteStyle(cfg.Agent.ExperimentalDraftRewriteStyle)
}

func rewriteDraftViaCtrl(ctx context.Context, ctrl control.SessionAPI, draft, contextTail string, contextBudgetKB int, style string) string {
	rewriteCtx, cancel := context.WithTimeout(ctx, draftRewriteTimeout)
	defer cancel()
	out, err := ctrl.RewriteDraft(rewriteCtx, draft, contextTail, contextBudgetKB, style)
	if err != nil || strings.TrimSpace(out) == "" {
		return ""
	}
	return out
}

// draftRewriteContextBudgetBytes pins the DEFAULT tail budget (任务 1024 验收：
// 最近 10KB 上下文；任务 1052 之后档位由弹窗决定，此默认值仅在档位缺失时
// 兜底) so both sides cite one number.
func draftRewriteContextBudgetBytes() int { return agent.DraftRewriteBudgetBytes }
