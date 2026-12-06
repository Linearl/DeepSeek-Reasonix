package main

// manage_shims.go — 包143 manage 簇二刷根侧薄壳垫片（独立文件：与 tl2011 线专属的
// session_shims.go 隔离，避免合并撞车；形态同 tl2011 session_shims.go）。
//
// 簇内实现迁 internal/desktop/session 后，main 侧既有消费点（留根测试等）经同名
// 别名零改动续用；G 批壳收拢时随消费点迁走后删除。wire 类型的别名在对应
// *_shells.go 文件内（绑定壳自含）。随段增量：本提交（M2）仅 manage_sessions
// 域垫片；M3/M4 的垫片随各自段提交。
import (
	"reasonix/desktop/internal/desktop/session"
)

// manageSessionsOperation 类型别名（manage_sessions_test.go 留根消费；
// op log 的 JSON 形态不变）。
type manageSessionsOperation = session.ManageSessionsOperation
