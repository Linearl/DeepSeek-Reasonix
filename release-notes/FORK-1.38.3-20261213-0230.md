# FORK-1.38.3-20261213-0230（内部包）

包151：**装机反馈返修+出包防线自愈包**（**5 支滚合**+调研 A 类提案落地）——**CodeQL 新告警全清**（tl2192）+**附件跨项目错位根治**（tl2193 P1 用户报障）+**出包防线紧急两项**（tl2197 对账脚本假绿复活+pre-push 钩子首装）+**出包链门禁前置五小件**（tl2198 三包 21 轮判例账全回放）+**EOF 断连 R2 根治**（tl2188r2 P1 三形态定谳）。基线=包150 v1.38.3-20261212-1640。

<!-- claims: fix-tl2192,fix-tl2193,fix-tl2197,fix-tl2198,fix-tl2188r2 -->

> 内部包（非 Release）。基线=包150 装机版 v1.38.3-20261212-1640（build 点 848700049a 系）。**任务号-分支名对照**：fix-tl2192=tl2192、fix-tl2193=tl2193、fix-tl2197=tl2197（WS 级对账脚本 commit 2a698ae 不随本支）、fix-tl2198=tl2198、fix-tl2188r2=tl2188 R2（R1 已在包150）。

## 一、安全+附件双修（P1 双件）

- **tl2192 route 幽灵引导三件套**（CodeQL 姊妹篇）：宿主 capability-route 建议已退役工具 connect_tool_source——同类全量枚举 11 项（幽灵=first call 模板+source: 重定向+catalog 词表联动；6 项无需处置；task_registry 排除清单=防复活护栏）；双层机制=BuildCatalog 唯一对账点 reconcileConnectGuidance（连接工具不在当轮注册表→清 ConnectSource/拒填 ConnectTool）+渲染端模板动态化（Entry.ConnectTool+RouteDecision.KnownTools nil 兼容）+静态门禁 check-route-suggestion-tools.mjs（解析 internal/tool/retired.go 退役名单 SSOT，扫建议面命中即红，进 ci.yml+fork-integrity 4 锚）；存量退役字面量清零；破坏即红双向 Go 6 用例+mjs 5 用例。
- **tl2193 附件写读根单一真相源**（用户报障 Global 贴图落 Harry_Potter+rx 解析 rejected）：根因=启动激活竞态（前端 remembered 分支 fire-and-forget SetActiveTab 吞错+后端 settleRestoredTabSkeleton 无条件覆盖）→前后端激活 tab 错位 16 分钟→粘贴链按后端激活 tab 解析落错根（四例全谱 1:1 吻合：18:19/18:21 错落 HP、18:40/19:04 落对自愈）；修=附件写读全链 **tab 作用域化**（8 个 ForTab bind+严格解析拒绝猜测+显式 base 零 chdir 顺手消灭 cwd 竞态面+前端 Composer 七契约接线，旧 bind 字节级不动兼容）；破坏即红双红（回退激活锚落错根事故同型/摘内置根豁免钉）；tl2180 次嫌双证排除（isBuiltinWorkspaceRoot 短路+窗口零 redirect 日志）；错位文件扫描=仅 HP 两张错位图（处置候拍板 A=复制到 Global）。

## 二、出包防线自愈（调研 A 类提案落地，tl2197+tl2198）

- **tl2197 紧急两项**（线B 独有发现）：①WS 级 check_rollin_reconcile.py **假绿复活**——解析器适配现行回板格式+兼容归档旧格式+0 条 WARN 非零退出（破坏即红②）+未滚合分支引用报红（①）+is-ancestor 前置免疫 filter-branch 虚警+POST-ROLL LEFTOVER 分类；实跑现行板面 14 条记录/16 支已滚/0 红 exit 0（主会话独立复跑证实）②repo 级 **pre-push 钩子 fork 化实装**——go vet 全拦+repolint 钉死 60 对已知债超出即红（67 笔预存 desktop-dep 三处全哑累积实锤：hooksPath 空/ci.yml mirror 零运行/无人手跑——原样安装=全仓推送永久卡死；钉集=上限+新增即红+fail-closed）；hooksPath 已装 canonical+三路推送实测全过（vet 坏提交被拒活体）；**本包推送已走钩子两跑通过**。
- **tl2198 门禁前置五小件**：①A3 wailsjs 条件自动 regen（漂移才 regen，CLI 三级解析——pkg149-r11 判例）②A1 preflight 四件套前移（分支守卫/脏树门/notes 在本 checkout/最新日期形——pkg148-r1/r5+pkg149-wtf 判例）③A2 gen-release-claims.mjs（gen=滚合标题族∪分支祖先窗口补 FF 直滚支；check=逐支 merge-base 校验 MISSING/EMPTY/ERROR 任一 exit 2——pkg149-r10 虚胖现场 gen=人工定稿 6 支集合全等）④A5 merge-point-gate.sh 一条命令+hint 受影响面提示+RELEASE-GUIDE 清单（pkg148-r6/r7 判例）⑤拦截日志自动归档（轮次递增/90 天/256MB 双轮转——包149 r2~r9 八轮明细未留档教训）；验收=三包回放 12 失败轮逐条会拦+破坏即红九变体 LEAK+零回归干净克隆全链 rc=0 含 NSIS。

## 三、EOF 断连 R2 根治（P1 返修）

- **tl2188r2**：装机实测仍现 EOF——R1 判活链触发过且正确，缺口三形态全在恢复路径：Form B=supervisor 指数退避 attempt 终身不复位卡死 poke 重连（16-60s>10s 窗，四窗全精确 10.000s 实锤）/Form A=NAS 杀新鲜连接（R1 单次重试落死代际）/Form C=首拨握手 EOF 即停（候选 3 实锤）；修三件=C1 supervisor 恢复节奏三修（attempt 复位/退避收敛）+C2 WithSFTP 复用前探针+多轮 heal+C3 List 换 ReadDirContext 取消面；返修 add 3845659d36=normalizeConnLost 归一化（pkg/sftp dispatchRequest 潜伏竞态裸 EOF 无 sentinel→IsConnLost 漏判——R1 的绿是运气不是机制，失败模式④假绿实证）；红证五件套逐一摘除仍红+R1 既有测试零回归；rx 1910 面回应=探针落地/超时上调未做（C1 后 poke 重连 127ms 级治标）/递归统计异步化=代码库无此机制不生造/分页=pkg/sftp v1.13.13 无公开增量 API 不做（候拍板留装机观察门）。

## 四、质量账

- 满载终验读数见出包台账（跑动中回填）；逐笔合并点门禁全程（tsc-test-gate 拦 TS6133/TS2345 随件修+integrity 877/877 新基数[tl2192 +4 锚]）。
- **tl2197 计划外实锤**：repolint 主线红 67 笔预存 desktop-dep 违规三处全哑累积——原样安装=全仓推送永久卡死，改钉集形态（60 对 grandfather+超出即红）候拍板裁决。
- **出包链自愈首战实证**：本包出包推送已走 pre-push 钩子两跑通过（钉集内放行）；merge-point-gate.sh 于 tl2193/tl2198 合并点实跑 PASS。
- 判例新增：OffPeak 新建对话三连 cancelled+额度耗尽（通道暂停，DEFG 改双组闲时棒）；代理缓存的 ls-remote 读数可能陈旧（验证远端须 fetch 后比对）；git push for 循环吞错（重试须显式核验远端 tip）。

## 五、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-20261213-0230`（从 1640 直升无 breaking）
2. **route 建议**（tl2192）：capability-route 块不再建议 connect_tool_source（退役工具零建议；use_capability 两条建议保留）
3. **贴图落盘**（tl2193）：Global 会话 Ctrl+V 贴图→落 global-workspace\.reasonix\attachments\ 且 rx 能解析（Harry_Potter 零新增）；会话内图片正常显示
4. **出包防线**（tl2197/tl2198）：对账脚本对现行板面非零解析；pre-push 钩子拦截 vet 坏提交（已活体验证）；出包链 preflight 秒级断言/条件 regen/日志归档生效
5. **NAS 断连**（tl2188r2）：NAS 连续浏览 10 分钟零 EOF（或断连透明自愈无感）；desktop.log 有探针/恢复链打点
6. 候拍板：错位两图处置（建议 A=复制到 Global）；repolint 67 对债裁决（建议 A=grandfather）；R-e 增量 readdir（暂缓观察门）；CLI fs（维持现状）
