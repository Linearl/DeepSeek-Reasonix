# FORK v1.38.3-20261203-0219 Release Notes（内部包）

- <!-- claims: feat-tl1938,feat-tl1898r2,feat-tl1934,feat-tl1931,feat-tl1944,feat-tl1940,feat-tl1939,feat-tl1918,feat-tl1947,feat-tl1928-live3,feat-tl1941,feat-tl1943,feat-tl1945,feat-tl1937 -->

> 基线：包134（v1.38.3-20261202-1620，构建点 c36abf9aae）｜本包 14 支 claims 全部滚合推讫（2026-12-02 夜～12-03 凌晨连续作战，主线 c36abf9aae → d0a4ec1a7d 共 14 个 merge）
> 执行线：zcode 开发线主会话协调 + 14 支子代理交付；tl 全部回写 done。

## claims 一览（14 支）

| 支 | merge | 内容 |
|---|---|---|
| feat-tl1938 | 569a56a357 | **重启后投影 hash 失配四步链修复**：根因修正=Go `encoding/json` 对非法 UTF-8 编码不对称（Windows bash GBK 字节 marshal 6 字节转义/unmarshal 3 字节落盘，tl1459F2 同源漏覆盖指纹面）；修复=算前 `NormalizeDigestInput` 规范化+存量 sidecar 消费侧密码学迁移（双 128 位 SHA-256 等价证明，零 rebuild/fallback，tl1203 fail-closed 保持）+Diet 超窗判定三值打点；7 态矩阵全绿 |
| feat-tl1898r2 | 750176f30b | **解释弹层鼠标形态拖拽返修**（rx 打回）：根因=220ms 长按定时器被 >6px 位移守卫静默杀拖拽会话（鼠标用户直觉即拖，touch-action 只管触摸/笔）；修复=区域+形态分治（非正文区 4px 即激活/正文区保文本选择/触摸零退化，复用 resizeDrag 模式）；真实鼠标事件 bench 8/8+触摸 9/9 |
| feat-tl1934 | 482c8a7a34 | **tl1899 压缩留痕日志增强**：17 条放弃路径（P0-P17）+切割安装全带归因 slog（锚点/原因码/结构化读数）；双守门=运行时 23 场景硬断言+AST 静态禁 Debug；消灭安静放弃（用户定调：不切与切错同级） |
| feat-tl1931 | fe3d32fd77 | **停止链路三档兜底**（P1）：①送达失败 10s RPC 竞争+warn toast（复用 showToast，不再静默吞）②停止超时 46s 本地包络自动升 force+升级 Notice 三语③宿主工具挂起 5m watchdog+取消后 15s/60s 兜底隔离（复用 stragglers 账本）；21 文件零新 UI 入口 |
| feat-tl1944 | e89d6a3527 | **desktop 慢测性能预算治理**：known-failures 因慢放行 7 条登记（治本前后口径分列）+Top-18 P50/P95 基线（cv 中位 0.07）+可复跑采集脚本（discover/collect/check+self-test）；先不阻断，趋势告警+分片设计候拍板；治本实证 rebuild 链 6-16× 收敛 |
| feat-tl1940 | d4c529b976 | **emitGoalNotice 打点**：9 调用点全带 code+cause+status 归因 slog（7 处新锚+2 处 stop_review 扩展）；AST 守门+合成破坏即红；零行为变更 wire 契约钉 |
| feat-tl1939 | 9be91bff9d | **滚底回弹打点**：滚动路径 5 类事件+回弹自动检测 5 态（winner 竞争归因+500ms 冷却时序链落 desktop.log）；7 嫌疑点 file:line 清单；零行为变更 |
| feat-tl1918 | 608ee688d2 | **pre-repair 合并双形态修复**（P1）：①良性 normalizedDirty 放行 graft（复用 tl1674c 读道模式）②Diet 产物 content continuity 等价证明道（strip_images shortSHA8 密码学证明+fold 续接）；48 副本实测 graft 0/48→48/48 读通（20 可接回）、splice 19/48→32/48；新16 三副本 3/3 全通；安全对偶（tl1203/tl1315/tl1831c/tl1938 共存）全绿，无锚无重合 16 副本保持 fail-closed |
| feat-tl1947 | 657b29ca0f | **技能调用渲染两缺口**：①submit===display 短路路径恢复 InvocationBadge（防误判负向用例齐）②run_skill 专属 SkillActivationRow（6 级技能名提取+四态不可展开+工具流分组打断）；task/explore 卡零回归 |
| feat-tl1928-live3 | 80ae9193b0 | **子代理流式三处接线返修**（rx 打回）：0 号根因=SUBAGENT_PROGRESS_TOOLS 漏 5 类工具+applySubagentProgress 丢 wire 事件；修复=tab 级内存态 subagentLiveProgress 双索引+9 类全覆盖；三处（对话流 ToolCard 含折叠区/右侧任务面板 ListSubagentsByParent 接 live/输入框胶囊含首快照前可点）逐段流式+实时 tps；63 断言+924 回归+与 tl1947/tl1931 共存套件绿 |
| feat-tl1941 | 3ea4f44540 | **desktop 裸文件三层收拢**：B 组烟测 JS 归位 desktop/cmd/ 域（git mv+7 引用更新+破坏即红）；A 组 4 项 189.66MiB 移 `_recycle-20261202/tl1941A/`（候确认真删）；C 组 tl1942 分包评估蓝图（1236 文件/五耦合瓶颈/三梯队） |
| feat-tl1943 | 4fe16d0e19 | **TS 结构债首批 3 条**：toolGroupKind 纯判定下沉 lib（真解除）+2 死条目指纹收缩；architecture-baseline 15→12；备案：type-only 3 条候门禁补规则、desktopLayoutStyle 2 条基线外违规候修/登记 |
| feat-tl1945 | 4bba67d1de | **govulncheck 分级阻断**：CRITICAL/HIGH/UNKNOWN fail-closed 阻断+MEDIUM/LOW 提示；例外清单带 reason/source/到期（90 天上限，到期自动回阻断）；存量唯一漏洞 GO-2026-6278（MEDIUM 6.9）走 WARN，清单零无理由豁免起步；ci-workflow 测试钉 continue-on-error 禁回退 |
| feat-tl1937 | d0a4ec1a7d | **监控页 HeapInuseMB 呈现**（tl1926 保留项）：设置→运行可观测 WS+HeapInuse 同轴双曲线（自动升 MB/GB；缺失/断流/非 Windows 全降级诚实态）+资源面板「堆在用」格+HeapInuseBytes 桥接；133 断言；locale 棘轮 141.5/143.7 |

## 📊 门禁与测试读数（构建门为准，本节为合入时读数汇总）

- 14 支滚合全部 rebase 后复验/共存回归绿；tsc 生产 0 诊断（各件触碰文件基线外 0 新增）
- bundle 棘轮终版：initial JS gzip 715.6/716.5、largest 423.9/424.8、raw 3512.3/3513.0、largestRaw 1544.7/1551.2、zh 140.5/141.5、zh-TW 142.7/143.7（tl1928r r2+tl1937 locale 两轮校准）
- integrity 868 锚（tl1937 随件 3 新锚）；⚠️ 预计构建门拦截项：#9521 ToolCard TPS chip 锚漂移（tl1928r）+reachability-freeze useSessionControlCommands +2 行（tl1931）+bridge-json-tags SessionHealthReportView 2 字段（tl1938）——候随件换代，构建轮处理
- locale 余量提示：zh 0.96/zh-TW 0.99 KiB（下批三语键批次留意贴线）

## 🔍 装机验收提示

1. **tl1928r（rx 复验路径）**：对话流 task 工具卡/右侧「任务与子代理」面板/输入框入口三处，跑一个长输出子代理（≥1500 字），三处均应逐段流式+实时 ~N tok/s
2. **tl1898r2（用户报障路径）**：解释弹层空白处鼠标按下直接拖动（无需等待）应跟手；正文区拖选文本不受影响
3. **tl1918**：pre-repair 副本批量合并 dry-run 应大幅放行（此前 0/47）
4. **tl1937**：设置→实验功能→运行可观测 应见 WS+Go 堆双曲线；资源管理器应见「堆在用」格
5. **tl1938（重要）**：重启后不再回退全量投影（缓存保持）；存量旧会话首次加载自动迁移（一次性，零重建）
6. **tl1931**：停止一个远端/挂起会话应见明确反馈而非静默
