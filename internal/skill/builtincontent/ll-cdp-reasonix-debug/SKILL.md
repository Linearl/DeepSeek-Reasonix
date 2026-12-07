---
name: ll-cdp-reasonix-debug
description: 用 CDP（Chrome DevTools Protocol）+ playwright 自主操作与检查 Reasonix 桌面版界面——截图判读、滚动、点击、打开指定面板（如对话版本管理）、检查 UI 缺陷并还原现场。当需要「自己验证 Reasonix 界面/面板问题」「不依赖用户打开界面」「CDP 调试 reasonix」时使用。触发词：CDP 调试、界面自验、操作 reasonix、检查面板、版本管理检查。
---

# CDP 调试 Reasonix 桌面版（自验操作全流程）

给运行中的 Reasonix 桌面实例开 CDP 端点，用 playwright 连接后做截图/滚动/点击/面板导航，**检查完必须还原现场**。基于 desktop-automation 技能 + 2026-11-06 实战沉淀（含选择器防污染、还原纪律等本技能特有坑）。

## 一、前置：开 CDP 端点（一次性，已开则跳过）

1. config.toml 加（若无）：`[desktop] experimental_cdp_debug_port = true`
2. **必须重启 Reasonix**（boot-time 设置，改完不重启端点永远 pending）
3. 端点读取：`%APPDATA%\reasonix\logs\desktop\cdp-endpoint.txt` → 内容 `127.0.0.1:<port>`
4. 活性自检：`curl -s http://127.0.0.1:<port>/json/version` 返回 `Browser` 字段即活

### ⚠️ endpoint 文件说 `pending` ≠ 端口不可用（20261207 实证，先查这个再谈重启）

`cdp-endpoint.txt` 写 `pending` 只说明**发布环节没解析到端口**，不代表调试服务没起。真实端口在 WebView2 自己的 `DevToolsActivePort` 文件里：

```bash
head -1 %APPDATA%\reasonix-desktop.exe\EBWebView\DevToolsActivePort   # 第一行=真实端口
curl -s http://127.0.0.1:<端口>/json/version                          # 活性验证
```

**机制**（`desktop/internal/desktop/devtools/cdp_debug_port_windows.go:37-58`）：`PublishCDPDebugEndpoint` 只在启动时轮询 20 秒找 `DevToolsActivePort`，窗口内没找到就 `slog.Warn` 后**永久停在 pending，运行期不重试**。所以：

- 文件 `pending` + `DevToolsActivePort` 有值 + curl 活 ⇒ **直接用，不要重启**（20261207 实证：用户判断正确，重启不必要）；
- 文件 `pending` + `DevToolsActivePort` 无值 ⇒ 才需重启。

**别只看 endpoint 文件就下「需要重启」的结论**——先查这两个文件。

## 二、脚本纪律（三坑，实战全踩过）

1. **运行目录（cwd）必须是 `github-repo/reasonix/desktop/frontend/`**——playwright 从 cwd 的 node_modules 解析。**本技能自带模块化脚本**（位置无关，cwd 对即可）：
   ```
   %APPDATA%\reasonix\skills\ll-cdp-reasonix-debug\scripts\
     ui-snapshot.mjs      CLI 入口（参数解析 + do 链分发）
     lib/bound.mjs        有界等待基设（log/withTimeout/全局硬顶 124）
     lib/cdp.mjs          CDP 连接层（createRequire 按 cwd 解析 playwright + 有界连接 + health）
     lib/commands.mjs     指令集（click 防污染 / find 范围排除 / snap / esc / wait / eval / shot + 引号感知分割）
   ```
   用法（`<SK>` = 上述 scripts 目录）：
   ```bash
   cd github-repo/reasonix/desktop/frontend
   node <SK>/ui-snapshot.mjs <port> --snapshot [--scope main|all|<css>]
   node <SK>/ui-snapshot.mjs <port> --do "esc; click:设置; find:局部压缩" [--exclude 词1,词2] [--timeout 30]
   node <SK>/ui-snapshot.mjs <port> --eval "document.title"
   ```
   设计纪律：**一切 await 必须有界**（单步限时 + 全局硬顶 exit 124），stderr 分步时间戳——挂起时最后一行=卡点（20261207 三连卡死教训）。自写脚本若用静态 `import "playwright"`，仍需放 frontend 下（ESM 按脚本位置解析）。
2. **选择器防转录污染**：transcript 里全是讨论文本，宽匹配（`text=设置`、`/版本/`）必撞到自己的转录/脚本文本。用 `text-is("设置")` 精确匹配 + 限定容器（`.sidebar__navitem`、`[class*=settings]`）；`evaluate` 文本扫描要排除 `closest("[class*=transcript]")`（脚本内已内置——click 跳过 inert/转录元素，find 排除侧栏/转录+可见性+最深匹配）
3. **点不动就 evaluate click**：playwright click 被遮挡层拦截（`intercepts pointer events`）时，`page.evaluate(() => el.click())` 直接派发可绕过（实战：「返回工作区」按钮被拦，evaluate click 成功）
4. **🔴 不传中文参数（20261207 实证，踩得很惨）**：中文经 Windows shell 传 node 会遭 GBK 破坏——脚本里 `clickDockTab("文件")` 全部变成 `not-found:undefined`，但**截图照样成功**（截到的是没导航的废图）。判定法：日志里 `have=` 后面是乱码。
   **正解**：中文选择器改用**索引寻址**（`tabs[1]`）或 ASCII 侧信道（`aria-pressed` / `role` / class），中文 label 只用于日志输出。跨进程传参同理（`--only` 参数也别用中文）。
5. **🔴 不盲按 Escape**：技能旧版 `esc` 指令在截图脚本里会**改侧栏焦点/切走会话**（20261207 实证：11 张截图落到别的会话，manifest 的 `sideEffects.activeChanged=true` 才发现）。关闭面板一律用**显式关闭按钮**，且只扫面板容器内的按钮——全页扫 `aria-label` 含 `back/close` 会误点侧栏会话项。
6. **`page.evaluate(fn, arg)` 的第二参数别漏**：`page.evaluate((i) => tabs[i].click())` 忘传 `idx` ⇒ `tabs[undefined]` 抛 `Cannot read properties of undefined`。签名写成 `withTimeout(page.evaluate(fn, idx), ...)` 并在 fn 内 `typeof i !== "number"` 自检（错误会以 `nav=undefined` 形式出现在日志，而不是静默）。
7. **DOM 懒加载用轮询，不用固定 sleep**：dock tab 在面板收起时 `offsetParent===null`，`openRightDock` 后固定 `sleep(700)` 不够 ⇒ `tabs` 数组为空。写 `waitDockTabs()` 轮询到目标数量再点。
8. **🔴 导航失败必须算失败（防假绿）**：截图成功 ≠ 导航成功。脚本要把 `nav` 返回 `not-found`/`out-of-range` 判为 `ok=false`，否则会拿 9 张废图当产出（本轮实际发生过）。
9. **自证零副作用**：脚本开头快照（tab 列表 + 激活会话标题），结尾比对，写进 manifest `sideEffects{tabsChanged, activeChanged}`。这是「还原现场」纪律的可验证形式——只声明不验证等于没做。

### `context canceled` 且零日志输出 = 宿主取消，不是脚本问题（20261207 实证）

跑脚本得到 `error: context canceled`（Go `context.Canceled` 文案，playwright 不会抛这个）且**没有任何 `[t+] connect` 之类脚本日志** ⇒ 失败在 node 启动或宿主执行器层，**重跑同一命令会一直失败**（本轮连踩两次）。

处置顺序：① 先核实现场（端口活性 / 进程数 / 有无副作用）② 用最小只读命令探 bash 通道（如 `echo probe ok`）③ 若通道正常但该命令仍 canceled，换路径（如从源码读选择器替代 CDP 探测）——别原样重跑。

## 三、常用面板导航链（源码指引的真锚）

### 对话版本管理（设置 → 存储与路径）
```
1. 点设置：button.sidebar__utility-button:has(.sr-only:text-is("设置"))
   （或 sidebar__navitem 版，双锚都试）
2. 点 tab：text="存储与路径"
3. 等 lazy load 1.8s → 点入口：text="查看并合并会话副本…"
4. 等扫描 3s+ → 检查面板（管理页全屏态，management-screen）
```

### 还原现场（**必须**，finally 保证）
```
点 text="返回工作区"（evaluate click 兜底）
验证：document.getElementById("management-back") 为 null
```
**纪律**：操作后把用户界面留在原状态——留在设置页/管理页是事故（20261106 实测被用户指出）。

**⚠ esc 指令安全边界（20261208 实测踩坑，强制停止回合两次）**：
- **对话界面（主聊天页）严禁发 esc/双击 esc**——产品语义=「停止当前回合」，会把宿主正在执行的回合强制停止（现象：bash 报 `context canceled`、界面顶部横幅「停止请求等待超时，已按强制停止处理」）
- esc 只允许用于**子页面**：设置页/回收站/管理页等（双击 esc 返回对话界面是用户给的子页面快捷键）
- 不确定当前在哪层界面时：先 `snap`/截图确认，**宁可不 esc**
- 回对话界面的非 esc 路径：点「返回工作区」按钮，或让用户自己切

**滚动提示（用户 20261208）**：内容滚动可**模拟鼠标滚轮**（页面内 dispatch `WheelEvent` 或直接设滚动容器 `scrollTop`），不必盲猜 DOM 结构。

## 四、检查与截图模式

```js
// 滚动实测（找最大滚动容器）
const t = [...document.querySelectorAll("*")].filter(el =>
  ["auto","scroll"].includes(getComputedStyle(el).overflowY) &&
  el.scrollHeight > el.clientHeight + 100
).sort((a,b) => b.scrollHeight - a.scrollHeight)[0];
t.scrollTop += 600;  // 返回 {before, after, max} 即滚动能力实证

// 面板探测（限定 surface 内防假阳性）
const inS = (el) => el.closest("[class*=settings], [class*=Storage], [class*=recovery]");
const cnt = (re) => [...document.querySelectorAll("div,span,th,button,tr,td")]
  .filter(el => inS(el) && el.offsetParent !== null && re.test((el.textContent||"").trim().slice(0,30))).length;
```

截图判读：`page.screenshot({path})` → 用 `view_image` 工具读图（我方视觉判读）；断言以 DOM probe 为主、截图为辅证。

### 批量截图套件骨架（20261207 沉淀，可直接复用）

要点：每界面一个独立单元（失败不阻断后续）、索引寻址、显式关闭、manifest 记 `nav` + `sideEffects` 自证。

```js
const UNITS = [
  { name: "01-main", nav: async () => "noop", restore: async () => "noop" },
  // 底部导航（0=回收站 1=协作中心 2=定时任务 3=设置）——索引，不传中文
  { name: "08-recycle-bin", nav: async () => clickUtilityByIndex(0), restore: async () => closePanel() },
];
const isNavFailure = (nav) => /not-found|out-of-range|no-toggle|no-tabs|no-utility/.test(nav || "");
for (const u of UNITS) {
  const rec = { name: u.name };
  try {
    rec.nav = await u.nav();
    rec.probe = await probeSurface();
    rec.path = await shoot(u.name);
    rec.ok = !isNavFailure(rec.nav);      // 导航失败即失败——防假绿
  } catch (e) { rec.ok = false; rec.error = String(e); }
  finally { rec.restore = await u.restore().catch(() => "restore-failed"); }
  results.push(rec);
}
// 结尾自证零副作用
manifest.sideEffects = { tabsChanged: ..., activeChanged: ... };
```

**关键实现细节**：
- `closePanel()` 只扫面板容器内按钮（`[role=dialog], [class*=panel], [class*=modal], [class*=drawer]`），**绝不扫全页 button**；
- 优先 `document.getElementById("management-back")`（管理页返回按钮）；
- 真实面板选择器（20261207 实证）：右侧边栏 = `.workbench-dock__tab`（8 个：概览/文件/改动/远程/待办/产物/参考/任务）；底部导航 = `.sidebar__utility-button`（4 个：回收站/协作中心/定时任务/设置）；右侧开关 = `.app-chrome__panel-toggle--right`（`aria-pressed` 判开合）；管理页返回 = `#management-back`。

## 五、排障速查

| 症状 | 原因 | 处置 |
|---|---|---|
| 端点 pending 不动 | config 改了没重启，**或**发布环节 20s 轮询错过（运行期不重试） | 先查 `%APPDATA%\reasonix-desktop.exe\EBWebView\DevToolsActivePort` 首行 + curl 验证；真没值才重启 |
| import playwright 失败 | cwd 不在 frontend | `cd` 到 desktop/frontend 再跑（技能脚本位置无关） |
| 选择器撞转录文本 | 宽匹配污染 | text-is 精确 + 容器限定 |
| click 被 intercepted | 遮挡层/动画中 | evaluate(() => el.click()) 绕过 |
| 探测全 0 但界面有 | 面板未展开/未加载 | 点入口后等 3s+ 再 probe |
| 操作后用户界面变了 | 没还原 | finally 里点「返回工作区」 |
| `not-found:undefined` / `have=` 乱码 | 中文参数遭 GBK 破坏 | 改索引寻址或 ASCII 侧信道（纪律 4） |
| 截图成功但内容不对 | 导航失败未判为失败（假绿） | `nav` 失败即 `ok=false`（纪律 8） |
| `Cannot read properties of undefined` | `evaluate(fn, arg)` 漏传第二参数 | 补传参 + fn 内类型自检（纪律 6） |
| `context canceled` 且无脚本日志 | 宿主取消该次调用，非脚本 bug | 核现场 → 探通道 → 换路径，不原样重跑 |

## 六、能力边界

- 只读检查（截图/滚动/探测）随时做；**写操作**（点击删除/归档等）需用户明确授权
- 涉及会话数据的面板（版本管理）检查时**不点破坏性按钮**（删除/清理），只看
- computer-use（/computer-use:run）是另一条需用户逐任务授权的原生通道，本技能 CDP 不需要它
## 七、最小化窗口实测结论（20261106 实证）

| 能力 | 最小化下 | 说明 |
|---|---|---|
| evaluate/DOM/文本/状态读写 | ✅ 可用 | visibilityState 仍为 visible（WebView2 不切 hidden） |
| 布局尺寸断言（getBoundingClientRect） | ❌ 不可信 | viewport 收缩（transcript 886x511 → 400x52），尺寸断言会假红 |
| **截图** | ❌ 残帧 | Chromium 最小化暂停合成（实测拿到 216x36 残块），**截图前必须恢复窗口** |

- **后台态（未最小化被遮挡）已严格验证可用**（20261106：chrome 置前造真后台，Reasonix 被完全遮挡）：DOM=3446、布局 886x511 正常、**截图完整帧 2792x1658**——与最小化（残帧+尺寸失真）形成对比。结论：**后台照常操作，只有最小化才有问题**；截图异常兜底仍是 `bringToFront()`。
- 脚本里的 `page.bringToFront()` 就是为截图/尺寸断言恢复窗口——保留它。
- 找窗口句柄：`Get-Process reasonix-desktop | Select -First 1` 取 `.MainWindowHandle`；`FindWindow(null,"Reasonix")` 会 NOT_FOUND（实际标题带会话名后缀）。
- 最小化/还原窗口（PowerShell）：`Add-Type` 唯一类型名 + `ShowWindow(h,6)` 最小化 / `ShowWindow(h,9)` 还原，`IsIconic(h)` 验证。
