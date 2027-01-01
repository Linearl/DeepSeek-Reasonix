# WIP-NOTES tl2295（已收尾留档，2026-12-17；旧 tl1902 留档见 git 历史 bb716ba71d）

## 0. 一句话终态
本件交付完成：五处 marker 写点 arm 上移（13219482f4）+ known-failures updater-restart-marker 族 RECOVERED 退役（本 commit）；守护测试、updater 域定向面、重启后全包 60m 复跑全部实跑取证完毕（全包 5 个 FAIL 均归因非本件：2 个系 desktop-slow 在册条目门禁放行、3 个负载时敏 flake 经 solo/count=5/基线 A/B 归因）。不自行滚合，tl 状态由主会话滚合时同笔收口。

## 1. 当前进度
- **机制定性（关键发现，登记条目口径已过时）**：任务书只说 updater_app.go:477 一处红；复跑实红为**全部 5 处写点**（restart_update.go:190/560、version_switch.go:274、updater_app.go:395/477）。根因=tl2259 在每个提交点 marker 与 arm 之间插入 plannedexit.Register 块（4-6 行），把 arm 距离推到 9-13 行、越出守护测试的 8 行静态窗口；五处语义均完整（全部已 arm），既非「真缺 arm」（甲）也非「合法免 arm」（乙），属窗口启发式被插块推过期。
- **修法（甲向变体）**：5 处把 arm（含任务763 注释）上移紧邻 marker 写点、plannedexit 块之前；每处加一行 tl2295 注释。依据：marker+arm 是 461-P2/763「本次退出=更新重启」成对语义；arm 仅在 a.shutdown() 的 retire 检查（binds_runtime.go:3482）被消费；plannedexit.Register 失败仅打日志；marker→arm 间无早退分支——上移零行为变化。**守护测试一字未动**（无白名单/无改窗，规避静默改判）。
- **已落 commit**：`13219482f4`（feat-tl2295，基线 main-v2-stable tip bb716ba71d），只含 desktop/restart_update.go、desktop/updater_app.go、desktop/version_switch.go 三文件。
- **known-failures.json 退役（RECOVERED 流程，tl2206 先例形态）**：entries 删 updater-restart-marker 条目→archived_entries 顶部留档（[tl2295 RECOVERED 退役] 前缀+证据链+回滚路径）；family_caps 删 updater-restart-marker 族（校验脚本确认删族与 cap=0 均合法，按协调线指示选删族）；_meta.history 加 2026-12-17 退役条目。**校验已过**：`node scripts/check-known-failures.mjs --registry scripts/known-failures.json --validate-locations --repo-root .` = 7 条全静态命中、caps desktop-slow:6/6 control-legacy:1/1 provider-connection-reuse:0/0、EXIT 0；check-known-failures.test.mjs 16/16 绿。此文件改动在本 WIP commit 入库。

## 2. 绿证据清单（全部实跑取证）
1. 守护单跑（重启前）：`go test -run '^TestUpdateRestartExitArmedAtEveryMarkerSite$' -count=1 -v .`（go-test-iso 独立缓存，WORKDIR=desktop）= **PASS (0.00s)，ok 0.888s，EXITCODE=0**。修前基线对照：同测试 5 处 Errorf + FAIL。
2. 守护单跑（重启后复验）：PASS (0.00s)，ok 11.874s，EXITCODE=0。
3. updater 域定向面：`-run 'Update|Restart|VersionSwitch|PlannedExit|RetireSuperseded' -count=1 -v .` = **192 RUN / 0 FAIL / 0 SKIP，ok 79.004s，EXITCODE=0**（日志 global-workspace/tmp/logs/tl2295-updater-face.log）。含 TestPlannedExitRegistrationCallSitesPresent（Register 调用未被重排破坏的守护）全绿。
4. desktop 全包 60m 复跑（重启后，热缓存+vet off）：3137.619s 跑完，5 FAIL 全部归因非本件（见 §3），本件域内零 FAIL。
5. 离线窗口模拟（Python 同逻辑）：5 处 armed=True dist=5-6 行，全在 8 行窗口内。
6. registry 校验：`node scripts/check-known-failures.mjs --registry scripts/known-failures.json --validate-locations --repo-root .` = 7 条全静态命中、caps 无超限、EXIT 0；check-known-failures.test.mjs 16/16 绿。

## 3. 全包读数（重启后 60m 热缓存复跑，3137.619s 未撞超时）
5 个 `--- FAIL`，全部归因非本件：
- TestEffortCommandUsesPinnedSessionOwnerBeforeStaleWorkspaceRoot（38.32s）、TestWorkbenchLayoutQuickClicksSerializeWorkspaceRebuild（43.21s）——**known-failures desktop-slow 族在册条目**，门禁按设计放行（后者 reason 内注 Windows 文件锁 flake）。
- TestBindingReadersReturnWhileWriteLockHeld（13.11s）、TestModelSettingsRunningToolContinuationKeepsOldConnection（22.61s）——solo 复跑即绿，负载时敏 flake。
- TestForkForTabDoesNotOverrideLaterActiveTab——A/B 归因：本件分支安静环境 count=5 全绿、基线 bb716ba71d solo+count=5 全绿，两轮 FAIL（30m 全包 6.62s / 恢复期 solo 7.35s）均落在宿主负载窗口。负载时敏 flake，非本件引入（本件只动重启提交点 marker↔arm 相邻顺序，fork tab 逻辑不经该路径）。**未登记候选**：属主会话分诊项，本件不代登记。
- 本件域内（updater/restart/version-switch/marker 面）全包跑零 FAIL；守护测试在包内通过。

重启前三次失败（30m 超时 panic 1801s + 两次构建期 OOM `vet.exe: The paging file is too small`/`cannot allocate memory`）均为宿主 4 线并行资源枯竭，环境性。教训：**资源枯竭窗口禁止配冷 GOCACHE（触发 stdlib+依赖全量重编）**，复用热缓存 gocache-iso-tl2295-full + `-vet=off` 免编译直跑。

## 4. 重启后第一步
1. `git -C github-repo/worktrees/wt-tl2295 log -3 --oneline` 确认 WIP commit 在（含 known-failures.json + ./WIP-NOTES.md）。
2. 若需补全包读数：WORKDIR=`github-repo/worktrees/wt-tl2295/desktop`，`GOCACHE="$LOCALAPPDATA/Temp/gocache-iso-tl2295-full" GOFLAGS=-vet=off go test . -count=1 -timeout 60m`（热缓存免编译；等宿主空线/低载再跑）；两 victim 无需单跑（全包覆盖）。
3. 拿到全绿（或按 tl2206「环境停滞无 FAIL 证据」口径收）→ 在 WIP commit 基础上补一笔正式退役 commit（message 引用 tl2295+读数），**不自行滚合、不写 tl done**（主会话滚合时同笔收口）。
4. 回执主会话：分支 feat-tl2295 + sha + 读数。

## 5. 环境要点
- **desktop 是独立 go module，测试 WORKDIR 必须=desktop 目录**（判例在案）。
- `scripts/go-test-iso.cmd` 不能传带 `|` 的 -run 正则（引号参数被去引号重组，cmd 二次解析管道）；带管道正则用 bash 直跑+手动 GOCACHE 隔离（本轮 updater 面即此法，成功）。
- worktree：`github-repo/worktrees/wt-tl2295`（主仓内 `../worktrees/` 相对路径创建，硬规范）。
- 校验脚本：`node scripts/check-known-failures.mjs --registry scripts/known-failures.json --validate-locations --repo-root .`（worktree 根执行）。
- 任务书：`python docs/reasonix/tasklist/scripts/tl.py show 2295`（global-workspace 根）。
