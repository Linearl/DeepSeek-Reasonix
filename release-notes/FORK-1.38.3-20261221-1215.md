# Reasonix Fork 桌面版 1.38.3-20261221-1215 — Release Notes（包166）

<!-- claims: fix-tl2383-read-cache-failopen, feat-tl2384-repolint-nil-receiver, fix-tl2385-ancestry-default-on, fix-tl2386-history-catalog-quota, fix-tl2387-approval-final-decision, fix-tl2389-restore-unselected-tests, fix-tl2390-config-template-cache-key, fix-tl2391-heartbeat-miss-attribution, fix-tl2392-completion-evidence, fix-tl2393-crossplatform-test-entry, fix-tl2394-parallel-edit-recheck, fix-tl2395-usage-zero-vs-missing, fix-tl2363-board-auto-refresh, fix-tl2366-projection-summary-coverage, fix-tl2367-compaction-cas, feat-tl2397-realdata-smoke-gate, fix-tl2399-serve-autopilot-leave, fix-tl2400-models-hidden-filter -->

> 基线：包165 热修 = `1.38.3-20261220-1140`（出包点见 `--verify-baseline auto` 推导=1140 notes 入库提交）。
> 出包点：`main-v2-stable` tip；范围 = 1140 之后 **18 支滚合**（机制修复 4 + 调研复核 9 + 上下文压缩预防 2 + GC 立件 1 + autopilot 权限 1 + 看板工具 1）。

## 稳定性：启动防复发四件（机制修复）

包165 事故（1031 装机启动必崩）的机制层面收口——四道防线全部在出包链与运行时落位：

1. **读侧缓存边界 fail-open**（tl2383）：会话读路径上的缓存/预层任何 panic 或报错，降级为「没有这层」的一次全量重放并留响亮日志——缓存永远不再是失败源（失败模式⑨落地）。附带：durability 注入 panic 与库缺陷 panic 通道分离（`fileutil.CrashInjection`）。
2. **repolint 新规则 nil-receiver**（tl2384）：显式声明容忍 nil 的类型，其字段在方法体外被直访即红——tl2171 事故形态（字段直访致启动崩溃）编译期检出。首版登记事故类型 `sessionTranscriptHasher`。
3. **ancestry 门默认启用**（tl2385）：出包不传 `--verify-baseline` 即中止（包164/165 首发均漏传 opt-in 门空转的同族第二次，治本转 fail-closed）；`--verify-baseline auto` 自动推导上一包构建点；越线 `--no-ancestry` 须台账写明。
4. **出包前真实数据冒烟门**（tl2397）：ancestry 门后、构建前，用本机真实会话只读副本跑启动读路径——非零即 FATAL。1031 事故在出包点可复现（红证逐字符一致），本机 123 会话全过。

## 稳定性：调研复核修复四件

5. **历史索引超限保留可查询数据**（tl2386）：索引超两倍额度反复「清空→重建→再清空」的循环消除（未收敛降级逐出）；空窗期间查询明示「结果不完整」，不再把「没查到」伪装成「从未发生」。
6. **跨端审批终局一致性**（tl2387）：人工拒绝/超时/重连四时序×三面 42 次核验——晚答复活、重放二次执行、旧卡清新卡、拒绝后执行四类假设缺陷均未复现，回归测试入库；回执分型（recovered/conflict/cancelled 等）供移动端消费。
7. **启动配置缓存键一致**（tl2390）：启动窗口内的保存被静默吞掉且跨重启持续的错配实锤并修复——装配缓存键与模板共享同一输入快照，不同源不发布。
8. **跨平台测试入口校正**（tl2393）：macOS 监听测试选包对准迁移后的子包、加零匹配 fail-closed 门；移除两个空跑的死条目；desktop 根包 5 个测试文件的 windows 归属标签修复（darwin/linux 编译红解除）。

## 记忆与上下文：压缩预防与检索

9. **前插后摘要覆盖重锚**（tl2366）：向对话开头装回丢失消息时，摘要的覆盖声明同事务平移并留自描述行——冷启动不再按旧位置拼接漏发新内容/重放旧段（四组冷启动三红转绿；历史旧数据拒绝可疑恢复）。
10. **压缩提交 CAS 以计划基准终验**（tl2367）：本地精简与模型压缩并发互相作废的浪费消除（改写权同一把锁串行）；合并期间改写已折叠正文后旧摘要「两份刷新快照互证照装」的正确性缺陷修复——CAS 对计划基准终验，纯追加放行新尾部恰好一次。
11. **缓存用量缺失/零值可分**（tl2395）：五响应对照矩阵实测——「丢存在性不是丢值」结论+三读数面同轮矛盾发现（最小展示建议留案）。

## 可信度与基建

12. **完成证据区分命令成功与实际验证**（tl2392）：退出码缺失不再冒充通过；零用例的「测试通过」不再背书（新缺口类型 no_tests_run）；前端结果卡新状态「检查未运行测试」。
13. **恢复 7 条从未运行的测试**（tl2389）：6 条因文件名 `_arm` 后缀被误判架构约束（从未在任何 CI 腿跑过）+1 条编进生产归档混入 testing 依赖。
14. **看板自动刷新**（tl2363）：任务库每次写入后自动刷新浏览器看板（亚秒级），「打开即新鲜」；大库全量导出仍可手动触发；打开前兜底刷新带库路径注入。

## GC 联调配合（桌面侧）

15. **/models 过滤禁用 provider**（tl2400）：禁用（Hidden）provider 的模型不再出现在模型列表——GC 端零改动。
16. **autopilot 档 HTTP 面补齐**（tl2399）：经远程进入无人值守后，切回询问/自动可真实退出（此前出不来）；`/status` 新增 autopilot 回读字段。
17. **模型列表 effort 档位与模型切换**（tl2385 期随包与此前批次已交付的 GC 联调面延续——详见各件任务书）。

## 门禁读数（实录，合并点与分支终态）

| 门禁 | 读数 |
|---|---|
| 18 支逐支三证核验（is-ancestor+rev-list） | 18/18 通过，零漏滚 |
| agent 全包 `-count=1` | ok 1010.872s（tl2367）/ ok 900.470s（tl2383）/ ok 518.7s（tl2395）等逐件在案 |
| control 全包复跑 | ok 628.607s（唯一红=tl2402 预存竞速，已立项） |
| repolint 严格模式（每件交付+合并点） | EXIT=0，基线净变化仅 tl2366 preflight +10（已 justify） |
| fork-integrity（新增 8 锚+manifest 2 登记） | 900/900 |
| 出包链门（本包起） | ancestry 默认启用 + 真实数据冒烟门 123/123 会话 |
