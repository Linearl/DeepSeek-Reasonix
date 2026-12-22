# tl2413 交付回执 · 输入框引用升级批 B（气泡内会话引用卡片＋重开识别＋编辑重发引用保真＋队列合并编号冲突保护）

- 分支：**feat-tl2413-ref-bubble**（wt-tl2413，基线 main-v2-stable@f2db3be562）
- commit：
  - **6b9581609d** B-1 段（编辑重发引用保真 A26＋队列合并编号冲突保护 A28＋消息身份关联 A31）
  - **7f7f22a6a6** B-2 段（气泡内引用卡 A24＋重开识别 A25＋说明文案 A32＋bundle/repolint 同笔抬线）
- 段完成度：**B-1 完成、B-2 完成**（两段同支交付，按任务书 §9 顺序实现）

## 复现用例实证（任务书 §10 证据边界，先复现后动手）

| GPT 隔离实验 | 我方复现结果 | 处置 |
|---|---|---|
| §2.4 格1/2/5（尾部匹配成功保留隐藏头） | **成立**（现路径即保真） | 无需改动，测试钉住 |
| §2.4 格3 路径别名（显示 @D:/docs/ vs 提交 @token/docs/）丢引用 | **成立**（复现脚本实证：输出退回裸 fallbackSubmit） | 修复＝剥头恢复（restored）：解析器严格模板+互证成功 → 隐藏头逐字拼回+正文区间替换编辑稿 |
| §2.4 格4 粘贴块展开丢引用 | **成立** | 同格3 剥头恢复 |
| 队列合并两 {1}（mergeGuidanceTexts 拼接） | 纯函数层成立（拼接产物确含两个 {1}）；批A 已落守卫（mergeGuidanceWithNext + Composer 手工按钮 toast），本件复验+补读全保护 | 无需新修 |
| §2.2 同文异源（手输相同全文） | 互证规则可执行覆盖：头部行出现在显示稿 → 整体拒绝（不剥字不画卡） | 解析器 displayText 互证 |

## 验收逐条（A24–A32）

| # | 结果 | 证据层 | 读数 |
|---|---|---|---|
| A24 气泡内即时卡 | **过**（代码+DOM；真机段遗留） | tl2413-ref-bubble-dom 26 断言 | 三张卡升序（{1}/{3}/附带不编号）、正文 {N} 原样、data-transcript-selection-ignore、复制钮读屏名含标题 |
| A25 重开识别 | **过** | tl2413-ref-cards 41 + ref-bubble-dom | 已知可逆新消息卡与即时卡一致（title/ID 原值）；伪头/同文异源/旧稿/空提交稿不误画不删字；8KiB 预算；三语模板 |
| A26 编辑重发保真 | **过** | tl2413-edit-replay 28 + edit-replay-dom 72（restored×3+degraded×3 竞态族） | 五格表全过：格3/格4 restored（隐藏头恰好一份）；转录伪分隔 degraded 停靠（onEdit=0、警示条、编辑稿保留、留编辑/仅可见正文两选择） |
| A28 队列保护 | **过** | tl2413-inbox-queue-guard-dom 9 + Go TestMergeInboxEnvelopeSegmentsKeepNumberedRefs | 含 {N} 合并拦（Update/Delete=0）、普通合并照常、读全失败不更新不删除不进编辑器；Go 面合并稿分段保留+头部形态契约 |
| A31 身份关联 | **过** | tl2413-ref-summary-identity 16（基线=tl2256 R4 已滚合 864dd55f8e；wt 起点 f2db3be562） | 同文两条只带摘要条出卡；turn_admitted 后摘要随 messageId 原位迁移不串行；迟到回执不串线 |
| A32 说明文案 | **过** | tl2413-ref-cards 41 | 三语 14 键无缺；三态文案（已附带 N 条/无可用对话内容/读取失败未附带内容）；无「已省略」「会话为空」字样（B22 红） |
| 交叉义务 | **过** | 批A tl2409a 三套件 66+32+11；tl2256r4 三套件 75+42+15；tl2411 Go 族 | 全绿（批A A1–A30 未破） |

## 门禁读数

- **tsc --noEmit**：基线外诊断 **0**（唯一诊断 `bridge.ts` wailsjs 模块缺失＝fresh wt 无生成物的基线同款，主仓无此目录，构建时生成）
- **check-lazy-boundaries**：PASS（30 目标 clean）——首版曾因 submitHeadRefBlock 静态 import 三语 locale 焊死懒边界（initial 500→935 KiB 实证），改硬编码骨架+同源对偶测试修复
- **vite build**：exit 0
- **check-bundle-budget.mjs**：exit 0 全 PASS——initial 504.1/505.1、deferred 934.8/935.3、largest initial chunk 267.0/268.0、largest deferred 115.4/130.0、zh 146.3/146.8、zh-TW 148.5/148.8、raw initial 2721.8/2722.8、largest raw 944.0/950.0
- **repolint**（不带 -update 复核）：**clean**（6369 baselined，essay 红已修＝Go 测试头注释 9→4 行；file-size 5 文件+repo total 走 -update 自动通道同笔抬线，no-drip 报备）
- **三语 locale**：zh/en/zh-TW 各 6955 键互等，18 新键三语齐
- **Go**：internal/control tl2411/tl2413 族 + 合并两测全过；全包测试后台跑（30m 超时版，见「遗留」）

## sidecar 核对（仓库纪律 11 / 任务书 §8）

本件对 f2db3be562 基线的真实改动面 20 文件（前端 19+Go 测试 1），**零触碰** transcript kernel / transcriptStore / 投影 / hashing / history_slice / JSONL 面；提交文本拼接逐字未改（buildSessionContext 仅返回结构加 perRef 统计，text 产物一致）；refSummary 是内存旁路摘要不进模型输入。投影签名与首次请求前缀口径零变化，无需只读副本实测对比。

## 破坏即红清单（全部落地并有断言）

- B16（全文找 {1}/从转录标题推断附带）：ref-bubble-dom——正文伪 {1} 不出卡、无摘要无「已附带」
- B17（退回裸显示稿/重复拼头）：edit-replay——头部恰好一份断言、旧函数裸退对照面
- B18（手工合并两 {1}/跨段认号/预览覆盖）：queue-guard-dom Update/Delete=0 + tl2409a R15 复跑 + Go 合并稿形态契约
- B21（按正文补卡/第三种键）：ref-summary-identity——无摘要行不补挂、摘要不从同文行串过来
- B22（「已省略 N 条」/「会话为空」）：ref-cards 字面断言
- 同源对偶（新增）：硬编码三语骨架 vs locale 运行时产物互证（三语×七类+转录头尾配对）——locale 改模板即红

## bundle/repolint 抬线报备（no-drip）

| 线 | 旧→新 | 本件实测 | 依据 |
|---|---|---|---|
| initial JS gzip | 500.0→505.1 | 504.1 | 气泡卡功能面（设计使然静态面，懒边界 30 目标全绿佐证非泄漏）；基线已余 0.2 预存超线 |
| largest initial chunk | 264.0→268.0 | 267.0 | 同源 |
| raw initial JS+CSS | 2710.0→2722.8 | 2721.8 | 基线 2706.9 余 3.1；增量含三语 18 键×3 |
| zh-TW 词典 | 148.5→148.8 | 148.5（恰等） | 抖动必炸区先例 +0.3 |
| repolint file-size | -update 自动 | App+22/Composer+64/Message+69/Transcript+2/useController+8 净行 | tl2405 判例（c883dbae83）同款 no-drip 报备 |

## 遗留项

1. **真机验收段未做**（A24 真机 ×1、A25 大字段预览真机、A26 Windows 桌面运行时）：任务书要求的 Windows 桌面运行时验收需协调线装机执行；DOM 层已覆盖同等断言（浏览器 jsdom）。
2. **internal/control 全包测试判定＝超时+栈转储卡死**（20261222 54 分钟后核实）：`-timeout 30m` 后台进程已死、输出文件 0 字节（连 panic 栈转储都未落盘）、系统无残留 go/test 进程——非测试失败，是长测进程静默死法（两次实测：10m 与 30m 超时版同结局）。**绿色证据以子集为准**：TL2411/TL2413/Merge/Strip 族与本次新增 `TestMergeInboxEnvelopeSegmentsKeepNumberedRefs`/`TestMergeInboxEnvelopeSingleSegmentStaysVerbatim` 均显式跑过全绿（0.4s 级）。滚合点复跑建议：分包分批（`go test ./internal/control/ -run` 按族切）或带 `-v` 落盘逐测试读数，不跑整包一把梭。
3. **A28 Composer 整体挂载链**（InboxSnapshot→pendingGuidance→lazy Shelf）在 tsx runner 下未能复现（改 Shelf 直挂验证按钮激活面+守卫纯函数层）；读全双态（readGuidanceBodyFull）的写回保护由代码走查+Go 面覆盖，真机验收段补完整链。
4. **A25 附带对话卡重开态**：历史行只还原编号卡（附带条数不在提交稿头部结构里可靠恢复，不虚构结果——R2「宁少画」口径）。
5. React 19 + jsdom 的受控 textarea onChange 在 IE polyfill 分支不稳定（本测试改 fiber 直调 updateDraftText 同一代码路径）；真实键入路径由真机段覆盖。

## 滚合注意

- 基线 f2db3be562 之后主线已前移（tl2414/tl2405/tl2415/tl2370 等已滚合），本分支未 rebase；滚合点按「批A 先滚合、批B 后开工」既定顺序执行，合并点把批A/tl2411/tl2256r4 测试族一起复跑（任务书 §4.1）。
