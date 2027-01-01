# Reasonix Fork 桌面版 1.38.3-20261227-0440 — Release Notes（包170 二次出包；20261227 口径勘误：本版本原误记「包171」）

<!-- claims: fix-tl2524-2525,fix-tl2481-r2,fix-tl2485-r2,fix-tl2444,fix-tl2446,fix-tl2531,fix-tl2530,fix-tl2526,feat-tl2528 -->

> 基线：包170 = `1.38.3-20261226-2030`（ancestry auto 推导）。
> 出包点：`main-v2-stable` tip=ee85af9054；范围 = 2030 之后 **9 支滚合**（10 件：返修 5 + GC 联调缺口 2 + todo 工具 2 + 新能力 1）。GC 端 APK 侧件随 GrandCouncil 仓独立出包，不入本包 claims。

## 多端协作：Global 作用域能力补齐（tl2531，包170 缺口认领）

1. **Global 原生会话七端点从 501 到通**：传图上传/读回、待办、切模型、思考强度（/effort）、权限模式（tool-approval-mode）、composer-profile——归属决策=desktop 内联（与 /inbox/items 同范式：Global 原生会话本就由 desktop 主进程持有，五个操作全是现成桌面能力）。修复前 GC 在 Global 会话传图被提示「请升级电脑端」，实为网关只覆盖了「被真实项目 serve 拥有」的会话。
2. **rx↔GC 错误体契约成文**：拒绝响应统一 `{"code","error"}`，code 为稳定机器码——`route_not_implemented`（电脑端太旧）vs `no_forward_target`（会话无处理方）vs `session_not_held`（409，先 POST /tabs/open）。包170 既有字串逐字保留，仅追加 code 字段。全端点能力清单+code 注册表见 `docs/reasonix/design/RX-GC接口契约-Global作用域能力清单与code注册表-20261227.md`。

## 多端协作：会话租约收养（tl2530）

3. **desktop 不再把自己派生的项目 serve 判成「遗留后台进程」**：根因=租约判定只有「本进程/死孤儿/活外来者」三态，缺「自家派生 serve」这一持有者类——GC 在未运行项目新建会话后 desktop 打开同会话，撞上自家子进程的锁被判成外来者，横幅「启动错误…leftover background process」。修复=识别→协商→重试：按后端派生登记表判定持有者，是自家 serve 则请其让出（POST /release-session）再重试取租约；serve 正在跑回合时提示「等回合结束再打开」，不再让用户重启或 taskkill。独占语义零改动，真外来者文案一字未改。租约判定入口清单（20 处）见 `docs/reasonix/design/desktop会话租约判定入口清单-20261227.md`。

## 模型能力：判定改能力制（tl2526，生图调通返修批）

4. **生图模型判定不再按名称猜**：判定权威=模型能力弹窗勾选「输出：图片」（新增输出三态：文本/图片/音频，文本默认勾但可取消）；tl2473 的 `isImageGenModel` 名判定退役。四缺陷根因修复：保存链按 `IsLikelyChatModel` 过滤致 gpt-image 勾选保存即丢→`ChatProviderModelsForSave` 保留已声明；`generate_image` 报 not configured 真因=旧检测要求整条目全为生图模型→能力制选条目；能力弹窗「生图」徽章替代误导性的「图片能力未识别」。
5. **「智能识别」按钮**：模型列表标题行右侧（刷新模型/手动添加之左）的纯手动按钮——点击才按名称特征预填能力勾选（image→输入文本+输出图片 / tts→输入文本+输出音频 / asr→输入音频+输出文本），作用域=已启用行，只补勾不清已有，草稿态需保存更改。刷新模型/启用行/添加行/打开弹窗均不自动匹配（有测试钉住）。
6. **专用能力模型退出聊天选择器**：输出勾了图片/音频的模型不出现在输入框模型选择中（vision 模型勾的是输入图片，不受影响），内部工具照常调用。

## 新能力：TTS 语音生成第一期（tl2528）

7. **内置 `generate_speech` 工具**：文字→音频，OpenAI audio/speech 协议（默认 alloy/wav，支持 mp3/opus/aac/flac/wav/pcm），同款能力制判定（勾选「输出：音频」为准，名称含 tts 未声明→不 configured）。实验开关 `experimental_tts` **默认关**（设置→实验室，重启生效）。生成音频落盘 `.reasonix/attachments/generated-*.wav`，对话内可播放（远端 tab 不支持音频预览时诚实降级为路径文本）。

## 返修五件（包170 装机真机暴露）

8. **steer 消息技能徽章不渲染**（tl2485 r2）：根因=Go 的 steer 入口把 invocations 参数硬编码 nil，steer 消息永远不带技能结构，渲染层无米下锅。修复=新增透传入口共用同一注入点（单一入口，未另写第二份）。
9. **mimo 额度卡年订显示「本月」**（tl2481 r2）：真实接口时间戳为空格分隔（任务书样例误写 T 分隔），补布局后年订正确显示「年度」。
10. **模型服务药丸开关遮挡模型名**（tl2524）：根因=`ProviderConnections.css` 一条遗留 16px checkbox 规则特异性压制药丸面——该规则在 @import 组件件里，只扫主文件找不到。
11. **信箱消息行漏字截断**（tl2525）：预览行改单行省略号显式契约，任何宽度下截断必有「…」，hover 显示全文。

## todo 工具两件（排期 169 漏件归位）

12. **todo 快赢三子项**（tl2444）：ops 同批 insert+completed 放宽；running 升格认领语义（带 running=true 的并行 in_progress 不占槽）；报错携带权威全量表（每项 step_id/status/level，可按表重建）。三条对偶守住：凭空 completed 仍拒、无标注多 in_progress 仍拒。
13. **管道命令默认警告不拦截**（tl2446）：`python -c … | …`、`cmd | tail` 等内联解释器/管道命令从硬拦改为放行+醒目提示「管道退出码=末段的退出码」；仅门禁判定形态（管道后接 tail/grep 等**且**命令含测试/构建关键词）保留拦截并给 `set -o pipefail` 可复制改写。非管道遮蔽形态维持原硬拦。

---
**质量门读数**：每件滚合主会话复跑核心测试 PASS 行实跑（含各件破坏即红对偶）；合并点门禁链 integrity 901/901 + repolint 严格 clean + check-all-parallel 17/17 + tsc exit 0；wails regen 零漂移。合并点拦下一处：tl2528 的 `workspace-media--audio` CSS 漏定义（check:class-contract，与 tl2119 M2 的 --video 同款判例）主会话补口 ee85af9054。预存红（基线对照同红）：ask-card-layout 两 FAIL、desktop 全包 TestACPListenConfigRidesBothSettingsViews/TestLabBulkApplyWritesUserConfig、control 包 TestAutopilotReversibleAskActivityResetsWindow/TestRecoveryExecutionRiskDoesNotPrompt（2027-01-01 复核：desktop/control 四条已收口实测转绿；ask-card-layout 两 FAIL 留待前端可复跑环境核验）。

**留真机复验**：Global 会话传图/待办/切模型/思考强度/权限模式（GC 平板）；GC 新建会话后 desktop 点开不出启动错误；generate_image 出图（设置→模型→编辑→智能识别→保存）；generate_speech 出声（实验室开 TTS）；steer 发 /技能名 显徽章。
