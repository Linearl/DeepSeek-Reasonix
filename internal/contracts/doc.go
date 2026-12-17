// Package contracts 是前端层与基建能力之间的契约面：前端（internal/cli、
// internal/serve 等）经本包接口消费基建能力（会话文件布局、代理网络工厂等），
// 不直接 import 实现包。
//
// 定位是门面而非实现：类型一律以别名转发、行为一律委托回实现包，单一真相源
// 始终留在各基建包内。接口归属与收编台账见同目录 README.md。
package contracts
