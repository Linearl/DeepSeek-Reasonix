// session_shims.go — 根侧薄壳（tl2011 分包批次 D 基础簇随件）。
//
// 域实现落 internal/desktop/session（分层：绑定壳/装配 → 编排 → 域服务单向依赖，
// 域服务禁 import 壳）。本文件是过渡期调用面保全壳：main 侧既有消费点
// （recovery/topic/history/settings 等域文件，F1 批迁移对象）经同名未导出
// 函数/var 别名零改动续用；G 批壳收拢时随消费点迁走后删除。
// error var 别名共享不可变 error 值，无写入面（tl2010e var 拷贝教训不适用——
// 该教训针对可变全局/含 Mutex 的值拷贝）。
package main

import "reasonix/desktop/internal/desktop/session"

// ── sanitized session 文件错误族（session_errors.go 三平台件随包）──────────

func friendlySessionFileError(err error) error { return session.FriendlySessionFileError(err) }

func friendlySessionLoadError(err error) error { return session.FriendlySessionLoadError(err) }
