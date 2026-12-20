---
name: ll-tasklist-management
description: tasklist（tl）操作速查——agent 无内置 tasklist 工具时用本技能操作任务库：子命令（add/set/show/list/search/doctor/commit）、状态语义 v2（pending→in_progress→done→verified，done=zcode 交付待验收、watching=被动观察项两周观察期、关闭=verified 取消=cancelled）、回写纪律与禁裸 sqlite、禁预写件号、判 done 真伪的查重三查、常见踩坑。当用户说"更新 tl / 回写任务状态 / 立项 / tl add / 查任务 / 关闭任务"或需要管理任务清单时使用。
---

# ll-tasklist-management（tasklist/tl 操作速查）

> 权威全文=`docs/reasonix/tasklist/README.md`（接口与状态语义）+ workspace `AGENTS.md`「tasklist（tl）」节（回写纪律）；本技能=agent 速查层，冲突时以 README 为准。
> 适用：宿主工具列表**没有**内置 tasklist 工具的会话；有内置工具时优先用工具。
>
> **技能自带脚本**（1746 双通道定稿：外部 agent 用技能中的脚本）：本技能目录随包内置 `tl.py` + `_tl_lock.py`——外部 agent（zcode/Codex 等）拿到技能即可直接运行，无需另装：`python <技能目录>/tl.py <子命令>`。数据路径自动定位 `<workspace>/.reasonix/tasklist`（1746 Q2 迁移后），跨机用 `TL_DIR`/`TL_DB` 或 `--dir/--db` 指定；写操作（add/del/set/edit/commit）全部走此脚本，与本机 tl.py 同源同语义。

## 1. 定位与路径

- **db=唯一权威源**（`<workspace>/.reasonix/tasklist/tasklist.db`，1746 Q2 迁移后；xlsx/changelog/备份同目录）；xlsx=给人编辑的视图（`tl sync` 会用 xlsx 覆写 status，跑前想清楚）；changelog=`changelog.tsv`（`tl log` 查，随数据目录脱离 git）。
- **回写一律走 `tl.py`**（自带 changelog+backup）；**禁裸 sqlite3 / 自写脚本直改 db**（20261028 漂移事件：1068 条状态被打回）。改完跑 `tl.py doctor` 自检。
- 仓内执行：`cd docs/reasonix/tasklist && python scripts/tl.py <cmd>`；或直接跑本技能目录自带的 `tl.py`（同一实现）。

## 2. 子命令速查（注意：没有 `get` 和 `sql`）

> **`--dir` / `--db` 是全局参数，放在子命令之前**：`python tl.py --db <path> add …`（写在 `add` 后面会报 unrecognized arguments，20261129 实锤）。`--db` 指向新路径时**首任务自动开库**（写路径 makedirs+最小 schema；读路径不建，未建库读=报错属预期）。**号段台账（`.claimed-ids.json`）与 `changelog.tsv` 随 db 所在目录（tl2190②③）**——`--db` 换库即独立号段，新库首件 num=1，不再接全局号段；doctor 占号 warn 只核对本库台账。
>
> **脚本三处同步纪律**（本技能带脚本后新增）：改 `tl.py` 必须同步三份——①workspace `docs/reasonix/tasklist/scripts/`（主用）②仓 `internal/skill/builtincontent/ll-tasklist-management/`（随包 embed）③本机 `%APPDATA%/reasonix/skills/ll-tasklist-management/`（物化副本）。只改①=技能副本滞后（20261130 实锤：exe 内嵌旧版缺懒创建）。

| 命令 | 用途 |
|---|---|
| `add "标题" --prio P1 --domain 领域 --body-file file.md` | 立项。**`--prio` 与 `--domain` 均必填**（缺省 argparse 直接拒绝——20261205 起强制，tl2045 空字段判例）；**prio 取值 P0-P3**（写数字 2 会被拒）；正文用 `--body-file`（tl2190① add 原生支持，>8KB 长文必用；短文本可用 `--body "…"`） |
| `set <num> <status> --note "…"` | 改状态+追加备注（status 必须英文枚举）；只给 `--note` 不给 status=只补备注 |
| `show <num>` | 看单条（**没有 `get` 子命令**） |
| `list --status pending` / `search 关键词` | 列表/搜索 |
| `stats` | 按状态/优先级/领域统计 |
| `edit <num> --title/--prio/--body-file` | 改正文字段 |
| `edit <num> --renum <new>` | 改号（tl2190⑧：撞已有号/预占号拒绝+changelog 留痕——误分配号用它收敛，不必删库重建） |
| `del <num>`（别名 `rm`） | 删任务（tl2190⑥）：默认软删（status→cancelled 行保留留痕）；`--hard` 物理删+changelog 留唯一痕（回收语义） |
| `log` | changelog 最近 40 条 |
| `export --no-xlsx` | 只出看板 html（tl2363：跳过 xlsx 逐格样式，大库秒级→亚秒级；任务面板「浏览器打开」自动刷新即走此通道） |
| `commit -m "…"` | 提交（1746 Q2 数据迁 .reasonix 后**降级为滚动备份**，追溯用 `tl log`；旧行为=提交 workspace 仓） |
| `doctor` | 自检 |

## 3. 状态语义 v2（全会话遵守）

`pending → in_progress → done → **verified**（最终态）`；旁路态 `watching`（观察中）/`partial`/`blocked`/`cancelled`

- **分层变更者（20261206 用户拍板）**：`done`=**开发交付态/待验收**（zcode 滚合回板时标，只动到 done）；`watching`=**被动观察项专用**（rx 从 done 分类转入，tl.py 原生 8 态）；`verified`=**仅 rx** 升级——普通件 done→verified（装机+初步验证），**观察项 done→watching→满两周观察期无复发→verified**；没做完不标 done（tl2014 G 批未开工被误标判例）。
- **done=做完非终态**；verified=验收通过（由用户验收升级）。
- **「关闭/关闭吧」= verified**（不是 cancelled！用户 20261006 纠偏）；**只有「取消/不做了」才 = cancelled**。
- **r2/r3 返修件（同域 ≥2 轮打回）升 verified 前必须复现用户原始报障路径一次**（复盘 S3：测试绿≠用户场景覆盖，1255「41/0 全绿用户实锤仍跳」判例）。
- blocked=冻结/候前置；cancelled=不需要/被取代（附决策依据）。

## 4. 立项顺序：先拿号，再写任务书（硬纪律，禁预判号）

**顺序原则**：`tl add` 拿号 → **用返回号写任务书文件（文件命名含在内）** → `edit --body-file` 回写。`tl add` **返回件号之前**，任何文档/note/commit/**任务书文件名**里不得写死该件号——用占位后回填（20261129 实锤：曾笔误 1856）。add 成功后拿到真实号再引用。

> 判例（20261216 gc线撞号事故）：先用预判号（tl2255/2256/2257）命名任务书文件、再 `tl add` 拿号，返回真号（tl2265/2266/2267）后没回头改文件名，预判号文件覆盖了同名旧任务书。**拿号在前、写书在后；文件名同禁预判号。**

## 5. 判 done 真伪：查重三查（派单/汇报前）

tl 状态可能失真（回板 DONE≠主线已含）。三查：
1. `git log --all --oneline --grep="tl<num>"` —— 有无 commit/merge；
2. `ls worktrees/*<num>*` —— wt 是否存在；
3. in_progress/pending 件：wt 内 dirty/ahead 判进度。

三查通过才认 done（20261129 实锤：11 件 pending 中 6 件实为已交付）。

## 6. 常见踩坑

- `--prio` 别名才是 `--priority` 不认（反向：参数名就是 `--prio`）。
- **`tl list` 恒显 `显示/总数 条`**（20261206 工具改进：截断时带「已截断——加 --limit N 看全量」提示）——默认 limit=40 仍会截断，但总数可见不再误判；普查要全量行仍加 `--limit 200`。
- status 参数必须英文（`done/verified/…`），中文显示名只在输出层。
- 长正文/含反引号：**必须 `--body-file`**（shell 会吞反引号）。
- 改完提示 `tl export 刷新视图` 属正常（xlsx 视图需手动刷新）。**看板 html 已自动刷新**（tl2363：add/set/edit/del/sync/clean-titles/restore 写操作成功后自动重绘看板，仅 html 不碰 xlsx；批量脚本用 `TL_NO_AUTO_BOARD=1` 关闭；`--db` 换库且看板不在本库目录时自动跳过不误刷）。
- 立项正文必含 **Non-goals 段**（DP-0019）。
- 两通道查重（DP-0020）：先 `search` 查 tl 是否已有同款，再决定补证据还是新立。

## 7. 典型流程

```bash
cd docs/reasonix/tasklist
# 立项（正文先写文件）
python scripts/tl.py add "标题" --prio P1 --domain UI与交互 --body "$(cat /tmp/body.md)"
# 回写
python scripts/tl.py set <num> done --note "已装机125,验证点=…"
python scripts/tl.py commit -m "回写 <num> done"
```

## 8. 外部 agent（zcode / Codex CLI 等）使用

- **同一套接口**：外部 agent 在同机工作区直接跑 `python docs/reasonix/tasklist/scripts/tl.py …`（路径以 `global-workspace` 根为基准），子命令/状态语义/禁裸 sqlite/禁预写件号全部同样适用——本技能即为「宿主未内置 tasklist 工具」的 agent（含 zcode）提供的参考。
- **分工惯例**：交付方（如 zcode）交付时可直接 `set done --note` 回写自己的件并 `commit`；**verified（验收）通常由验收方升级**——r2/r3 件升 verified 前仍须复现用户报障路径。
- **跨方一致**：回写后 `git status` 确认 db+changelog 已提交，避免单方未提交造成对方 pull 冲突；note 里注明证据（commit 号/装机版本），供对方三查验真。

## 9. 新项目开库（项目级任务库，tl2190④）

非 global-workspace 的新项目要独立任务库时（号段/日志随库独立，tl2190②③）：

```bash
# 1) 首个写操作自动开库（makedirs + 最小 schema；读路径不建库）
python <技能目录>/tl.py --db <项目根>/.reasonix/tasklist/tasklist.db \
  add "首件标题" --prio P1 --domain <领域> --body-file <任务书.md>
# 2) 确认：新库首件 num=1（不接全局号段）、doctor 日志行指向项目内
python <技能目录>/tl.py --db <项目根>/.reasonix/tasklist/tasklist.db doctor
python <技能目录>/tl.py --db <项目根>/.reasonix/tasklist/tasklist.db list
```

- `--db` 必须放在子命令**之前**（全局参数，见 §2 注意）。
- 号段台账（`.claimed-ids.json`）与 `changelog.tsv` 落在 db 同目录——多项目互不串台；doctor 占号 warn 只核对本库台账。
- 误分配号用 `edit <num> --renum <new>` 收敛（撞号拒绝）；不要的件用 `del <num>`（默认软删留痕）——无需删库重建（Harry_Potter 20261212 现场即此场景）。
- 项目库的 doctor git 行只报宿主仓状态并注明「与 tl 数据无关」（tl2190⑨），不会出现「未提交 => `tl commit`」误导关联；tl 数据安全用 `tl backup`。

