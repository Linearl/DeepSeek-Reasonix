# FORK-1.38.3-20261217-2030（内部包）

包159：**安全治理批（CodeQL path-injection 波1+xss+Dependabot 4PR+预存红清零已修）+装机实测返修三件+评审五条小修+502 状态分裂根治+视觉门基线刷新**——11 支滚合。

<!-- claims: fix-tl2297,fix-tl2287r2,fix-tl2281r1,feat-tl2295,chore-tl2298-deps,feat-tl2296w1-pure,fix-tl2300,chore-tl2294,fix-tl2286,fix-tl2292,fix-tl2302 -->

> 内部包（非 Release）。基线 = 包158 出包点（20261217-1035，tip bb716ba71d）。

## 一、安全治理批

- **CodeQL path-injection 批量治理波1（tl2296）**：internal/agent 域 151 条 alert 全覆盖——94 函数入口 DotDotCheck barrier（42 文件）+taintentry 登记+派生局部 sink guard；agent 包全量 4852 RUN/0 FAIL。triage 定性先行（报告在 handoff），波2-4（desktop/control/memory 域）继续推进中。
- **CodeQL reflected-xss 单点修复（tl2297）**：writeJSONStatus 改走 json.Marshal（查询只认 Marshal 不认 Encoder.Encode，字节恒等零线格式变化）+binds_turn 兜底 coded 体封 verbatim echo 末链——alert #371 定性=查询模型缺口+防御纵深，非可利用漏洞。
- **Dependabot 批（tl2298）**：4 PR 全合（codeql-action/go 组 13/desktop go 组 8 wails 2.17.2/npm 组 12 vite 8.4.2）+vite critical 四处锁全≥修复版（真源头=4 个非维护面目录；**pnpm overrides 对 peerDependencies 无效**实测判例）+mvdan/sh 回退 3.14.1（3.15 确定性回归=shellparse heredoc 判定放松+proc 孙进程漏杀，上游适配 tl2308 立项）。
- **预存红清零（tl2295）**：updater 五处 marker 写点 arm 上移紧邻（tl2259 plannedexit 块推距越出 8 行静态守护窗口，上移零行为变化，守护测试一字未动）——known-failures updater 族 RECOVERED 退役。

## 二、装机实测返修三件

- **tab 滚动位置按 tab 记忆恢复（tl2287 R2，P1）**：R1 无条件滚底被实测证伪——未贴底 tab 切回须停留原位。根因=切面伪影实测被当读者意图（tl1241 demotion 路径+tl2017/tl2131 guard 路径），删 demotion+guard 切面恢复首笔校正退出；已贴底 tab 原位=底（smooth landing 豁免保留）；破坏即红=scrollTop 恢复 M≠底断言。
- **任务面板饼图四点（tl2281 R1）**：盘面 108→150px+饼居中图例两列均分+图例名称数值色槽一一对应+hover 双向联动（角度命中纯函数+单片高亮层）；72 断言含 DOM 级联动破坏即红。
- **新建任务弹窗四点（tl2292）**：空白真因=flex basis 200px 挂基类在 column form 被解释成高度 basis（收窄 fieldrow 上下文）+领域改下拉（tl2205 同款 affordance+自定义展开）+优先级徽章同源 PrioLabel+状态三态可选（pending/in_progress/blocked，Go --status 透传白名单双面钉终态拒绝）。

## 三、评审五条小修（tl2302）

①信箱清空全库口径（确认计数曾用筛选数而实清全库=误删风险，改「清空整个信箱」+全库数+取消默认焦点）②ask 超时留空/0 显式存 15+恢复默认按钮 ③窄栏单列失效修复（@container 规则被同特异性覆盖，真实列数级联断言）④表格短表头 min-width 防断行 ⑤命令面板三修（恢复默认主题文案/placeholder/底栏 i18n+IME 合成态判定+零命中回车原地+Esc 回焦点）。

## 四、网关 502 状态分裂根治（tl2300）

running 态 serve 死亡后无活性监控（sweep 只 idle 回收）→ state=running+stale port 滞留，/manifest 答 running 但首请求拨死端口 502（恰好一次自愈，GC 不重试渲染为「一直加载不出来」）。修复=sweep 对 running 态锁外探活死进程收敛（30s tick 自愈）+gateway dial 级失败同步 respawn+GET/HEAD 重发一次（502 改为与冷启动等同的等待）。

## 五、测试与门禁

- **视觉门 golden 基线刷新（tl2294）**：7/23 张重录（tl1890 起 1811 commit 时效；含 settings-03/09/11/16 四张 spec 首红即断未比到的隐藏时效）——重录后 23 张全量零 diff 全绿；reduce 态基线登记占位候需求。
- **TS 架构门 strict 清零（tl2286）**：5 条违规定性修正——4 条为检查器假阳性（行提取锚点缺陷，已修检查器+补中段形态对偶用例）+1 条真边（markdown.worker 归位 lib）；241 Go 包+977 TS 文件 strict 0 条。

## 升级提醒

1. 装机验收清单见台账《包159出包台账与交验板-20261217》；
2. go 依赖升级含 wails 2.17.2 与 mvdan/sh 回退——出包链已全量门禁；
3. 内部包（非 Release），不推送 tag/CI。

## 安装

staging 内部安装：`restart_update` → `set_target "staging"` → `execute`。
