# Fork v1.38.3-20261202-1008（内部包 · 包133）

- 日期：2026-12-02
- 基线：v1.38.3-20261201-0131（包132）
- 构建：`scripts/build-local-installer.sh`
- <!-- claims: feat-tl1901,feat-tl1908,feat-tl1909,feat-tl1900,feat-tl1905,feat-tl1911,feat-tl1890,feat-tl1891,feat-tl1912,feat-tl1913,feat-tl1914 -->

## 概览

**zcode 线 11 支全量交付包**：CDP 安全姿态恢复（P1 安全）+ 边做边压 TPS 链四件（A 契约/C 接线/B 双密度/D 对账）+ 门禁欠账清偿（baseline 66→8，收缩率 87.9%）+ 白名单/硬编码色 CSS 清账两件（净减 272 条）+ WebView2 进程树递归 + 完成汇报路径可点击。

## ✨ 本包内容

### 🔒 tl1901（P1 安全）：CDP 调试端口开关恢复（撤 tl1741 误退役）

- tl1741 将 `experimental_cdp_debug_port` 误判退役 → **每个用户默认在 127.0.0.1 开着 CDP 端口**（本机任意进程可驱动真实界面=攻击面）。本件恢复开关：默认关、归「设置 → 本地服务」页（ACP 常驻监听下方，不进实验室页）、stable 徽章、loopback-only 随机端口安全姿态不变、关时浏览器参数与网络行为**逐字节不变**（清残留 endpoint 文件）。
- 三语文案修复（原「与没有此功能的版本完全一致」与常开事实矛盾）；实验室双布局源移除该行；`labBulkExcluded` 防实验室批量误开攻击面；测试换代 30 断言五层（config/boot/UI/实验室/三语）。
- **其余 7 项 tl1741 退役开关维持强制常开**（用户 20261130 四拍板逐项核验，本件只拉回 CDP 一项）。

### ⚡ tl1913+tl1911+tl1912+tl1914（TPS 链 A→C→B→D 四件：边做边压 tok/s 全链打通）

- **tl1911 TPS-A 契约先行**：双口径呈现契约成文（估算带 `~`/真值裸值/usage 校准/对账）+ ÷4 两侧收口唯一真相源（前端 `tokenEstimate.ts` + Go `compact_live.go` 单一函数 + 跨端漂移即红双向守护）+ 7 显示点补 `~` + 三语文案。
- **tl1912 TPS-C 三段接线**：子代理 tok/s 生产者（3s 滑动窗口+300ms 停顿剔除+500ms 噪声门+rune SSOT）→ `event.Tool.TokensPerSec` → 前端 reducer/状态栏任务表——**消灭 ⑥⑦ 两处死显示位**；链路实查补齐 3 处隐藏断点（eventwire 序列化/background_runtime 转发/App 刷新回调）；26/26 前端+全链 Go 测试绿。
- **tl1913 TPS-B 双密度折算**（ASCII 0.3 / CJK 0.6 token/char 两侧收口）：÷4 对中文严重低估（1 汉字被当 0.25）——**DeepSeek V4 官方 BPE 黄金样本实测：中文长文误差 -50%→-13%、27 字指令 -59%→-6%、混合代码 -31%→-10%**（误差绝对值降 50–90%，英文无回退）；二级 BPE 词表评估=**不引入**（单套 6.9MB raw/1.8MB gzip 撞 bundle 棘轮 + 多 provider 失配 15–30% + WebView2 堆增 30–60MB，选项 A 候拍板确认）。
- **tl1914 TPS-D 压缩卡对账**：`event.Compaction` 透传 `summaryOutputTokens`（后端已完整采集仅差一步透传）+ 压缩卡详情区契约 C3 三字段渲染（估算 ~/实际/偏差%）+ usage 缺省诚实降级。

### 🧹 tl1908+tl1909（门禁欠账清偿：baseline 66→8，收缩率 87.9%）

- **tl1909 baseline 机制**：运行时测试 baseline 三态裁决（新增红阻断/登记红报告/RECOVERED 收缩）+ 静态可匹配校验（悬空即预检 fail-closed）+ known-failures 补 Go 侧对偶（tl1879 两错位条目现可静态拦截）；**纠偏口径**：盘点 110 红中 44 项系裸 tsx 环境误报（provider×16/heartbeat×8 等标准 runner 直接全绿），真实红 66 条登记。
- **tl1908 六簇清偿**（47 条全部 `shrink --verify` 实跑验绿移出）：workspace 整族 10/10（JSDOM clientHeight mock 缺口+双击定时器等待+getComputedStyle 期望对齐）/lab-yaml 一致性 5/5（tl1899 liveCompact 行漏同步 yaml 一次性打红三测试）/期望字面量+退役引用/Toast-i18n/项目树-Steer-IM 卡/Controller-Quote 族。
- **3 条真实产品缺陷上浮**（候拍板独立小修）：①`labFlags.ts:116-120` merge 丢 log 第 3 实参（tl1741 冲突解决遗漏）②tl1277 回补主题包规则时 6 条 `!important` 覆盖接管按钮底色 ③tl1472 新增 `goal_created/goal_disarmed` notice 未同步前端映射与三语。

### 🎨 tl1890+tl1891（CSS 清账两件：净减 272 条）

- **tl1890 白名单 147 条 100% 闭合**（148→49，净减 99 达 D-2 线 ≤50）：真视觉回退补 CSS 71（全走主题 token）/Tailwind 残留收口 6+清出 4/扫描漏识别修复 2/死类清除 20/语义钩子登记 16 带注释；视觉基线随件刷新 6 张人工核图 2/2 全绿。
- **tl1891 硬编码色 179 条清账**：真待决仅 6 条（99 条早已 tl1800 token 化，账面残留）——归 token 清账 97+豁免登记 owner 74+删除 2+留存 6，**净减 173/-96.6%**。
- 合并后全链验证：class-contract PASS/白名单 49/stale 0/棘轮 122/token 契约 379 双支改动共存。

### 🔍 tl1900（进程树递归）+ tl1905（路径可点击）

- **tl1900**：`listChildProcesses` 改可配置深度后代收集（默认 depth=2 对齐 WebView2 模型）——**活体实测召回 10 后代进程（WebView2 组 7 进程全齐 WS 541.5MB，renderer 351MB 排首位）**，此前约一半常驻内存不可观测；采样开销 avg 12.97ms；直接子进程语义逐字不变。
- **tl1905**：完成汇报卡片四字段（交付物/变更/验证/未做·风险）走正文共享 Markdown 路径链接管线——**交付物路径现可点击跳转**（原纯文本反引号 chip）；同机制 `<dd>` 表面逐一定性。

## 📊 门禁与测试读数

- class-contract 四断言 PASS（白名单 49）/棘轮 122=122/token 契约 379/tsc 0/bridge-signatures 978=978/integrity 857–858/858
- runtime-test-baseline self-test 7/7（含真实子进程端到端三态）
- 各支定向测试读数详见各 merge commit 与回板（全部原样粘贴未截断）

## ⬆️ 升级提醒

- **tl1901 安全姿态**：升级后 CDP 默认关（已手写 `experimental_cdp_debug_port = true` 的存量用户行为不变）；可在设置 → 本地服务 页核验开关行。
- **tl1913 估算口径**：中文会话的 tok/s 与 token 估算值将显著上升（更接近真值）——属预期修正非异常。
- tl1908 剩余 8 条 baseline（3 条真实缺陷候拍板+2 分叉契约+1 Parked+2 排除）详见 runtime-test-baseline.json。
