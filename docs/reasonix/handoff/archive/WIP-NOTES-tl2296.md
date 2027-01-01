# WIP-NOTES tl2296 波1（2026-12-17 终态更新）

（归档目录 `./WIP-NOTES.md` 是 tl1902 已完结留档 tracked 文件，不覆盖；本件为 tl2296 专锚。）

**终态**：本地交付支=`feat-tl2296w1-pure`（origin/main-v2-stable b17d5a4ee7 + cherry-pick 四 commit：cded407cd9 barrier+登记 / 118e4a7e8c 随件修正 / 3d61b60c40 本锚 / 3a0051e52e repolint 基线外科吸收），推送到远端 `feat-tl2296w1`。旧 sha 66e9af3480/05f51871b2 内容与新支逐字节等价（diff 空）；历史废支 `feat-tl2296w1`（旧合并树）与 `feat-tl2296w1-rebased-backup`（重放中间态）留本机未删，滚合会话确认后可清。

包级全量测试 **绿**：ok 802.742s（4852 RUN/3900 PASS/0 FAIL/17 SKIP）。首轮 2406s 超时=push 重试环全仓 vet 抢占的环境负载，非代码问题。

## ① 已完成清单

- 452 条全量拉取+分布分析+triage 25 样本+策略定稿+波1（internal/agent 151 条）落地+全部验证。
- 读数：build 0/vet 干净/barrier 门禁绿（105 注册）/integrity 885/885/repolint exit 0（外科吸收 17 pair+3 limits，逐项=插入权重精确闭合 file-size+279/complexity+4/function-size+18）/包级全量绿。
- triage+策略报告（终态已回填）：全局仓 `docs/reasonix/handoff/包159-交付-tl2296-triage-20261217.md`。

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

## 波2 追加（2026-12-17 晚）

- 分支 `feat-tl2296w2`（基线=本地 main tip b7caa2783e，含波1 滚合 389bd0d5bb）；commit：33963caa2f（NOTES 回填）→ 10b25f7d3d（96 函数 barrier+taintentry 登记 96 条，38 文件 152 条 alert 全覆盖，126+守卫操作）→ e7d180b263（repolint 基线外科吸收 13 文件/15 pair：file-size+268/complexity+3/function-size+13）。
- 读数：root+desktop 双 module build/vet 绿；barrier 门禁 201 注册（105 w1+96 w2）全绿；integrity 885/885；repolint exit 0；desktop 四包测试运行中候回填。
- **环境事件（已处置）**：git stash 栈全仓共享，tl2302 会话与本人 stash/pop 竞态——我 19:31 的 stash（半成品 Go 改动）被其 19:32:25 的 pop apply 进 wt-tl2302（39 项残盘，含 types.go 半成品编译错）；本人树经脚本确定性重放恢复+编译修链清零。残盘已按令 `git -C ../wt-tl2302 checkout -- .` 清理（清理前核对：残盘=我初版插入的子集，无我缺的内容）。tl2302 的 styles.css WIP 曾误落我树，**未提交未触碰**，可经 `git show 7b88c6e4d:desktop/frontend/src/styles.css` 恢复。教训：多会话仓禁用共享 stash 栈，基线对拍改用 `git show <ref>:file`。
- desktop 为独立 go module——测试必须 `cd desktop` 后按 `./internal/...` 路径跑；root `go build ./...` 不覆盖 desktop。

## 波2 终态读数（push 前定格）

- commit 链（feat-tl2296w2，基线 b7caa2783e）：33963caa2f → 10b25f7d3d（本体 844+/227-）→ e7d180b263（repolint 吸收）→ 55cc69c5e0（NOTES）→ 086eaac237（tl2076 文案回归）。
- 测试四包全绿：desktop 根 ok 1002.962s / session ok 12.589s（tl2076 文案回归修复后复跑）/ topic ok 0.514s / tabcore ok 0.152s。
- 门禁：barrier 201 注册全绿 / integrity 885/885 / repolint exit 0 / 双 module vet 干净。
- 覆盖核对：desktop 域 38 文件 152 条 alert 全部落在 96 个 barrier 函数内。
- 随件修正教训（波2 新增）：①归一化 pass 不得触碰预存守卫（tl2076 文案被误重写→TestTl2076 红，文案回归修复）；②afterline/after 插入点的 exit 不得引用未声明变量（err/report/undefined-err 共 53+ 处，靠 desktop 独立 module 的 vet/build 逐包暴露）；③go test 包路径必须 cd 进 desktop module 跑；④`git diff --name-only | grep .go` 输出的 26 个「gofmt 脏」=CRLF 行尾假阳性为主，gofmt -w 仅限基线干净文件。

## 波3 追加（2026-12-17 夜）

- 分支 `feat-tl2296w3`（基线 ede271cbc5=波2 滚合后主线 tip）；commit：342d528c52（本体：45 函数 barrier+taintentry 登记 45 条=累计 246，20 文件 62 条 alert 全覆盖+GOOS=linux 全仓编译补通 wave-1 session_lock_unix 缺 fmt）→ repolint 吸收 commit（9 文件/12 pair：file-size+153/complexity+3/function-size+4）→ d1d34face7（refs 守卫形态回归特性语义修正）。
- 随件教训（波3 新增）：①守卫语义必须对齐函数的**特性语义**——root-escape 注入是 tl2214 测试保护的故意特性，拦截型守卫误伤（两用例红），改 tl1373 SanitizeFilePath 归一化形态（门禁识别+特性保活）；②unix-only 文件（//go:build !windows）Windows 构建从不编译——wave-1 的 fmt 缺失到波3 GOOS 矩阵才暴露，GOOS 矩阵从本波起纳入每波验收；③guard exit 变量作用域/元数错误靠独立 module/逐包 build 迭代暴露（波2 同款）。
- 读数：checkpoint ok 3.564s / memory ok 217.671s / control 414.1s 首跑两红（refs=我引入已修；passthrough=负载偶发，隔离 ×3 绿）→control 复跑候回填；三 GOOS build/vet 绿；barrier 门禁 246 全绿；integrity 885/885；repolint exit 0。
