# WIP-NOTES tl2296 波1（冷恢复锚，2026-12-17 宿主重启前快照）

（根目录 `WIP-NOTES.md` 是 tl1902 已完结留档 tracked 文件，不覆盖；本件为 tl2296 专锚。）

分支 `feat-tl2296w1`，worktree `github-repo/worktrees/wt-tl2296`，基线 main-v2-stable tip=bb716ba71d。

## ① 当前进度

- **已完成**：452 条 CodeQL go/path-injection 全量拉取+分布分析；triage 25 样本跨 top6 域定性；修复策略定稿；**波1（internal/agent 域 151 条）代码全部落地**，2 个 commit：
  - `66e9af3480`：94 函数入口 DotDotCheck barrier（42 文件，553 行）+ internal/security/taintentry.go 登记 94 条
  - `05f51871b2`：随件修正（nil 顺序×5/门禁点号 token/派生局部 guard×14/vet 抓漏 return×4+元数×1）
- **验证读数（已绿）**：`go build ./...`=0、`go vet ./internal/agent/`=干净、`node scripts/check-taint-path-barriers.mjs`=绿（105 注册函数全保 barrier）、定向测试：agent 子集（Trash|Cleanup|Subagent|BranchMeta|Recovery|SessionEvent|Lease）71s 绿、./internal/serve/ 146s 绿、./internal/checkpoint/ 6.7s 绿。
- **中断点**：`./internal/agent/` **包级全量测试未跑完**（后台被宿主重启打断，结果未知）。这是唯一未闭环的验收项。

## ② 关键发现（已验证结论）

1. **批次性质**：452 条全部 2026-12-16 扫描产生（`scripts/codeql-open-alerts.json` 2026-12-14 基线 open=0）→ **检测器新增面批量命中**（tl2024/tl2176 同判例），非新代码风险。CI `verify-open-alerts` 门当前红=452 未登记 vs 空表（**滚合会话注意事项**，不走豁免登记）。
2. **误报模式归纳（三型）**：A型网关可达~80%（唯一污点入口链=serve HTTP query/body → resolveSessionPath（强校验但非 CodeQL 认可 sanitize 形态）→ agent/desktop 文件面）；B型 attachments ~5%（已有白名单+containment+symlink 三重防御，CodeQL 不认自定义校验器）；C型本地数据根 ~15%（memory/topicstate/sessioninbox/config，无远程链）。
3. **修复策略定稿（已执行）**：甲=每被标函数入口内联 `strings.Contains(x,"..")` DotDotCheck barrier（tl2052/tl2076 六轮认可形态；污点参数各一独立 if 不合并||；保守出口=探针回退全量路径/清理类不删/分类串返回零值）；乙（codeql-config 过滤）不用；残余候拍板。登记 SSOT=`internal/security/taintentry.go`。
4. **落地教训（踩过的坑）**：①nil-receiver 方法 barrier 必须放 nil 检查**后**（先访问字段会 panic，vet 抓不到）；②门禁机械判据按词边界拆 token，`s.dir` 类点号守卫需门禁侧点号 token 提取（已改 `scripts/check-taint-path-barriers.mjs` 的 GUARD_RE+sink ident 提取，guard 形态仍严格 Contains(x,"..")）；③guard 必须落「流到 sink 的同一变量」（tl2169/tl2176 判据），派生局部 sink 需在局部变量上补 guard（staleRunningRecoverable 需提取局部 metaPath/sessPath）；④多返回值函数 guard 出口元数要齐、漏 return 会被 vet 抓。
5. **波次台账**：w1 agent 151（本支已落地）；w2 desktop/internal/desktop/session 95+desktop 57；w3 control 23+checkpoint 21+memory 18；w4 长尾 ~70（sessioninbox/config/topicstate/session/fileutil 等）——均未开工。
6. 覆盖核对：agent 域 42 文件 151 条 alert 全部落在 94 个 barrier 函数内（无遗漏文件）。

## ③ 重启后第一步

1. `cd github-repo/worktrees/wt-tl2296 && go test -count=1 -timeout 40m ./internal/agent/`（**带独立 GOCACHE**：`GOCACHE=$TEMP/gocache-tl2296-$RANDOM`；历史读数包级约 1450s）。红了按②④教训判型修复；绿了收尾回执。
2. 回执要素：分支+sha+triage 表（已落盘全局仓 `docs/reasonix/handoff/包159-交付-tl2296-triage-20261217.md`，可按最终读数回填「波1 实施细节」节）+波1 覆盖说明。
3. 纪律：不自行滚合、不写 tl done。CodeQL 重扫需 push 后 CI 触发，读数候回填。

## ④ 环境要点

- gh api 直连：命令前 `unset GITHUB_TOKEN`，连接是间歇窗口（失败等 1-2 分钟重试；40808 代理进程已死）。数据快照：全局仓 `tmp/tl2296/alerts_sorted.jsonl`（452 条 path/line/col/num）。
- 本地无 codeql CLI；Go 1.26.3；并发 go test 用独立 GOCACHE（防缓存写幻象，判例 tl1787）。
- 变换脚本（可复审）：全局仓 `tmp/tl2296/apply_barriers.py`（94 函数 SPEC 驱动插入）、`tmp/tl2296/fix_gate_reds.py`（14 函数派生局部 guard）。
- 主仓 detached 是旧树假象，一切操作在 wt-tl2296。
