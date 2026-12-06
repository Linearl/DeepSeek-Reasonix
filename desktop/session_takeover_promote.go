package main

// session_takeover_promote.go — 本地旁观者（spectator）晋升回写者：A -> B -> A
// 交接的完成半段。tl2011 D批 takeover 簇迁移（包142 T1）：三态谓词本体迁
// session.TakeoverTabStateOf（成员查询 registered 在本壳锁契约内装配）；镜像/
// 注册表/收养面经 takeover_shims.go 壳。promoteLocalTakeoverSpectator 留 main：
// 体=runtime 重建事务（rebind/runtime cluster 机械面，App.mu/
// runtimeAdmissionMu/TurnStartMu 锁纪律），takeover 域触点全部经壳。

import (

	"reasonix/internal/agent"
)

var takeoverBuildLocalSpectatorCandidateForTest func(*App, *WorkspaceTab, tabRuntimeSnapshot, string, *agent.Session) (*sessionRebindCandidate, error)












