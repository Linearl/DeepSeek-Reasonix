# internal/contracts 契约面接口归属规范

> 立件：tl2289（契约面改造批1，2026-12-18）；tl2290（契约面改造批2，2026-12-18）。红线门禁 enforce=tl2288（另立件，候批）。

## 1. 定位

前端层（repolint `frontends` 清单：internal/cli / serve / acp / bot / botruntime，及装配根 boot）消费基建能力时，一律经本包接口；不直接 import 基建实现包。依赖方向单向：

```
frontend  →  internal/contracts  →  基建实现包（store / netclient / proc / …）
```

本包是**门面**：不放业务逻辑、不复制实现。类型以别名转发、行为以薄委托回到实现包，单一真相源始终留在实现包内（防双真相源腐化）。

## 2. 收编判据（哪些基建能力进 contracts）

满足其一即可候选，按前端消费频度排批：

1. **前端直连的构造/协议面**——前端 import 实现包以取得类型、构造器或路径协议（批1 的 store/netclient 即此类）。
2. **多前端共享的基建能力**——两个及以上前端消费同一实现包时优先收编。
3. **测试需要替换缝的能力**——接口化后测试可整体替换注入缝。

**不收编**：实现包内部互相消费（与前端无关）、一次性/低频能力、纯 leaf 工具（repolint `leaves` 清单成员自身不得被 contracts 之外的分层依赖扭曲——contracts 不在 leaves 清单，属中间契约层）。

分批台账：

| 批 | 能力域 | 状态 |
|----|--------|------|
| 批1 | store（会话文件布局协议） | 本件收编（`sessionlayout.go`） |
| 批1 | netclient（代理网络工厂） | 本件收编（`net.go`） |
| 批1 | proc（进程原语） | 直连边=0（tl2283/2284 拆包成果），批1 仅登记不建接口 |
| 批2 | provider（含 openai）、fileutil（含 encoding）、shellrun | tl2290 收编；CLI 直连清零 |
| 批2 | mcplaunch | tl2290 核实 CLI 生产与测试直连边=0，无需预造门面 |
| 批3 | projectiondb / secrets / gitcmd / crashreport / filelock | tl2291 收编 CLI 的诊断、脱敏环境、Git 命令、崩溃报告及文件锁消费；薄委托保持实现包为唯一真相源 |

## 3. proc 现状登记（批1 核实结论）

2026-12-18 于 main-v2-stable（67319cc2af）核实：`internal/cli`（含 `_test.go`）import `reasonix/internal/proc` 的直连边 = **0**。前端若未来需要消费进程原语，按本规范新增 `process.go`（接口 + 别名转发 + 默认实现），不在无消费面时预造接口（减法优先）。

## 4. 包组织与命名

- **一能力域一文件**：`net.go`（网络工厂接口）、`sessionlayout.go`（会话布局接口）、`provider.go`（provider/openai 类型别名与函数转发）、`filesystem.go`（fileutil/encoding/shellrun 函数转发）、未来 `process.go`（进程原语）。按消费面选择接口、别名转发或薄委托，不为无替换需求的包预造接口。
- **接口名 = 能力域名词**：`NetFactory`、`SessionLayout`。接口方法名与实现包导出名保持一致，调用侧改动最小、审阅可对照。
- **接口方法集 = 已登记消费面**：只收前端实际消费的符号；前端要消费新符号，先扩接口再改调用（随件在 PR 描述列明增量）。
- **类型别名转发**：`type ProxySpec = netclient.ProxySpec`——零拷贝、零漂移，真相源仍在实现包。
- **常量转发**：`const ModeCustom = netclient.ModeCustom`（编译期等值，无真相源分叉）。
- **注入缝**：包级 var 持默认实现（`Net`、`Sessions`），值接收者 struct 实现；测试可整体替换（替换须在测试内 defer 还原，禁止跨测试泄漏）。

## 5. 变更纪律

1. **contracts 禁止承载逻辑**——只允许别名、常量转发与一行委托；超过一行委托的实现说明该能力该留在实现包。
2. **契约等值测试守护**：`contracts_test.go` 断言门面委托与实现包直调等值（签名/行为漂移即红）。
3. **实现包零改动**：收编只改调用侧与 contracts；实现包（store/netclient/proc）不因收编改动签名或行为。
4. **红线 enforce 归 tl2288/tl2291**：`go-cli-no-adapters` 覆盖十二类受限基建并常开；基线清零，CLI 直连及其深导入不接受基线豁免。
5. **新基建包入册**：新收编须同步更新第 2 节分批台账与归属说明，随件交付。

## 6. 与既有防线分工

- `tools/repolint`（layers.go）：管 leaf 纯净（leaf 不得 import 他包）与前端/控制层粗分层；**不**管 frontend→基建直连。contracts 为普通包（非 leaf），不被 layers 规则约束。
- `scripts/check-architecture.mjs`：管模块归属、依赖方向红线、internal 禁环。contracts→基建实现单向依赖无环；CLI 禁直连与 deep-import 红线常开。
