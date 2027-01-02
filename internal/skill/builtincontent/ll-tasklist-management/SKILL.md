---
name: ll-tasklist-management
description: 用 tl.py 管理 Reasonix 任务与版本排期。用于立项查重、任务书回写、查进度、转状态、排包、同包返修与出包锁定。适用于没有内置 tasklist 工具的外部 agent。
---

# Reasonix 任务与版本排期

**tl 任务库是任务状态和版本排期的唯一权威来源（SSOT）。** `versions` 登记版本，`tasks.target_pack` 记录任务计划进入的包，留空表示未排期。原版本计划矩阵 Excel 已弃用，只读留档。旧交接中的填表、双写、从旧表回灌步骤均已失效。

本技能是速查。工作区的 `docs/reasonix/tasklist/README.md` 规定命令和验收口径，根 `AGENTS.md` 的 tasklist 节规定协作分工。有内置 tasklist 工具时优先使用其已支持的操作。外部 agent 和未覆盖的操作用下方入口。禁止裸 SQLite 或自编脚本直接写库。

## 先确认数据根

在 `global-workspace` 根目录打开 PowerShell。下文命令表均省略 `python $tl` 前缀。尖括号内的参数要替换为实际值。

```powershell
$tl = 'docs/reasonix/tasklist/scripts/tl.py'
python $tl doctor
python $tl version list
python $tl list --status pending in_progress --limit 20
```

- 默认目录应为工作区的 `.reasonix/tasklist/`，数据库是 `tasklist.db`。若与预期不符，先检查 `TL_DIR`、`TL_DB` 和命令行覆盖。勿从旧的 docs 数据目录推断实时状态。
- 其他项目或直接运行技能目录的 `tl.py` 时，先核实路径，再用 `python $tl --dir "<项目根>/.reasonix/tasklist" doctor`。自定义库名时同时传 `--dir` 和 `--db`，放在子命令前。单用 `--db` 或 `TL_DB` 不会切换 Excel 和 HTML 路径。目录存在时，SQLite 查询也可能创建空文件。
- 版本命令缺失时检查实际执行的脚本版本和数据根，报告无法核对。在现有工作区不要重跑 `version seed` 或 `migrate-target`。迁移命令不用于日常排期，即使预演也不要指向真实库。

## 查重、取号、写任务书

1. `search "<关键词>"` 查标题和正文，再用 `show <号>` 核对相关项。列表默认只显示 40 条，取全量用 `--limit 0`。没有 `get` 或 `sql` 子命令。
2. `add "<标题>" --prio P1 --domain "<领域>"` 先立项。领域和优先级 P0–P3 必填。只取 `created` 行的真实返回号，忽略后续相似任务提示中的编号。禁止预判号。
3. 用返回号写 UTF-8 原稿 `docs/reasonix/tasklist/任务书/tl<号>-body.md`。同号修订用 `-v2`、`-v3`，不覆盖原稿，不放临时目录。
4. `edit <号> --body-file "docs/reasonix/tasklist/任务书/tl<号>-body.md"` 回写正文。路径相对当前目录，长文和含反引号的正文优先使用文件。
5. `show <号>` 核对正文和状态，再运行 `doctor`。未排期的新立项或储备保持 pending，领取并实际开工才转 in_progress；直接排入在推进包的件须随即转 in_progress（见「版本排期」）。

任务书应能脱离原对话执行。写清五点，短任务可合并段落。

- **目标**　要解决什么，何时算完成。
- **输入与交付物**　依据、作用范围、产物位置及依赖。
- **Non-goals**　禁止改动的边界和需要人决定的事项。
- **验收**　步骤、判据和能抓住旧问题的反例。要求指定测试运行时，核对实际命中，不能只看退出码。
- **回报与交接**　提交、证据、未验证项和接手人。零命中交派单人核对范围，断言失败交开发者，权限不足交协调者。

## 版本排期

| 目的 | 命令 |
|---|---|
| 查看版本及状态 | `version list` |
| 查看某包全量任务 | `list --target <包号> --limit 0`，包号填数字 |
| 查看未排期待办 | `list --target none --status pending --limit 0`，去掉状态筛选可查全部未排期任务 |
| 登记新包 | `version add <包号>`，初始为 planned |
| 排入、改排或撤出 | `set <号> --target <包号>` 或 `set <号> --target clear`。只改排期时省略状态和备注。排期本身不拦 pending，排入未来包的储备件可保持 pending |
| 核对某包排期 | `check --target <包号>` 列该包 pending 件与状态分布，有则退出码 1；`--fix` 把列出的件批量转 in_progress |
| 已成功出包 | 核对实际范围后执行 `version lock <包号> --version <版本串> --date YYYY-MM-DD`，复查 released。该包仍有 pending 时拒绝锁定并列清单；确要带 pending 出包加 `--force`（变更日志记 force） |
| 同包返修重出 | 重出成功后执行 `version set <原包号> --version <新版本串> --date YYYY-MM-DD`，保留原包号、已发布状态与任务归属 |

已发布包禁止新排入、改走或清空目标。不要为消除差异擅自解锁。目标包表达计划。实际交付核对构建提交、release notes 和台账，装机验收查交验板与 tl。GC 跨端依赖在正文互引任务号。未指定目标包就留空，勿据优先级猜包号。

**在推进的包不得留 pending**（20270102 用户口径）：纳入即承诺本包交付，开工或候派转 in_progress，冻结转 blocked 并写明解锁条件。开发中随时跑 `check --target <包号>` 核对并转状态；出包锁定时该包仍有 pending 会被拒。

## 状态与备注

先用 `show <号>` 读取原记录。用 `set <号> <状态> --note "<证据>"` 写回，状态名用英文。**备注会覆盖对应字段，不会追加。** `partial` 写 leftover，`blocked` 写 block_reason，其余状态或只给 `--note` 时写 commit_ref。先保留仍需引用的 SHA、起算日、验证记录与分工。只给 `--note` 不改状态。

| 状态 | 何时使用 |
|---|---|
| pending / in_progress | 待做或储备 / 已经开工或打回返修 |
| done | 合入稳定分支后由 zcode 逐笔回写合入 SHA，待装机验收。接手开发不自动取得回写权，协调线不代标 |
| verified | 协调线装机验证通过后关闭。用户说「关闭」指 verified |
| watching | 装机后需真实场景观察。协调线记录起算日和复验点，可用 `set <号> watching --watch-days 14 --note "<保留原证据并写明起算日和复验点>"`。满两周无复发后由协调线核实并转 verified |
| partial / blocked | 部分完成并列出剩余工作 / 冻结或等待前置条件并注明解锁条件 |
| cancelled | 明确取消、不再做或被替代，写明依据 |

派工或报告前核对提交、工作树和稳定主线上的实际功能。任务状态、分支存在或回执均不能单独证明交付。装机发现问题打回 in_progress。多轮返修验收须复走原报障路径，偶发问题同路径连续三次通过。

`show <号>` 的 `rework` 行给出返修次数（口径=changelog 中 `done→in_progress` 与 `watching→in_progress` 的 status 流转数；唯一数据源是 changelog.tsv，任务表不另存计数）；`list` 与看板对返修 ≥2 次的件标 `🔁N`，低于 2 次不标。

## 核对与留痕

- 变更后用 `show`、`list --target` 或 `version list` 回读，运行 `doctor`。按需用 `log --num <号>` 查变更，用 `backup` 做滚动备份。
- 包交付进度看板（`docs/reasonix/report/任务实施报告/包N-进度看板-YYYYMMDD.json` + `.html`）：开发中随每波滚合与状态转换及时更新 JSON 元数据（lead/stages/checks/extra）并重跑 `python scripts/package_progress.py --pack <包号> --data <json> --out <html>`；**出包收尾在 `version lock` 前必须刷新一次**，看板件数与状态分布须与 `check --target <包号>` 输出一致。禁止手改 HTML（生成器产物）。
- 当前工作区的 tl 数据目录有独立 Git 仓。先核对待提交范围，只有本次变更时运行 `commit -m "<任务号与摘要>"`，再用 `doctor` 检查。该命令会提交数据仓中的待提交内容。若日志未受 Git 跟踪则退化为备份。不要强行跟踪数据库、SQL 或备份。任务书与产品代码分别提交。
- `export --no-xlsx` 只刷新 HTML，`export` 还生成任务视图 `tasklist.xlsx`。这份视图与已弃用的版本计划矩阵用途不同。确需导入人工修改的任务视图时，先用 `sync --dry-run` 审核会被覆盖的状态、优先级、领域和标题。禁止用 `sync` 维护排期。
- 误编号先核对引用再考虑 `edit <号> --renum <新号>`。一般取消用 cancelled，不要物理删任务。慎用 `restore`，恢复前须核对目标、备份和授权。

## 维护技能

产品仓 `internal/skill/builtincontent/ll-tasklist-management/` 是技能源码维护点。`SKILL.md`、`tl.py`、`_tl_lock.py` 一起交付。工作区 `docs/reasonix/tasklist/scripts/tl.py` 只负责转发，优先使用 `%APPDATA%/reasonix/skills/ll-tasklist-management/` 下的脚本，缺失时再查工作区产品仓副本。不要把业务实现复制到转发入口。

在产品仓运行 `python scripts/check-tasklist-skill.py` 验证内置功能。加 `--installed-dir "<本机技能目录>"` 可比对三份文件。用户已有副本可能保留旧内容，先比对差异再同步，保留本地定制。回归测试应显式指定待测脚本，防止只测到本机副本。

