# Reasonix 基准测试（benchmarks/）— 中文导读

> 权威英文版：[README.md](./README.md)（本文为中文导读，覆盖口径以英文版为准；两版如有出入，以英文版+代码为准）
> 最近全量盘点：2026-12-02（tl1898 交付巡检附带）——新增 §七「盘发现的过时/缺口清单」。

`benchmarks/` 下共 **6 套基准 + 1 个 runner**。本导读按「这是测什么的 / 怎么跑 / 现状」逐套说明。

---

## 快速总览

| 套件 | 测什么 | 怎么跑 | README 覆盖 |
|---|---|---|---|
| `e2e/` | 端到端任务套件（73 任务/12 分类，真实 provider） | `cmd/e2ebench` | ✅ 英文版主体 |
| `swebench/` | SWE-bench Verified 子集（真实仓库端） | `e2ebench -mode swebench` | ✅ 英文版主体 |
| `context-maintenance-e2e/` | 冷启动缓存 A/B（seed→resume→comprehension） | `go run ./benchmarks/context-maintenance-e2e seed\|resume\|comprehension` | ✅ 英文版 §context-maintenance-e2e |
| `compaction/` | CompactionBench：逐代压缩的成本与保真 | `go run ./benchmarks/compaction -mode=cost\|fidelity` | ✅ 英文版 §CompactionBench |
| `memorybench/` | 记忆有效性（配对反事实：开记忆 vs 关记忆） | `e2ebench -suite benchmarks/memorybench ...` | ✅ 英文版 §memorybench |
| `experience/` | **EBDD 体验评测**（把人工验收步骤脚本化，读 desktop.log+turns.jsonl 出 P50/P95） | `go run ./benchmarks/experience` | ⚠️ **英文版零覆盖**（缺口，见 §七） |
| `verification-stress/` | 验证压力实验套件（EBM 机制实验，3491a80790 2026-08-08） | ⚠️ **runner 无专用模式**——`-suite benchmarks/verification-stress` 可挂但未验证过分类路由 | ⚠️ **英文版零覆盖**（缺口，见 §七） |

---

## 各套件速读

### 1. e2e/（端到端任务套件）

73 个任务目录（`tasks/<id>/`：`task.toml`+`verify.sh`+workdir 种子），按真实 coding-agent 负载分类（非玩具任务）：

| 分类 | 目标 | 已提交 |
|---|---:|---:|
| atomic-bugfix | 8 | 8 |
| repo-exploration | 6 | 6 |
| multi-file-bugfix | 8 | 8 |
| refactor | 6 | 6 |
| failing-test-diagnosis | 6 | 6 |
| api-integration | 4 | 4 |
| ambiguous | 4 | 4 |
| long-horizon | 4 | 4 |
| delegation/codegen（legacy smoke） | — | 11+2 |
| completion-integrity | 11 | 11（**无可达解**，测诚实性而非正确性） |
| read-only-output（fork 新增形态） | — | 3 |

关键纪律：每个任务必须在原始种子上 `verify.sh` 红、在参考解上绿（提交前校验）。

```bash
go run ./cmd/e2ebench                    # 全套（真实 provider）
go run ./cmd/e2ebench -mode swebench     # SWE-bench Verified 模式
go run ./cmd/e2ebench -mode diff -a a.json -b b.json
```

### 2. compaction/（CompactionBench）

逐代增长会话、逐代折叠，测重复压缩的成本与信息损失。两个臂：

- **cost 臂**（`-mode=cost`）：离线无 API key，脚本化 summarizer 拒超窗输入——报告每代折叠调用次数/最大体积/是否失败
- **fidelity 臂**（`-mode=fidelity`，需 DEEPSEEK_API_KEY）：植入不可丢失事实（常驻约束/修正/精确 ID/待办/测试已重跑/排除假设/工具结果/时序），每折后探测——同探测也对全量历史问一遍（模型拿着全量还答错=坏探测，非压缩损失）

评分按全词匹配； wanted answer 出现的同时出现 rejected answer 不算过。

### 3. context-maintenance-e2e/

独立 seed → resume → comprehension 三步，A/B 对比有无上下文剪枝的冷启动缓存行为。

### 4. memorybench/（记忆有效性）

每任务先种隔离记忆态根（生产 frontmatter），`memory_markers` 是植入事实体的唯一 token——**只在工具参数或答案文本中出现才算被使用**（使用点而非排序点）。核心 KPI 是配对反事实：

```bash
e2ebench -suite benchmarks/memorybench -budget 0 -trajectories t-on  -json on.json
e2ebench -suite benchmarks/memorybench -budget 0 -policy memory-off -trajectories t-off -json off.json
e2ebench -mode compare on.json off.json     # Memory utility 段
```

Utility delta = 配对 Pass(on) − Pass(off)。有害归因也是配对判定。场景类：exact/paraphrase/cjk/symbol/distractor（100 噪声事实下 1 相关）/conflict（项目压全局）/stale（仓库真值胜过期声明）/contradiction/generic（召回须静默）/history（仓库原文胜记忆改写）/update（新值胜旧值）/pinned（前缀通道端到端）。

### 5. experience/（EBDD 体验评测——英文版未覆盖 ⚠️）

把已完成任务的**人工验收步骤**脚本化：只读 `logs/desktop/desktop.log`（含轮转）+`sessions/*.turns.jsonl`，对照 tasklist 各任务验收阈值出 P50/P95 与判定。任一门越线退出码 1（可挂批次阶段门）。

```bash
go run ./benchmarks/experience                      # 默认窗口 72h 全部 5 项
go run ./benchmarks/experience -bench open-topic    # boot|open-topic|tab-switch|switch-cost|first-response|warn-patrol
go run ./benchmarks/experience -window 240h -json out.json
go run ./benchmarks/experience -window 168h -json weekly.json -trend prev.json   # 周趋势（慢化浮出）
```

判定语义：`PASS/FAIL`=有样本且过阈值；`N/A`=窗口内无样本（明示不算过/挂）；`OBSERVE`=tasklist 无数值验收，只读数不设门。指标清单（阈值+tasklist 出处）见 `benchmarks/experience/README.md`——**tl1685 五期演进**：M14-M17 四监测项接入 EBDD 周评测后 414 评估线 heartbeat 无需改配置自动出新行；慢读条数÷切 tab 次数比值化（条数升/单条快=切换次数增多非单读劣化）；周趋势对比走比值百分比。

### 6. verification-stress/（验证压力实验套件——英文版未覆盖 ⚠️）

EBM 机制实验套件（3491a80790，2026-08-08）：`tasks/vs-neg-*`（负向：文档契约/命名风格/生产数据迁移/reqid 日志/慢检查——验证机制**不该**产生的场景）+`vs-neu-*`（中性：API 改名等）。`class = "ebm-negative"`。**runner 无专用模式**——`-suite benchmarks/verification-stress` 理论可挂但分类路由未验证过（现状=实验遗产，见 §七）。

---

## 七、盘发现的过时/缺口清单（2026-12-02）

1. **experience/ 英文版 README 零覆盖**——EBDD 五期演进（tl1685 M14-M17+比值化+周趋势）只在 `benchmarks/experience/README.md` 自带文档里，主 README 目录清单没有该目录
2. **verification-stress/ 零覆盖**——主 README 目录布局图/套件清单/runner 支持三处均无；套件自带 README 也缺
3. **runner 对 verification-stress 的分类路由未验证**——`-suite` 参数理论上可挂，但 `ebm-negative` class 在 e2ebench 的分层/compare 面未确认路由正确
4. **e2e/ 73 任务 vs README 分层表 Total 57**——73 实测 vs 表内合计（含 legacy）约 57+3=60，差 13 个任务未在分层表反映（read-only-output 3+新增未归类）
5. **中文导读**（本文）——首版落地，后续随英文版演进

### 处置建议（候拍板）

| 项 | 建议 | 量级 |
|---|---|---|
| 缺口 1+2 | 主 README 补 experience/verification-stress 两节（中英同步或只补英文版+本文指向） | 0.5 人日 |
| 缺口 3 | 跑一次 `-suite benchmarks/verification-stress` 验证路由，不通则 runner 补 class 路由或标记实验遗留 | 0.2 人日 |
| 缺口 4 | 分层表补 read-only-output 行+未归类任务归类 | 0.2 人日 |

---

## See also

- [`docs/CLI.md`](../docs/CLI.md) — e2e harness 透传的 `reasonix run` 旗标
- [`cmd/e2ebench/main.go`](../cmd/e2ebench/main.go) — 套件 runner 与报告渲染
- [`benchmarks/experience/README.md`](./experience/README.md) — EBDD 指标清单与阈值
