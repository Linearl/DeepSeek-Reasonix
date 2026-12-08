package main

// effort_shims.go — effort 域迁包后的根侧别名层（tl2087）。
//
// 2 个 wire 类型以 `=` 别名保根：绑定方法签名（wails 桥契约）、消费文件与
// 根测试继续用裸名，类型同一性由别名保证。wails 生成的 models.ts 命名空间
// 随源包变为 effort——本次漂移在 scripts/check-bridge-signatures.mjs 的
// EFFORT_NAMESPACE_REGISTRY 登记（settingsview_shims.go tl2058 S2 先例同款；
// 登记清单之外的新漂移仍然红灯）。类型名保持原名（EffortInfo/EffortDomainView），
// 故 json-tags 同名校验不受影响。
//
// 本文件禁止新增实现体；只允许别名与登记注释。

import "reasonix/desktop/internal/desktop/effort"

// Wire types (source: internal/desktop/effort/views.go).
type EffortInfo = effort.EffortInfo

type EffortDomainView = effort.EffortDomainView
