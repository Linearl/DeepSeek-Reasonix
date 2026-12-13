# tl2207 WIP-NOTES（宿主重启冷恢复依据 · 2026-12-13）

## 分支与状态

- 分支 `fix-tl2207`，基线 `a6fea433cc`，工作树路径 `github-repo/worktrees/wt-tl2207`
- 工作树改动=仅 2 文件（已本 commit 提交）：
  1. `internal/serve/history_delta.go`——historyChain 分配形态：`make([][]byte, n+1)`（tl2176 钳制式，被 CodeQL #370 实证证伪）→ `make([][]byte, 0, len(items))` + append（10-05 批成功形态），500k 钳制保留为循环界，逐字节行为不变；常量/函数注释同步更新
  2. `internal/serve/history_delta_allocshape_test.go`（新增）——TestTL2207MakeSizesHaveNoArithmetic：go/parser 扫本文件全部 make 尺寸/容量位，含 ADD/SUB 即红 + 空扫描假绿护栏（破坏即红，回退 tl2176 式即红）

## 已完成（不需要重做）

1. 修法研究收口（tl2202 §1.5 五步证据链 + 四处 10-05 成功形态实码逐一核对）：
   - effort.go:75-81（"Hint deliberately drops the +1"，同款 +1 形态）【采用】
   - linerange_edit.go:79-84（单一 len 容量提示+append）【采用】
   - claim_live.go:52-57（max() hint）【参照】
   - #58=session_collab_tools.go:688-693+758（常量上界 hint）【评估后不采：500k 常量=每次 /history ~8MB 前置分配】
2. 代码改动落盘（上方 2 文件，内容已验证：工作树=新形态，Read 实读确认 :81-83）
3. 交付报告骨架已写：`docs/reasonix/handoff/包152-交付-tl2207-20261213.md`（含 5 处【待填】占位）
4. gh api #370 基线态已取（2026-12-13，走 HTTPS_PROXY=http://127.0.0.1:40808）：
   `{"number":370,"state":"open","rule":"go/allocation-size-overflow","path":"internal/serve/history_delta.go","created_at":"2026-12-11T15:19:53Z","fixed_at":null}`——已回填报告 §六
5. 引用面收口：historyChain 调用面=history_delta.go:148（historyCursorFor）+:182（writeHistoryDelta）+serve.go:1130（全量路径）+test；均已确认新形态输出逐字节不变
6. commit message 文件已备：`global-workspace/tmp/scripts/tl2207-commit-msg.txt`

## 未完成（重启后续接顺序）

1. **go test 绿证（未跑成——两次尝试均被宿主环境杀后台任务）**：
   `export GO_TEST_ISO_TAG=tl2207; cmd //c "C:\Users\yinji\AppData\Roaming\reasonix\global-workspace\scripts\go-test-iso.cmd" "C:\Users\yinji\AppData\Roaming\reasonix\global-workspace\github-repo\worktrees\wt-tl2207" -count=1 -timeout 30m ./internal/serve`
   期待 exit 0 全绿（tl2176 对偶+tl2207 形态对偶+tl2163 既有族+包内全量）。gocache-iso-tl2207 已有部分编译缓存，重试会变快。gofmt -l 两个改动文件也应跑（并入同命令头）。
2. **红 demo（未跑成——同因两次被杀）**：备份→`git checkout -- internal/serve/history_delta.go`（回 tl2176 式）→`-run TestTL2207MakeSizesHaveNoArithmetic` 期待红（exit≠0）→`cp $TEMP/tl2207-newform-backup.go` 恢复→同 run 期待绿→`-run TestTL2176HistoryChainClampsOversizeAllocation` 期待绿。**注意：demo 与全量测试必须串行**（demo 的 checkout 会在编译窗口改工作树源文件），且用独立 tag tl2207-demo。
3. **交付报告填占位**：§二 gofmt 读数、§四 红 demo 三步读数、§五 测试读数（搜索「待填」共 5 处）
4. **commit**：本 commit=WIP 版（含 WIP-NOTES.md）；上述验证绿后 ammend 或追加正式 commit（去掉 WIP 表述），交付树净（`git status --porcelain` 仅剩 WIP-NOTES.md 可留在树或删除，按主会话口径）
5. **向主会话回执**：验收①（#370 closed+≥2 轮不回弹）只能滚合后兑现（禁 merge/push main），协议在报告 §六；报告其余占位填毕即完成

## 验证状态快照

- go test：**从未成功完成**（两次后台任务被宿主环境 killed，输出仅 go-test-iso banner）；tl2176 既有测试与包内其余测试当前**均无读数**
- 红 demo：从未启动到 go 步骤（第二次连 backup 都没跑完即被停；第三次主动停掉改串行）
- gofmt：未跑
- 工作树源码状态：已验证=新形态（正确），无需修复
- 已知无残留后台任务（全部 killed/stopped/completed）

## 环境注意（重启后同样适用）

- 宿主 bash 极慢且会 kill 长后台任务（两次 go test、一次 wmi-run 启动器均被 killed）——命令尽量小步重发，Go 构建缓存跨次保留，重试递减成本
- `scripts/wmi-run.ps1` 启动器在本会话曾卡死（连 powershell 起步都没完成）——备选=后台 bash 直跑 go-test-iso.cmd
- gh 网络走 `HTTPS_PROXY=http://127.0.0.1:40808`，已验证可用
- tl2202 素材质：`github-repo/worktrees/wt-research-de/调研报告/tl2202-静态门禁面普查-20261213.md`（§1.5=修法依据、§1.4/附录A=号段对照）
- 任务书：`docs/reasonix/tasklist/任务书/tl2207-body.md`（验收 4 条：①gh 重扫 closed+2 轮不回弹[滚合后] ②tl2176 测试零回归 ③#58 形态 file:line 对照[已写入代码注释+报告§二] ④破坏即红[测试已写，红 demo 待跑]）
