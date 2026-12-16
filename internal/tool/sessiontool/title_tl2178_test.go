package sessiontool

// tl2178 破坏即红对偶（验收标准 2，self 面）：rename(action=self) 与
// set_session_title 弃用别名经同一真实宿主绑定实例（NewSetSessionTitleTool）
// 执行，文本结果必须 byte 级相等、宿主写入（agent.RenameSession sidecar）
// 落点一致。放本包的原因：sessiontool 依赖 agent（title.go 用
// agent.SubagentDepth/agent.RenameSession），agent 包的内部测试无法反向
// import 本包构造真实例（会循环）——真工具等价只能在这里测；agent 包内的
// stub 路由等价（session_manage_tools_merged_test.go）补转发面。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/tool"
)

func TestRenameSelfMergedMatchesAliasWithRealTool(t *testing.T) {
	ctx := context.Background()
	title := "当前会话新标题"

	mkBound := func(t *testing.T) tool.Tool {
		t.Helper()
		dir := t.TempDir()
		path := filepath.Join(dir, "self.jsonl")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatalf("seed session file: %v", err)
		}
		return NewSetSessionTitleTool(dir, func() string { return path }, nil)
	}

	mergedOut, err := agent.NewRenameTool(agent.SessionCollabConfig{}, nil, mkBound(t)).Execute(ctx, json.RawMessage(`{"action":"self","title":"`+title+`"}`))
	if err != nil {
		t.Fatalf("self merged: %v", err)
	}
	aliasOut, err := agent.NewSetSessionTitleAliasTool(mkBound(t)).Execute(ctx, json.RawMessage(`{"title":"`+title+`"}`))
	if err != nil {
		t.Fatalf("self alias: %v", err)
	}
	if mergedOut != aliasOut {
		t.Fatalf("self text diverged (破坏即红对偶失败)\nmerged: %q\nalias:  %q", mergedOut, aliasOut)
	}
	if !strings.Contains(mergedOut, title) {
		t.Fatalf("self result lost the title: %q", mergedOut)
	}

	// 清除（空 title）两条路径同文案。
	clearMerged, err := agent.NewRenameTool(agent.SessionCollabConfig{}, nil, mkBound(t)).Execute(ctx, json.RawMessage(`{"action":"self","title":""}`))
	if err != nil {
		t.Fatalf("self clear merged: %v", err)
	}
	clearAlias, err := agent.NewSetSessionTitleAliasTool(mkBound(t)).Execute(ctx, json.RawMessage(`{"title":""}`))
	if err != nil {
		t.Fatalf("self clear alias: %v", err)
	}
	if clearMerged != clearAlias {
		t.Fatalf("self clear text diverged: %q vs %q", clearMerged, clearAlias)
	}
	if !strings.Contains(clearMerged, "Cleared") {
		t.Fatalf("clear wording regressed: %q", clearMerged)
	}

	// subagent 拒绝面在两条路径等价（同一实现内检查——别名不得绕过）。
	subCtx := agent.WithSubagentDepth(ctx, 1)
	_, errSubMerged := agent.NewRenameTool(agent.SessionCollabConfig{}, nil, mkBound(t)).Execute(subCtx, json.RawMessage(`{"action":"self","title":"x"}`))
	_, errSubAlias := agent.NewSetSessionTitleAliasTool(mkBound(t)).Execute(subCtx, json.RawMessage(`{"title":"x"}`))
	if (errSubMerged == nil) != (errSubAlias == nil) {
		t.Fatalf("subagent refusal presence diverged: %v vs %v", errSubMerged, errSubAlias)
	}
	if errSubMerged == nil || !strings.Contains(errSubMerged.Error(), "only the parent conversation") {
		t.Fatalf("subagent refusal regressed: %v", errSubMerged)
	}
}
