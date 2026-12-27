# 包 171 前端测试类型修复验收矩阵

基线来源：`tmp/logs/171-frontend1.log` 中 `tsc-test-gate` 输出。本次仅处理该日志列出的四个目标测试文件，未调整门禁、基线或生产代码。

| 文件 | 基线诊断 | 验收矩阵 | 修复方向 |
|---|---:|---|---|
| `src/__tests__/tl2370-progress-card.test.tsx` | 21 | reducer 测试事件按生产 reducer 的 `{ type: "event", e }` Action 形状传入；删除未使用的 `t`。 | 通过窄 dispatch 包装器保留原事件与断言。 |
| `src/__tests__/tl2494-model-pill-batch.test.tsx` | 7 | locale key 按生产 `DictKey` 限定；编辑器使用完整 `ProviderView` 和 `ProviderModelCapabilityView` 夹具；路由状态保留 `SettingsTab` 联合类型。 | 替换局部近似类型和不完整 provider 夹具为生产类型。 |
| `src/__tests__/tl2494-model-selection.test.ts` | 2 | partial/full/empty 三种选择均继续验证反选两次的集合与顺序还原。 | 将只读 tuple 元素复制为函数接受的可变数组。 |
| `src/__tests__/tl2526-output-capability.test.tsx` | 4 | 编辑器回调、provider、覆盖项与对话框草稿使用生产接口；可选 DOM 查询结果作为明确布尔值断言。 | 以完整 ProviderView 和生产 capability/override/draft 类型承载夹具。 |

基线合计 34 条诊断。按任务限制，本次未运行编译、测试或依赖安装；最终类型门禁结果需由主会话串行验证。
