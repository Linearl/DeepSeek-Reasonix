package session

// 迁移自根（tl2011 波2 S3b 轻簇：context_baseline hover 读口，纯体；分层归属=域服务）。
// tl2033/tl1570 口径注释随符号走。wire 类型主侧别名保 wailsjs 零漂移。

import (
	"fmt"
	"strings"

	"reasonix/internal/agent"
)

// tl2033：侧栏对话行 hover 卡的「上次实测上下文长度」读口。
//
// 数据源 = .jsonl.meta sidecar 的 context_baseline 字段（tl1570 落盘口径）：
// provider 自己报的实价 prompt（cache-hit+miss、工具定义、系统框架、真实图片价），
// 每次可信采样随写、跨重启有效、跟随 trash/换位链（SessionSidecarFiles 内含
// SessionMeta）。本读口只读不写——零新增写路径，采集链一动不动（non-goal）。
//
// 口径差异（有意为之）：超窗判定消费者（agent.loadPersistedContextBaseline）带
// 24h 有效期与 provider/model 匹配门；本读口是展示面——用户要的正是「上一次
// 实测值+测量时刻」，陈旧值靠时间戳自明，不做任何有效期门。无实测（新会话/
// pre-tl1570 meta/锚被 fold 清除）答 nil，前端据此显示「暂无实测数据」，
// 不拿 0/估算冒充（验收②）。

// SessionContextBaselineView is the wire shape of one session's persisted
// context_baseline record. SampledAtMs is unix ms (0 = the record predates a
// stamped write, which the persist chain never produces today).
type SessionContextBaselineView struct {
	PromptTokens     int    `json:"promptTokens"`
	CompletionTokens int    `json:"completionTokens"`
	CoveredChars     int64  `json:"coveredChars"`
	ImageTokens      int    `json:"imageTokens"`
	ProviderName     string `json:"providerName"`
	ModelRef         string `json:"modelRef"`
	SampledAtMs      int64  `json:"sampledAtMs"`
}

// GetSessionContextBaseline answers the sidebar hover card for ONE session
// path — a per-path read like GetSessionPurpose: the project-tree payload
// never carries baseline records (a sidecar read per row on every tree
// refresh is exactly the cost the tree avoids), so the hover fetches lazily
// and the frontend caches. A missing sidecar, a sidecar without the field,
// and a cleared anchor all answer (nil, nil): no measurement is a normal
// state, not an error.
func GetSessionContextBaseline(sessionPath string) (*SessionContextBaselineView, error) {
	path := strings.TrimSpace(sessionPath)
	if path == "" {
		return nil, fmt.Errorf("session path is required")
	}
	meta, ok, err := agent.LoadBranchMeta(path)
	if err != nil {
		return nil, err
	}
	if !ok || meta.ContextBaseline == nil {
		return nil, nil
	}
	rec := meta.ContextBaseline
	var sampledAtMs int64
	if !rec.SampledAt.IsZero() {
		sampledAtMs = rec.SampledAt.UnixMilli()
	}
	return &SessionContextBaselineView{
		PromptTokens:     rec.PromptTokens,
		CompletionTokens: rec.CompletionTokens,
		CoveredChars:     rec.CoveredChars,
		ImageTokens:      rec.ImageTokens,
		ProviderName:     rec.ProviderName,
		ModelRef:         rec.ModelRef,
		SampledAtMs:      sampledAtMs,
	}, nil
}
