# FORK-v1.38.3-20261203-2345（内部包）

包137：流式渲染双 P1 治本 + 投影失效四件套 + 贴底族治本 + 全窗崩溃链取证 + 安全依赖批。

<!-- claims: feat-tl1970-1928r5,feat-tl1953,feat-tl1964,feat-tl1957,feat-tl1972,feat-tl1963,feat-tl1971,feat-tl1965,feat-tl1952,feat-tl1932,feat-tl1986,feat-tl1987,feat-tl1979,5a769951e4,94ff5b4185,9fd2130db4,33b706b53f,ee39f5ded4,b62afae943,2cc95705f5 -->

> 内部包（非 Release）。基线 = 包136 构建点 `2b6b1f4b63`（notes `3918deaa1f`，已推）。
> tl1968/1969/1983/1987/1970/1928/1984/1986/1932 等的 tl 状态回写归协调线。

## 一、流式渲染双 P1（用户报障核心）

- **tl1970** 主对话 running 期不渲染 + 同条用户消息两气泡：stream-fence 放行条件改造——放行判据从「前端 activeTurnId 相等」改为「turn 仍在运行」+ seq 判重双保险；tl1739r2 防重放防线全量保留（其钉子测试随件全绿）。
- **tl1928 r5** 子代理三面统一流式：文本 delta 与 TPS 收敛到跨 tab 共享 live store（ref 键单一真相源）；父轮结束/切 tab 后 replay 面不再整段跳出；后端协议零改动（turns.jsonl 1070 条 delta 实测完整）。
- 两件合成一支（同文件撞面），A×B 在 `App.tsx` 的并集解经 B 预留薄适配函数接入，tl1953 的回放 tab 直接受益于跨 tab store。

## 二、贴底族治本（931/1776 两修后仍复发的终结）

- **tl1984**：根因=outstanding-target 门无活性保障（引擎静默取消动画后门永久压死 follow，desktop.log gap=1102/1372px 实锤）→ 活性看门狗自愈；931/1776/1939 三修失效链对照表入交付报告；滚动族 16 套回归全绿；tl1740 读者控制权语义不动（对偶钉）。
- 附：±23px 振荡源已由 tl1989 定位（流式 Markdown 双形态行盒语义差），修复候下一包。

## 三、投影失效治本四件套

- **tl1969** NormalizeSession repair 幂等性门禁：12 函数闭包清单 + 6 规则表驱动幂等断言 + 双对偶（枚举结论：全部幂等，无已知红）。
- **tl1968** migrate 分配不幂等假修复：loader 按切片头误判 dirty 的根因修复 + 对偶测试。
- **tl1983** 双 lineage 校验源锚定：tab 内存视图与磁盘各持 lineage 时校验只取同源，杜绝 covered_count 假 overflow（783>279 活体根治）；tl1203/Diet/tl1785 零触碰（diff 实证）。
- **tl1987** 跨进程 lineage 盖写双闸：转正闸+合并闸，旧代际 writer 拒绝盖写新代际已落盘 lineage（破坏即红双探针实测红——拆闸复现 promoted back 盖写）。

## 四、crash 恢复族

- **tl1964** 晋升卡死：rename 被拒 30s×∞ 改为 3 轮失败升级（换时间戳 staging 名重试 + ERROR + notice），滞留 recovery 超时可见徽标；无界等待判据收口。
- **tl1977** crash 后初始化慢日志增强：boot 慢启动（wall/main_enter > 基线 5 倍）自动附环境诊断行（映射盘+可达性+Defender+内存）；crash 前 IO 慢态聚合随 boot summary 带出；launch context 打点。

## 五、系统级取证（报告件，零代码，报告在全局工作区 handoff/）

- **tl1985** dump 归因：17:39 全窗崩溃链定案——虚拟内存不足→AMD 驱动→dwm 连崩→连锁；杀软 UI 进程是受害者非互锁方；引擎 RTP 全程健康。
- **tl1988** 虚拟内存根因：pagefile「初始 0 按需扩容」竞态坐实（System 日志 Application Popup 26 原文）；处置建议=C: 固定 30GB（待用户 2T 盘加装后配置，本包零系统变更）。
- **tl1989** ±23px 高度振荡源定位：流式 Markdown 双形态行盒语义差（pre-wrap 行盒 23.52px ↔ `<p>` 软换行）；修复候下一包。

## 六、安全与依赖（dependabot 4 告警 + 4 PR 推送后归零）

- **tl1972**：npm 安全升级 cross-spawn 7.1.2 / minimatch 11.0.10（抬 tl1373 安全钉）/ terser 5.51.4，随动 eslint 10.16.0 + @typescript-eslint 8.74.0（bundle 四线与包136 逐值相同）；CodeQL 5 条收口（path-injection HasPrefix 显式断言 / clear-text-logging 脱敏 / 测试夹具×3 三选一定性）；Go 组 5 依赖升级（bubbletea 2.2.0 / ansi 0.12.0 / lark 3.14.0 / mcp-go-sdk 1.9.0 / sftp 1.13.13）+ codeql-action 4.39.5；PR #111-114 收编说明。

## 七、bash 工具族

- **tl1976** Windows PATH 补偿：已知 Git 安装路径探测（幂等）+ 启动自检 WARN + 回退——crash 自动重启后 coreutils 127 的第 3 次复发从源头收口（真机实修）。
- **tl1978** timeout 参数生效：上限 600s 钳制（9999999→600s 对偶）、点杀保留部分输出、错误文案含转 run_in_background 提示；默认 300s 维持 fork 现状。
- **tl1982** 超时自动转后台 lifecycle：预算耗尽不 kill、返回后台任务 ID、完成通知、cwd 附注；显式 run_in_background 行为逐项零变化（对偶钉）。

## 八、模型切换族

- **tl1963** 删上游遗留 DeepSeek-V4-Pro persona：拼接/测试/boot 调用/语言锁定/desktop 边界判定全链清除（快路径不再被 persona 边界阻断）；全仓符号零残留。
- **tl1967** recovery-forked 切模型慢（4-20s）：reanchor 语义调研 + 安全实施评估，v4-pro 快路径/recovery-fork 接受两枚对偶用例。

## 九、UI/交互件

- **tl1953 r2** 子代理回放开独立 tab（回归 tl1664 原验收，不再替换主 pane）+ 主区 replay 输入框（复用 SendSubagentMessage）+ 关闭还原主对话；60 新测试。
- **tl1932** 任务与子代理面板补主对话工具执行态行（工具名+耗时，空闲不占行）；43/0。
- **tl1971** 任务面板 tab 停留位记忆（项目级）+ 三键排序（编号/优先级/创建日期）；tl1907 存储体系同源。**tl1960** 左侧栏会话时间精简（最高单位+去「前」字）。
- **tl1965** pre-repair 多选按序合并（时间序串行/失败中止定位第 N 份/队列进度）；**tl1966** 版本面板表格对齐+行 hover 三区统一。
- **tl1974** 路径卡片 `%VAR%`/`~` 展开（展开后重跑安全门禁，越界/设备名/可执行仍拒）；**tl1975** composer 模型胶囊 provider 陈旧（pending 感知双权威解析）。

## 十、其他

- **tl1952** 子代理跨进程冷恢复续接（重启后从 transcript 找回 outputFile + metadata 校验 + 并发写防护）。
- **tl1979** 观测基建一期：internal/turntrace 五环节 span（trace_id=turn_id）+ 五埋点 + scripts/turn-trace.mjs（desktop.log→Chrome Trace JSON）+ turn-metrics 落盘 + OBSERVABILITY_LOG_SCHEMA.md；「只增不改」旧字段零变化。
- **tl1973** ll-memory-distill 记忆蒸馏整理技能内置化（go:embed + 门禁断言）。
- **tl1957** ranges 小折一期：尾部保护区（3 条+5K min）+ user 可折 + 摘要含尾+防双描述 + 阈值配置化收编 + veto 通道全链 + 组卡 5 控件。
- 随件：tl1652 manifest 重钉×2（1977 save.go import 漂移 / 1979 tabs.go 漂移+FlushCount 登记）；A×B `App.tsx` 冲突并集解（经 tl1953 薄适配函数合约接入）。

## 十一、装机验证提示（六步，详版见台账 §五）

1. tl1970+1928：主对话 running 期逐字流式；子代理卡片/面板/回放 tab 三面持续流式（父轮结束、切 tab 再回仍流）；steer 后同条消息只渲染一次。
2. tl1953：主区点开子代理 → 独立 tab；主对话不被替换；tab 内输入框可达该子代理（运行中+已结束两态）。
3. tl1984：流式全程贴底不回弹；上滚退出贴底仍交还控制权。
4. tl1976+1978+1982：普通会话 bash grep/ls 可用；`timeout=600000` 长命令不被 120s 杀；超时转后台有任务 ID 与完成通知。
5. tl1963+1967：切模型不再 4-20 秒卡顿（recovery-forked 会话实测）；v4-pro 不再有 persona 首段。
6. tl1979：跑一个回合后 `node scripts/turn-trace.mjs --turn <id> --log %APPDATA%\reasonix\logs\desktop --out trace.json` 生成 JSON → 拖入 ui.perfetto.dev 看瀑布图（30 秒人工环节）。
