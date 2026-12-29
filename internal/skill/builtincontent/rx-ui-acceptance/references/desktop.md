# 桌面调试、取证和还原

已合并 ll-cdp-reasonix-debug 的连接、导航与排障经验，以及 desktop-automation 的桌面隔离、断言和还原流程。只有这份参考和父级 rx-ui-acceptance 作为新操作依据。旧脚本仅供已有调用者兼容，不能照搬“首个可点”、整页文本匹配、强制点击或无条件 Escape。

## 1　先确定可操作范围

- 当前装机。用宿主已许可的窗口对象，或连接已获准的运行中桌面。记下进程与路径、实际版本、窗口、项目和目标标签、初始面板、折叠、草稿是否存在及焦点。切换可能影响正在输入的用户时先做纯观察。发送、改值、清空、升级、重启、开启服务等不包含在只读验收内。
- 专用隔离桌面。先复用经核实的空白测试实例。只在已有启动授权时新建，使用测试构建、全新独占数据根与合成会话。仅在子进程设置独立的 `REASONIX_HOME`、`APPDATA`、`LOCALAPPDATA` 和独立的 WebView2 用户数据目录，按实际构建验证生效。调试需要时在该子进程启动前给 `REASONIX_WEBVIEW2_EXTRA_ARGS` 指定独占本地端口，例如 `--remote-debugging-port=<空闲端口> --remote-debugging-address=127.0.0.1`。禁止改用户全局开关、注册表、复制真实配置、凭据或会话。记录启动 PID 和时间，核实新进程、测试目录、工作区与 WebView2 所有者完全对应。单实例转交到用户窗口、目录冲突、非本地监听、归属不明时中止。新进程不等于数据已隔离。
- 组件与装机分别留证。前端 mock 可测试排版和拒绝误点，不能证明真实绑定或持久化。跨端行为交给 rx-gc-regression，本流程不启动网关、模拟器或连接手机。

## 2　只连接已确认的目标

Chrome DevTools Protocol（CDP）用于连接运行中的 WebView2。端点在启动时决定。检查该实例数据根的 `logs/desktop/cdp-endpoint.txt`，如标记 pending，可核对同一实例用户数据目录的 `DevToolsActivePort` 与进程命令行。只对已确认的本机端口核对监听进程、父子关系及页面。端点缺失时使用获准的宿主对象或改隔离验证。不要扫描端口、抢占或因连接失败重启用户桌面。

如需对象树，在可解析 Playwright 的受信任 `desktop/frontend` 目录运行。以下变量为已核对的技能绝对目录和端口，区域按当前版本实查。截图可选，路径必须为新文件，先确认整个可见矩形含浮层均无敏感内容。

```powershell
node "$Skill/scripts/ui-snapshot.mjs" $Port --snapshot --scope "nav.experimental-rail"
node "$Skill/scripts/ui-snapshot.mjs" $Port --snapshot --scope "nav.experimental-rail" --shot "$Evidence/rail.png"
```

该只读命令要求唯一的 Wails 主页面、Reasonix 文档、唯一可见区域，默认没有端口和范围。它不接收点击链或任意脚本。连接新版本使用不同 URL、标题或开发服务器时，先核对宿主对象，不能改为取首个页面。超时、空树和页面漂移都不算通过。截图仅供辅助，仍需核对目标没有被遮挡。对象树也可能含私密内容，限定范围并脱敏后再转交。

## 3　交互只使用对象

已有获准的 Playwright Page 时，调用父目录的 `scripts/object-action.cjs`。示例的 guard 由执行者提供，须实时读取目标进程、页面、版本和业务对象是否仍一致。不要写死 true。guard 还要覆盖用户活动和允许动作的范围。连接助手的 singleDesktop 只负责识别页面，不代替业务身份核验。

```js
const {objectAction} = require(skillDir + "/scripts/object-action.cjs")
const rail = page.locator(".experimental-lab nav.experimental-rail")
const group = rail.getByTestId("lab-group-efficiency")
const state = () => group.getAttribute("aria-expanded", {timeout: 1800})
const before = await state()
if (!["true", "false"].includes(before)) throw Error("未知折叠状态")
const toggle = value => objectAction({
  scope: rail, target: {testId: "lab-group-efficiency"}, guard,
  changed: async () => (await state()) === value
})
try {
  if (before === "false") await toggle("true")
  // 核对子项的对象和状态，单纯展开不代表控件已生效
} finally {
  if (before === "false" && await guard() && await state() === "true") await toggle("false")
}
```

优先限定导航、设置卡或活动菜单，再精确匹配角色和名称或稳定 ID。排除消息正文、隐藏层、失活抽屉。中文传参损坏先核对 UTF-8 与实际界面语言，改用稳定 ID。作用域、目标和前置状态都要唯一。超时先核实是否已经生效。定位不到时回查地图与路由，禁止盲目重发。动态页面等待状态变化，避免固定延时或长期缓存元素。

### 缓存调优与开关

在包 171 基线的实验室，`.experimental-layout` 的直接子节点 `.experimental-lab` 和 `.experimental-pane` 是兄弟。前者含导航，后者含多张同样式卡。用 `openCachePane(page,guard)` 展开「提效」和「上下文治理」，只读含唯一 `lab-toggle-cacheTuning` 的卡。入口默认收起，收起后条目从 DOM 卸载。保留调用前的折叠状态，结束时只还原自己的动作。

- 缓存总开关是「关」「开」两个按钮。两者 `aria-pressed` 必须一真一假，行容器没有 `aria-checked`。读取 `enabled`、`readings`、`sliders`、`statuses` 与 `inactiveHint`。驻留值 0 表示恢复默认 24，面板的保存值、当前使用提示与运行中消费端证据分开记。
- 本地服务的开关是原生复选框。对已经获准查看的页面，可用下列读取方法。读取当前的 DOM 属性 `input.checked` 和 `aria-checked`，保留布尔值 false。HTML 的 `checked` 标记可能仍是初始值。两者冲突、混合态或均缺失时记未确认，禁点开关求证。另看加载、禁用、实际监听状态，环境变量开启的 CDP 可能与设置值不同。

```js
const {readChecked} = require(skillDir + "/scripts/object-action.cjs")
for (const section of ["gateway-section","acp-listen-section","cdp-debug-port-section"]) {
  if (await guard() !== true) throw Error("目标已改变")
  const block = page.getByTestId(section)
  if (await block.count() !== 1 || !await block.isVisible()) throw Error("区块不唯一或未显示")
  const input = block.getByRole("switch")
  const state = await readChecked(input)
  const disabled = await input.isDisabled()
  if (await guard() !== true) throw Error("目标已改变")
  console.log(section, state, {disabled})
}
```

### 超高面板

普通 `ui-snapshot.mjs` 不滚动。超出视口时保留限定区域对象树，不能拿可见交集充当完整截图。隔离构建题 1 按 [矩阵与命令](tl2583.md) 显式加 `--shots`。它只滚动设置的内容区，按容器与视口交集分段，检查连续覆盖、目标身份和遮挡采样，结束时还原原滚动位置。仍需逐图复核遮挡与可读性。截图失败会令这次冒烟失败，失败记录保留导航与还原结果。

## 4　现场与隔离分别收尾

1. 导航示例为设置 → 存储与路径 → 查看并合并会话副本。只看入口时不执行合并或删除。等面板实际出现再断言，退出优先点该层“返回工作区”或显式关闭按钮。**聊天页和焦点未知时禁止 Esc**，它可能停止回合。
2. 在 finally 先核对窗口、对象与用户是否已改变现场。只还原自己改过的项目、标签、面板、折叠、滚动和焦点。用户已接管或目标变了就停止并报告差异。禁止关闭已有桌面、浏览器上下文或用户页面。
3. 隔离桌面检查实际视口、缩放和遮挡。最小化时对象可见不等于实际呈现。仅可调整自己的测试窗口。结束后断开自己的驱动，正常退出自己启动且身份仍匹配的进程，核对独占端口释放。按项目回收规范处置测试目录，不按进程名批量清理。保留脱敏证据、最早失败及未恢复项。
4. 无连接日志就报 `context canceled` 时先核实执行器和副作用。无窗口、页面歧义、工具失效先由 Agent 排障，不自动转给用户。记录目标版本、证据层、动作前后、反例、未验范围和恢复结果。
