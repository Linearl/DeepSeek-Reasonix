package main

// binds_workflow.go — tl2078 自 binds_app.go 细分新卷（workflow 面）。\n面板快照/取消/暂停/续跑 7 + 模板 CRUD 族 12，19 方法。\n字节级 cut&paste 零行为变更；方案=docs/reasonix/issues/reports/调研报告【非诊断】/tl2078-misc卷细分方案-20261207.md（乙档已批）。

import (
	"context"
	"fmt"
	"reasonix/internal/agent"
	"reasonix/internal/workflow"
	"strings"
	"time"
)

// startWorkflowRunsPump 订阅服务的变更信号，合并后推送全量快照。
func (a *App) startWorkflowRunsPump(ctx context.Context) {
	notify := workflow.Global().Notify()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-notify:
			}
			timer := time.NewTimer(workflowRunsCoalesce)
			drained := false
			for !drained {
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-notify:
				case <-timer.C:
					drained = true
				}
			}
			a.emitWorkflowRuns(ctx)
		}
	}()
}

func (a *App) emitWorkflowRuns(ctx context.Context) {
	a.runtimeEvents.Emit(ctx, "workflow:runs", workflowRunsWire())
}

// WorkflowRunsSnapshot 是面板打开时的全量拉取（Wails 绑定）。
func (a *App) WorkflowRunsSnapshot() []workflowRunWire {
	return workflowRunsWire()
}

// WorkflowCancelRun 中止一次运行（面板停止钮）。未知名或已终态返回 false。
func (a *App) WorkflowCancelRun(runID string) bool {
	return workflow.Global().CancelRun(runID)
}

// WorkflowPauseRun 主动暂停一次运行（tl1335，面板暂停钮）。与停止钮的分界：
// 暂停等当前节点跑完再挂起（在飞执行的工作不丢），run 落 paused 可续态；
// 停止立即砍运行中执行落 interrupted。非 running 或未知名返回 false。
func (a *App) WorkflowPauseRun(runID string) bool {
	return workflow.Global().PauseRun(runID)
}

// WorkflowResumeRun（任务 1316）从断点续跑一次 interrupted run（面板续跑钮）。
// 面板没有调用方会话身份——service 侧以空 sessionID 走 boot 回退源（最新装配
// 的子代理基底）；节点事件不进任何会话 feed，面板由 workflow:runs 推送点亮。
// 不可续（定义漂移/已取消/无 checkpoint）返回错误，文案给已存在的下一步。
func (a *App) WorkflowResumeRun(runID string) (workflowResumeWire, error) {
	res, err := workflow.Global().ResumeRunFromPanel(context.Background(), runID)
	if err != nil {
		return workflowResumeWire{}, err
	}
	return workflowResumeWire{RunID: res.RunID, State: res.State}, nil
}

// ReadWorkflowNodeSubagent（tl1434）回放工作流节点第 occurrence 次（1-based）
// 子代理执行的过程 transcript。只读铁律：整条路径只读——归属证明（ref 必须
// 在 run 的登记表内 + 命中该父会话的 artifact 清单）→ previewSessionMessages
// 纯读投影；不触碰子代理会话的任何写面（不唤醒、不续写、不派生）。
//
// 降级语义：未知 run/节点、无登记关联（legacy run / ephemeral 派发 /
// resume-from-panel 的非持久化子代理）、越界 occurrence 都返回明确错误，
// 面板按错误降级显示，绝不猜路径。transcript 已被清理（会话归档/删除）时
// 返回「尚未保存或已被清理」级错误。
func (a *App) ReadWorkflowNodeSubagent(runID, nodeID string, occurrence int) ([]HistoryMessage, error) {
	return readWorkflowNodeSubagentMessages(workflow.Global(), runID, nodeID, occurrence, a.knownSessionDirs())
}

// WorkflowTemplates 列出全部模板（有效带版本，无效带定位错误）。
func (a *App) WorkflowTemplates() workflow.TemplateListResult {
	return workflow.Global().Templates()
}

// WorkflowTemplateSource 载入一个模板的 canonical JSON。
func (a *App) WorkflowTemplateSource(name string) (workflowTemplateSourceWire, error) {
	doc, version, err := workflow.Global().TemplateSource(name)
	if err != nil {
		return workflowTemplateSourceWire{}, err
	}
	return workflowTemplateSourceWire{Document: doc, Version: version}, nil
}

// WorkflowTemplateInvalidSource 载入一个无效文件的原文（修复用，只读）。
func (a *App) WorkflowTemplateInvalidSource(file string) (string, error) {
	return workflow.Global().InvalidTemplateSource(file)
}

// WorkflowTemplateValidate 校验编辑器文本（不写盘）。
func (a *App) WorkflowTemplateValidate(doc string) workflow.TemplateValidateResult {
	return workflow.Global().ValidateTemplate(doc)
}

// WorkflowTemplateSave 保存（expectedVersion：""=新建，v·…=乐观并发，repair=修无效件）。
func (a *App) WorkflowTemplateSave(doc, expectedVersion string) (workflow.TemplateSaveResult, error) {
	return workflow.Global().SaveTemplate(doc, expectedVersion)
}

// WorkflowTemplateHistory 列出历史版本（新→旧；无历史返回空表）。
func (a *App) WorkflowTemplateHistory(name string) []workflow.TemplateHistoryEntry {
	out := workflow.Global().TemplateHistory(name)
	if out == nil {
		return []workflow.TemplateHistoryEntry{}
	}
	return out
}

// WorkflowTemplateVersionSource 载入一份历史版本原文（保存即恢复）。
func (a *App) WorkflowTemplateVersionSource(name, version string) (string, error) {
	return workflow.Global().TemplateVersionSource(name, version)
}

// templateRunTarget 解析当前标签会话：分支号（基底与归属）+ 工作区根（gate cwd）。
func (a *App) templateRunTarget() (sessionID, workspace string, err error) {
	ctrl := a.activeCtrl()
	if ctrl == nil {
		return "", "", fmt.Errorf("open a session tab first: a workflow template runs on the current tab's session (its workspace and sub-agent tools)")
	}
	path := strings.TrimSpace(ctrl.SessionPath())
	if path == "" {
		return "", "", fmt.Errorf("the current tab has no session yet; send a first message (or open a saved session) before running a workflow template")
	}
	return agent.BranchID(path), strings.TrimSpace(ctrl.WorkspaceRoot()), nil
}

// WorkflowTemplateRunPreview 组装运行前确认窗披露面（gate 命令逐条 deny 预检）。
func (a *App) WorkflowTemplateRunPreview(name string) (workflow.TemplateRunPreview, error) {
	_, workspace, err := a.templateRunTarget()
	if err != nil {
		return workflow.TemplateRunPreview{}, err
	}
	return workflow.Global().PreviewTemplateRun(name, workspace)
}

// WorkflowTemplateRun 在当前标签会话上运行模板（与 workflow_run 同一引擎路径）。
func (a *App) WorkflowTemplateRun(name string) (workflowTemplateRunWire, error) {
	sessionID, workspace, err := a.templateRunTarget()
	if err != nil {
		return workflowTemplateRunWire{}, err
	}
	res, err := workflow.Global().RunTemplate(context.Background(), name, workflow.TemplateRunOptions{SessionID: sessionID, GateDir: workspace})
	if err != nil {
		return workflowTemplateRunWire{}, err
	}
	return workflowTemplateRunWire{RunID: res.RunID, State: res.State}, nil
}

// WorkflowTemplateDelete 删除一个模板（tl1300 定义目录管理面）：head 文件 +
// 历史目录；服务端现读开关自检（写面与 Save 同一道门）。
func (a *App) WorkflowTemplateDelete(name string) error {
	return workflow.Global().DeleteTemplate(name)
}

// WorkflowTemplateRename 改名一个模板（tl1300）：head 改名 + 历史目录随迁；
// 目标名已存在由服务端拒绝，绝不静默覆盖。
func (a *App) WorkflowTemplateRename(name, newName string) error {
	return workflow.Global().RenameTemplate(name, newName)
}
