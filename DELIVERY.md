# tl2420 交付回执：任务库「目标版本」字段+任务面板排期列落地

- 交付：2026-12-22 · rx线 实施代理 · 分支 **feat-tl2420-target-pack**（wt-tl2420，基线=main-v2-stable tip dbc8124916）
- 实施依据：`docs/reasonix/tasklist/任务书/tl2420-body-v2.md`（九项拍板定稿）+ tl2419 调研报告
- 段4 按拍板只出「待主会话改写文档清单」（§八），不改共享 AGENTS.md
- commit：
  - **9b92fd74d3** 段2 Go 读写通道：读侧 TasklistTaskRow.TargetPack/QueryFilters.TargetPack/ListTasklistVersions（旧库无列探测降级读不崩）、写侧 SaveRequest.TargetPack→tl.py set --target（released 拒改 tl.py 权威兜底+Go 形态白名单先拒）、hash 纳入 targetPack（护栏2 覆盖排期）；破坏即红测试 6 项；repolint -update 同笔登记；bridge-signatures main 253→255 同笔（TasklistVersion/VersionsResult）
  - **61369b4c66** 段3 前端：目标版本列/行内下拉/筛选/详情弹窗全链（bridge 四接口可选+TasklistVersion(s)+AppBindings.ListTasklistVersions；Panel colSpan 8→9+cellMenu target 分支 released 置灰+versions 降级；Modal 六字段+快捷态迁保排期；filterMemory 增 number 字段通道=7 字段口径；export 8→9 列；三语 9 键）；tl2420 前端测试 13 断言；11 处 harness 注入+tl1746 双桩；bundle 棘轮同笔自抬 ×2（deferred 935.3→936.7 / zh locale 146.8→147.8，兑现包167 预抬嘱托）
  - **02c2b0e34b** 本回执
  - **fec386457f** bundle 棘轮自抬脚本本体（补笔：抬线数值落 check-bundle-budget.mjs，注释含实测值与依据）

段1（tl.py 技能）在 `%APPDATA%\reasonix\skills\ll-tasklist-management\tl.py`（技能目录，不进 wt）；迁移测试 `docs/reasonix/tasklist/scripts/test_tl2420_target_pack.py`（workspace 仓，未 commit，留主会话处置）。分支共 5 笔（含本回执与补笔），工作树干净。

## 一、四段完成度

- **段1 tl 库与迁移：100%**。`_MIN_SCHEMA` 增 versions 表+target_pack 列（新库一步到位）；`conn(write=True)` 幂等升级 `_ensure_target_schema`（旧库首次写命令自动加列；读路径 `_has_target_pack` 探测降级）；`tl migrate-target --from-xlsx --packs [--apply]`；`tl set <号> --target <pack>|clear`（released 双向锁）；`tl list --target <pack>|none`；`tl version list|seed|lock|set|add`；doctor 增 target 引用完整性；`_export_xlsx` 总表/待办加只读「目标版本」列（SYNC_COLS 白名单不变，代码级零触碰）。
- **段2 Go 通道：100%**。读：Row.TargetPack/Filters.TargetPack（0=不过滤/-1=未排期/>0=包号；旧库无列：包号筛选恒空集、未排期=全量）/ListTasklistVersions（旧库 HasTable=false 空数组）。写：tasklistTargetDiff（负值/形态白名单拒）→tlpyTargetArgv（target-only `set --target=<v>`）；tasklistContentHash 含 targetPack。
- **段3 前端：100%**（见 commit 61369b4c66 描述）。
- **段4**：只出清单（§八）。

## 二、迁移前后对账读数

- 前置：滚动备份 5 份确认 + 显式快照 `.reasonix/tasklist/tasklist.db.pre-tl2420-20261222-213551`（11,104,256 B）。
- dry-run：包167「矩阵 22 件 → 将写 22」；包168「矩阵 7 件 → 将写 6、重复指针跳过 1[2413]」（20261221 拍板 2413 归 167）。
- apply：versions seed 22 行 + target_pack 回填 **28 件**（167=22、168=6）。
- 逐件集合对账：矩阵包167 主号集 [2256,2314,2368,2369,2370,2401,2402,2403,2405,2406,2407,2408,2409,2410,2411,2412,2413,2414,2415,2416,2417,2418] 与 `tl list --target 167` **集合相等=True**；168 去指针 [2359,2360,2361,2362,2421,2423] 相等=True；未排期池零误收。
- versions：22 行；唯一 planned=168；167=released（1.38.3-20261222-2020/2026-12-22，矩阵实况「已出包候装机」）；165=void（1031 作废）。

## 三、验收 7 条逐条读数（任务书 §三）

1. **迁移零丢失** ✅：见上节（22/6 集合全等；`--target none` 零误收）。
2. **versions** ✅：seed 22 行逐行对齐矩阵总览；`tl version lock 167` 幂等 no-op；`tl set 2401 --target 168` 被拒（来源包 released 拒改走）+ `tl set 2422 --target 167` 被拒（目标包 released 拒新排），提示均含解锁出路（`tl version set <包> --status planned`）。
3. **面板** ✅：前端 13 断言全绿（列/下拉/筛选/落库/旧库 nil 形态）；写落面板打开的库=tl2401 口径（target 步与 status 步同一 runStep(tlEnv)，TL_DIR/TL_DB 同源注入）；旧库全链读不崩（Go R2+前端 R8+既有全族在旧形态 fixture 全绿）。
4. **sync 白名单** ✅：技能测试 T11（xlsx 目标版本列手改脏值 777→sync dry-run 零差异）+T11b（167 归属未污染）；生产库 sync dry-run 差异全为 title（export clean_title 既有差异，与本件无关）。
5. **回归门** ✅：`tl doctor` 通过（target_pack 引用完整 28 件）；tl 子命令冒烟全跑；repolint 严格模式 exit 0；tsc 本件引入 0 条；vite build 过+bundle 门 RC=0；三语互等（zh Record<DictKey> 编译期门）；wails regen+check-bridge-signatures（main 255）/check-bridge-json-tags（99 接口）/check-app-method-ratchet 全过；Go Tasklist 全族 ok 8.4s。
6. **破坏即红** ✅：缺包拒（技能 T4+生产库读数）；released 双向锁拒（T5/T5c/T5d）；Go 形态白名单零 spawn（负值/溢出拒且 stub 零调用）+stale hash 外部改库拒（真实 sqlite 改 fixture 构造冲突）。
7. **tl.py 技能测试** ✅：test_tl2420_target_pack.py **16 PASS/0 FAIL**（含双向锁 T5c/T5d）；tl2363 回归 **30 PASS/0 FAIL**；tl2190/tl2269 测试与本件无改动面交集（未跑）。

## 四、与实施书的偏差（以代码实况为准）

1. **双向锁**：验收2 字面只测「lock 167 后 167 件改 168 被拒」（目标包方向）；实现中发现只锁该方向会漏「从 released 包改走/清空」——已补双向拒并补测（T5c/T5d）。生产库验收期间一次误改 2401 已走「解锁→改回→重锁」正道回滚，changelog 全程留痕；由此沉淀勘误区路径（§八表后提示）。
2. **wire 可选形态**：三接口 targetPack 用 TS 可选（filters 全可选同款 wire 先例；Go→TS 恒发无 omitempty，TS 构造面缺省=0=未排期）——json-tags 门 99 接口一致过；11 处既有 harness 语义兼容（缺省读数=未排期）。
3. **migrate-target 回填不受 released 拒改限制**：迁移=初始化历史事实（167 已出包仍回填 22 件）；常规改排走 set --target（双向锁所在）。命令头注释写明。
4. **xlsx「目标版本」列**：落实为「导出含只读展示列+SYNC_COLS 不变」（总表/待办 10→11 列）。
5. **tl.py edit 不加 --target**：实施书段1 只点名 set；Go 走 set --target。

## 五、遗留项（非阻塞，候拍板报数）

1. **预存 tsc 诊断 29 条**（纪律 10 报数）：tl2370-progress-card.test.tsx 21 条（WireEvent↔Action）+tl2413 族 8 条——两文件本件零触碰（git status 干净），属基线红，归属非本件。
2. **desktop 全量 go test 并发 flaky**：TestEnsureBlankTabStartsProjectRuntimeWithCurrentWorkspaceContext 全量 120s 超时挂（栈在 TestMain→environment.RunProbes），单跑本 wt 与干净 wt-tl2423 均过（5.1s/4.5s）；与本件机制无交集，候查不阻塞。
3. **tl.py 三副本**：技能副本（权威）已改；仓 builtincontent 副本本就落后（Dec 6），按既有惯例未动，待主会话定同步批次。
4. **出包链自动化二期**：lock 人工命令已就绪；进出包脚本自动 lock+claims 对账=拍板 non-goal。
5. 迁移后已 `tl export` 刷新 xlsx/html 视图（2359 行含目标版本列）。
6. 2056/1308 阵亡自报：无（全程存活；残盘=wt 3 笔 commit+技能目录 tl.py+workspace 测试文件）。

## 六、待主会话改写清单（段4）

| # | 文档 | 改写内容 |
|---|---|---|
| 1 | workspace 根 `AGENTS.md` 纪律 8 ⑥ | 「版本计划矩阵该包行同步」→「出包收尾跑 `tl version lock <包> --version <串> --date <日>` 锁包+核对 `tl list --target <包>` vs notes claims（半自动：共用支/无支件人工）」；同包返修重出=`tl version set <包> --version <新>` |
| 2 | `docs/reasonix/handoff/AGENTS.md` 版本计划矩阵节 | 整节改写：矩阵冻结（20261222 只读归档）；排期查 `tl list --target`/面板目标版本列；新增包=`tl version add <pack>`；禁再编辑 xlsx |
| 3 | `docs/reasonix/tasklist/README.md` | 新增目标版本节：字段语义（NULL=未排期/planned 可排/released 锁定）、set --target/list --target/version 子命令、migrate-target、sync 只读列 |
| 4 | `docs/AGENTS.md` / `docs/README.md` | 矩阵指针语句改「排期=tl 任务库 target_pack（面板列/tl list --target）」 |
| 5 | `docs/reasonix/统一术语表.md` | 新词条「目标版本（target_pack）/版本登记表（versions）」+矩阵词条标冻结 |
| 6 | `docs/reasonix/项目历史决策.md` | tl2419 九项拍板+tl2420 落地与双向锁增补记录 |
| 7 | `scripts/update_index.py:184` | INDEX 矩阵链接改排期查询说明 |
| 8 | zcode 记忆 `version-content-matrix-maintenance` | 改写/归档：「计划表=tl target_pack 禁新建 md/xlsx」新口径+双向锁纪律 |
| 9 | 矩阵 xlsx 冻结动作本体 | 改冻结名/移 archive + 头部加「已冻结 20261222，SSOT=tl 任务库 target_pack」注记（迁移读数基线已留 `tmp/logs/tl2420-matrix-read.txt`） |
| 10 | `docs/collab/zcode/` 派单惯例句 | from-main.md 新块起：派单登记改 `tl edit <号> --target <包>`（面板/CLI），不再登矩阵 |

**勘误区路径（建议随 §六 文档写入）**：已出包件确需返修改排 = `tl version set <包> --status planned --note <理由>` 解锁 → `tl set <号> --target <新包>` → `tl version lock <包>` 重锁（changelog 全程留痕）。

## 七、验收复现入口

- 技能测试：`cd docs/reasonix/tasklist/scripts && python test_tl2420_target_pack.py`（16 PASS）
- Go：`cd github-repo/worktrees/wt-tl2420/desktop && go test . -run 'Tasklist|TlpyTarget'`
- 前端：`cd github-repo/worktrees/wt-tl2420/desktop/frontend && node scripts/tsx-test.mjs src/__tests__/tl2420-target-version.test.tsx`（13 PASS）
- 生产库：`tl list --target 167`（22）/`tl list --target 168`（6）/`tl version list`（22 行）/`tl doctor`
