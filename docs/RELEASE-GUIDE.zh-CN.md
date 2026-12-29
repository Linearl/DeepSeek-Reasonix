# Reasonix Fork 发版指南（RELEASING.zh-CN）

> **SSOT（20261208 用户定）**：本文=发版流程唯一权威操作文档。**引用关系**：ll-iteration-dev 模板 §5.7.1 = **内容同步副本**（同步一版即可、允许滞后，分歧以本文为准——真实在用流程权威在本文，技能/模板是参考）；ll-fork-guide §5 / workspace AGENTS.md / 快捷指令 = **只留指针**引用本文。
> 2026-11-19 发版实战沉淀（desktop-v1.38.3-20261119-2016 全链走通）+ 20261208 按用户快捷指令流程整合（装机硬门/技能双写/embed 差集/GITHUB_TOKEN 等增量）。
> 配套：`release-notes/WRITING-GUIDE.md`（notes 写作规范）· 技能 `ll-fork-guide` §5（速查层）。
> 适用：正式 GitHub Release 发版（含本地出包装机）。过程包（内部验证）只做「构建+台账+changelog」，跳过 tag/CI/公告。

---

## 一、子任务清单（按序执行）

### 阶段 0 · 前置硬门与盘点
0. **装机验收硬门（缺一不可）**：目标包已装机验收通过——硬门四步=**出包 → 装机验收（实测本版主件，操作卡形式）→ 无问题才 release；有问题先返修 → 再验收 → 才 release**。「编队齐/出包完成」≠ 可以 release。**三条纪律**：版本号不自增（复用 `1.38.3` + 时间戳包名）；出包只在用户明确要求时做；不自动合并主线（落地保留分支，合并由用户指定会话执行）。
1. **确认基线**：`gh release list -R Linearl/DeepSeek-Reasonix --limit 3` 取**上一个发布的版本**（发版级 notes 的增量基线，不是上一时间戳包！）。
2. **盘点本版内容**：tl 未完成/本段 done 清单 + `git log <基线tag>..HEAD --oneline`，确定主线大特性（2~4 条）与「其他改进」条目。
3. **出包快照纪律**：要带的代码必须**先合入主线再启动构建**（build 启动后的 commit 不进本包，见 ll-fork-guide §8）。
4. **技能双写同步**：本期新增纪律（AGENTS/复盘拍板）同步进技能两版——仓 `internal/skill/builtincontent/ll-fork-guide/` 与本机 `skills/ll-fork-guide/` 双写（**内容应 diff=0**）。
5. **内置技能差集检查**：仓 `embed.go` 的 `go:embed` 清单 vs 本机 `skills/` 的 `ll-*` 目录——列差集、判「所需」、需内置的补 embed+测试（先例：tl2082 ll-cdp 整目录内置）。
   - 任务技能在产品仓跑 `python scripts/check-tasklist-skill.py`，用临时库核对排期与锁定。涉及旧库迁移时加 `--migration`（需 openpyxl）。全新安装和用户文件保护用 `go test -count=1 ./internal/skill/builtincontent` 验证。
   - Windows 发布机加 `--installed-dir "$env:APPDATA/reasonix/skills/ll-tasklist-management"` 比对说明、脚本与锁模块。自定义安装目录按实际路径填写。发现差异先区分定制与漏同步，禁止自动覆盖。安装器仅向空目录写入完整技能。

### 阶段 1 · 材料四件套（构建前完成）
6. **发版级 notes**：`release-notes/FORK-v<版本>.md`（文件名=包版本，精确到分钟）。七段结构：头部引用块（必含 `FORK-vs-upstream.md` 链接）/概览/主线特性（用户视角：效果→入口→原理 1~2 句）/其他改进/升级提醒（5 必含项）/安装。写法细则见 WRITING-GUIDE §4-5。**写完必查：有无夸大虚构和遗漏**（数字口径=用户操作起点终点；未完成项如实标注不虚构）。
7. **差异台账**：`release-notes/FORK-vs-upstream.md` **顶部追加本版表**（改动|来源|上游吸收状态）。⚠️ `release-fork.yml` 会 grep 本文件，**缺本版表=workflow 直接失败**。上一版漏记的在此补注并入。
8. **准备文档站更新日志**。在 `docs-site/changelog/<YYYY-MM>.md` 的 `## YYYY-MM-DD` 下记录每个包。同日不另开一节。待发布版本先保留 `vtag-internal`，另备升级摘要。原清单的“三处同步”现指核对生成的日、月和总览数字，手填汇总会阻断构建。执行 `npm --prefix docs-site test`。正式版标记留到第 19 步。
9. **README**：告示类内容按需增删（原则：问题修复了就把告示**直接删掉**，不改「已修复」版长期挂着——用户 20261119 定）；「独有改进一览」表维护口径见 workspace AGENTS.md 第 8 条④。

### 阶段 2 · 构建与装机
10. **构建**（构建前门：`TestDesktopRenderTableCoversEveryKey` 必须红则不许构建；agent 内必须注入 PATH，两个都踩过）：
    ```bash
    export PATH="$HOME/go/bin:/c/Program Files/Go/bin:/c/Program Files/nodejs:$HOME/AppData/Local/reasonix-nsis/nsis-3.12/Bin:$PATH"
    bash scripts/desktop-build.sh windows/amd64 <版本>
    ```
    - 缺 `~/go/bin` → `wails: command not found` EXIT=127；
    - 缺 reasonix-nsis → `makensis not found`（NSIS 不在 Program Files，专用副本在 `AppData/Local/reasonix-nsis/nsis-3.12/Bin`）。
11. **构建后验证**：`staging/version.txt` == 新版本号；「本轮结果」无红旗行（`no versioned InstallRoot found`=staging 未铺）。
12. **装机**：`restart_update` → `set_target "staging"` → `execute`（排队到回合边界）→ 重启后三证（list_versions active / current.json / versions 目录 mtime）+ 近 2h 日志零 FATAL。

### 阶段 3 · 推送与 CI 发布
13. **commit + push**：显式路径 add（禁 `git add -A`）；push 报 443 失败带 `-c http.proxy=http://127.0.0.1:40808`。
14. **推 tag**（独立步）：`git tag desktop-v<版本> && git push origin desktop-v<版本>`。
15. **触发 CI**：**先 `unset GITHUB_TOKEN`**（环境变量会覆盖 keyring token 致 403）→ `gh workflow run "Release fork desktop" -R Linearl/DeepSeek-Reasonix -f tag=desktop-v<版本>`（workflow_dispatch 多平台构建；不带 `-R` 会解析到上游 esengine）→ `gh run list --workflow release-fork.yml` 盯到 success。

### 阶段 4 · 公告与收尾（四件）
16. **discussion 公告**：更新 fork 仓库 `discussion #95`（稳定性/发版公告位）为已修复+新版本（参照 #57 格式：一句话亮点+链接 notes/issue）。
17. **issue 状态更新**：本版修复对应的 issue 评论进展并按需关闭/改状态；公告类 issue 创建后自行 `gh issue edit <N> --add-pin`。
18. **出包台账**：`docs/reasonix/handoff/fork开发-出包台账-<日期>.md` 追加本包条目（版本/基线/三证/内容清单）。
19. **双 workflow 终态核验**。确认 `Release fork desktop` 成功、正式版本和资产公开后，在原月页保留版本前缀，仅将徽章换成 `<span class="vtag vtag-release">正式 Release</span>`，下一段单行写 `> **升级看点** 相对上个正式版的用户可见变化`。按[文档站说明](../docs-site/README.md#更新日志)对照 GitHub。通过后更新核对日期，跑站点测试并推送文档，确认 `Deploy docs site` 成功并回读线上更新日志。arm runner 卡 15 分钟按踩坑 #14 处置。

---

## 二、注意事项（踩坑集，新增坑随手补这里）

| # | 坑 | 处置 |
|---|---|---|
| 1 | 发版级 notes 基线写成上一时间戳包 → 大特性全漏 | 基线=**上一个发布的版本**（WRITING-GUIDE §1，2026-09-21 实锤） |
| 2 | FORK-vs-upstream.md 忘加本版表 → release-fork workflow **直接失败** | 阶段 1 第 7 步必做，构建前自查 grep 到本版号 |
| 3 | notes 文件名与包版本不一致（分钟级）→ workflow 精确名找不到，剥时间戳回退仍找不到则报错退出 | 文件名=`FORK-v1.38.3-YYYYMMDD-HHMM.md`，与 `desktop-build.sh` 传参**逐字一致** |
| 4 | 构建 `wails: command not found`（EXIT=127） | PATH 注入 `~/go/bin` |
| 5 | 构建 `makensis not found`（EXIT=1） | PATH 注入 `AppData/Local/reasonix-nsis/nsis-3.12/Bin`（本机 NSIS 不在 Program Files） |
| 6 | build 启动后才滚合的 commit 不进本包 | 先合完再构建；build 后滚的登记「待下包」 |
| 7 | changelog 汇总或状态不一致 | 只改月页原条目，运行站点测试。发行后对照 GitHub 公开标签和下载资产 |
| 8 | gh 命令解析到上游仓库（esengine） | 带 `-R Linearl/DeepSeek-Reasonix` 或在 fork 仓库目录内跑 |
| 9 | git push 443 端口失败 | `-c http.proxy=http://127.0.0.1:40808`（gh API 通而 git 不通时同用） |
| 10 | 上游已于 2026-11-12 停止维护 | 不再向上游提 issue/PR 对照；动向巡检=`git fetch upstream` + `git log upstream/studio` |
| 11 | README 告示长期挂着 | 问题修复即**整段删除**，不换「已修复」版续挂 |
| 12 | locale 文案改动 | 必跑 `pnpm build` 过 bundle 棘轮（gzip 与 vite 报值口径不一致） |
| 13 | 测试断言绑死文案 | 改 locale 文案先 `git grep` 旧文案全仓（含 __tests__ 断言与注释）一起改 |
| 14 | CI 的 `macos-15`(arm64) runner 排队 15 分钟拿不到被 GitHub 自动取消（两次复现；`macos-15-intel` 正常）→ publish skipped | 先把 matrix 两 arm darwin job 临时注掉/`if: false` rerun 出 Release（fork 用户基本 Windows），arm 资产后补或永久放弃 |
| 15 | `gh workflow run` 报 403 Resource not accessible | 环境变量 `GITHUB_TOKEN` 覆盖了 keyring 里的 token——**先 `unset GITHUB_TOKEN`**（20261208 快捷指令沉淀） |

## 三、快速对照（TL;DR）

```
装机验收硬门 → 盘点基线 + 技能双写 diff=0 + embed 差集
  → notes（写完查虚构）+ vs-upstream表 + changelog 月页与站点测试 + README
  → desktop-build.sh（PATH 注入 wails+NSIS）→ staging 校验 → 装机三证
  → push（40808代理）→ tag desktop-v<版本> → unset GITHUB_TOKEN → gh workflow run（-R）
  → discussion #95 / issue 公告 / 出包台账 / 双 workflow success 核验
```

## 四、内部过程包出包链与合并点门禁（tl2198，20261212）

过程包（内部验证）走 `scripts/build-local-installer.sh`（非阶段 2 的 desktop-build.sh），
门序与操作如下（判例=包148/149/150 三包 21 轮复盘，见 tl2194 调研报告）：

1. **[0/3] preflight（秒级四件套，tl2198 A1）**：分支=main-v2-stable（E1b，1458 判例）；
   工作树干净（未提交 WIP 会被静默打进包，pkg148-r1 判例；白名单=dist/.gitkeep 受控翻动，
   untracked 只警告）；notes 在本 checkout（pkg149-wtf 判例）且是最新**日期形**包 notes
   （沿用上一包命令模板判例 pkg149-I2）。显式越线旗标：`--allow-dirty` / `--allow-stale-notes`。
2. **fork-integrity（tl1819）** → **ancestry（tl1760；tl2385 起**默认启用**，opt-in 改 fail-closed——包164/165 首发漏传参数=门未启用的判例）**：
   notes 未传 `--verify-notes` 时自动采用 `release-notes/FORK-<版本>.md`（该文件也缺失即 FATAL；
   notes 是出包必备件=AGENTS.md 纪律 8）；`--verify-baseline` 缺省即 FATAL。上一包构建点取法=
   上一包 notes 入库提交 `git log -1 --format=%H -- release-notes/FORK-<上一版>.md`，
   或传 `--verify-baseline auto` 自动推导（排除本包 notes 后最新的日期形包 notes 入库提交；
   推导不到=FATAL）；显式越线=`--no-ancestry`（WARN 后继续，台账写明理由）。
2b. **真实数据冒烟门（tl2397）**：ancestry 后、构建段前，用本机真实会话的只读副本跑一遍
   启动读路径冒烟，非零即 FATAL——何时跑/怎么越线/红了怎么读见**第六节**。
   `REASONIX_BUILD_PREFLIGHT_ONLY=1` 只跑 preflight+integrity+ancestry+真实数据冒烟四门
   不进入构建（验门红绿不烧十分钟构建；tl2397 冒烟门在该出口前接入——它本身就是门）。
3. **[1.55/3] 桥签名新鲜度（tl2198 A3）**：检出漂移/缺失 → 自动 `wails generate module`
   （wails CLI 解析序=REASONIX_WAILS_BIN→PATH→GOPATH 全路径）→ 重检；regen 后仍红=
   真契约失配（models.ts 注册表并账人工，pkg148-r7 判例）。
4. rsrc+4 helper go build → E1 前端 fail-closed（15 并行门+tsc+vite+bundle）→ wails build -nsis。
5. **claims 定稿预检（tl2198 A2）——在写 notes 的时点跑，不等 build 轮次**：
   ```bash
   # 草稿（滚合 merge「滚合 fix-<号>:」标题族 ∪ FF 本地支，非 tl 号随件支人工补）
   node scripts/gen-release-claims.mjs gen --baseline <上一包构建点> --repo .
   # 定稿预检（MISSING 漏滚 / EMPTY 虚胖 / ERROR 笔误，任一非 OK 即 exit 2）
   node scripts/gen-release-claims.mjs check --notes release-notes/FORK-<版本>.md \
        --baseline <上一包构建点> --repo .
   ```
6. **合并点门禁一条命令（tl2198 A5）——任何 merge 之后跑（含补滚、含他人 WIP 合入）**：
   ```bash
   bash scripts/merge-point-gate.sh [<range>]   # range 默认 HEAD~1..HEAD
   ```
   清单=fork-integrity（锚漂移）+ tsc-test-gate（TS 基线外）+ class-contract + display-consistency
   + bridge-signatures（diff 触及绑定面先自动 regen 再检）+ 受影响面提示（锚触碰/测试面 harness，
   提示级永不失败）。pkg148-r6/r7 判例=这些面漏跑就全部漏到 build 轮次里炸。
7. **拦截日志自动归档（tl2198 件5）**：每轮 build 全量 tee 到
   `<workspace>/docs/reasonix/build-logs/<版本>/r<N>-<HHMMSS>.log`（轮次自动递增；轮转策略见
   脚本头注释与交付报告）——包149 r2~r9 八轮明细未留档的教训，判例复盘不再靠文件名考古。

## 五、同包返修重出（tl2385 固化，20261220 用户定）

装机后发现致命问题、返修且**无新功能点**时，**仍算同一个包**，不另起包号：

| 项 | 口径 |
|---|---|
| 包号 | **不变**；下一批新功能才起新包号 |
| 版本号 | **换新**——RestartAndUpdate 需要唯一版本号，不能沿用坏版本号（时间戳后缀天然唯一） |
| release notes | **每版本一份**（出包门按文件名取最新一份）；新 notes 的 `<!-- claims: ... -->` 只列返修分支 |
| changelog | 同一日期分节下**只保留一个版本条目**（现行版本；前一版在条目内标作废；日计数不增——站点按版本标题数计） |
| 版本计划矩阵 | 该包行**原地更新**（版本/日期/状态），不新增行 |
| 出包台账 | 同一台账文件追加**热修节**，不另开新台账 |
| tl 号 | 返修用**原 tl 号**（回 done）；机制修复类新工作**另立项** |
| 门 | 出包必须带 ancestry 门（tl2385 起默认启用，见第四节第 2 条） |

判例=包165：首发 1031 装机启动必崩（tl2171）→ 热修重出 1140；changelog 曾写成两个版本条目，
站点日计数按版本标题数计渲染成「2026-12-20（2 个包）」，已并回单条目（12dff1052d）。

## 六、真实数据冒烟门（tl2397，20261220）

**何时跑**：`build-local-installer.sh` 每轮自动跑（ancestry 门后、构建段前），无需手工触发。
门=把本机真实会话（缺省自动探测 `%APPDATA%\reasonix\projects`；`REASONIX_REALDATA_SMOKE_SRC`
可显式指定）的**只读副本**（保留 mtime；源目录零写入，测试内自带跑前跑后 size+mtime 对账）
喂给启动读路径：nil-hasher 三入口（崩溃栈同款）+ 带 hasher 对照加载逐字节比对 + schema-1
导出。手工跑法：

```bash
REASONIX_REALDATA_SMOKE_SRC="$(cygpath -m "$APPDATA/reasonix/projects")" \
  go test ./internal/agent/ -run=TestStartupReadPathRealDataSmoke -count=1 -timeout 10m -v
```

**怎么越线**：`--no-realdata-smoke`（WARN 后继续，与 `--allow-dirty` 同款越线风格；须在
出包台账写明理由）。源目录不存在（CI/其它机器）自动 WARN 跳过、不拦无人能跑的门。
`REASONIX_BUILD_PREFLIGHT_ONLY=1` 模式下本门照跑（它本身就是门）。

**红了怎么读**（FATAL 文案同款口径）：
- `[smoke] FAIL` 行=断言红，按行处置：
  - `两路读路径结果逐字节不一致`/`times ... 不相等`：nil-hasher 路 vs hasher 路结果差异。
    比对已折叠**记录级时间戳**（tl1642 记录级 wall-clock 只在事件重放路径存在、cursor
    resume 的 checkpoint 基态无时间可回填——已知合法不对称，见测试文件头注）；折叠之外
    的差异按行修，出门前必须全过。
  - `零写入红线`：源文件 size/mtime 在跑前后被改。若 reasonix-desktop 正在运行，活跃会话
    的并发写入会触发——**退出桌面后重跑**确证测试自身零写入（读路径红不会因此消失）。
- panic 栈=崩溃形态（包165 判例：nil hasher 读路径直访字段）——修复前不得出包。
- `skip（他进程独占/不可读）`行=桌面独占打开的 lock 类族员被跳过（不参与读路径与对账，
  非红项）。

判例：包165（1.38.3-20261220-1031）出包时门禁全绿、装机启动必崩——出包链此前没有任何
一步「用真实数据跑一遍启动读路径」，合成夹具覆盖不到真实数据形态，第一次真实运行就是
用户装机。本门接入后，同事故形态在出包前即被拦下（1031 出包点代码上红证复现 panic、
当前主线全过，读数见 tl2397 提交说明）。
