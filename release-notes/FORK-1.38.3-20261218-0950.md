# FORK-1.38.3-20261218-0950（内部包）

包160：**CLI 治理批收官（拆包+红线+契约面）+内存批①②③（驱逐屏障/预算快照/增量复用）+安全批（path-injection 三波 365 条+xss+Dependabot+预存红清零已修）+GC 验收关键路径（resume 403 根治）+UX 批（https bug/effort 空窗/测试防护）**——14 支滚合。

<!-- claims: fix-tl2311,fix-tl2316,fix-tl2284,fix-tl2283,fix-tl2319,fix-tl2313,fix-tl2310,fix-tl2309,fix-tl2285,fix-tl2271,fix-tl2321,fix-tl2288,fix-tl2289,fix-tl2323 -->

> 内部包（非 Release）。基线 = 包159 出包点（20261217-2030，tip ac09ec6634）。

## 一、CLI 治理批收官

- **chat_tui.go 5103 行拆 10 文件（tl2283）**：core/update/composer/session/render/status/commands/approval/msgs/style 十簇——纯移动多重集比对丢失 0；update() 单函数 1036 行超线如实登记留后续件。
- **cli.go 2871 行+四簇拆包（tl2284）**：cli.go 拆 8 文件+session_takeover/setup_manager/mcp/complete 四簇拆 9 文件+测试拆 10——纯移动+双二进制 45 组子命令快照全同=行为零变化。
- **CLI 层间方向红线（tl2288）**：directionRules 新增 go-cli-no-adapters（七件基建 forbid 渐进）+32 条存量基线逐条登记（批1-3 预分）；**检查器本体修复**=goImports 多 import 块漏提（match 只取首块漏 6 条边，matchAll+对偶用例——修复后其余规则读数不变证明清零态非漏报红利）。
- **契约面改造批1（tl2289）**：internal/contracts 地基+netclient/store 收编（SessionLayout 8 方法+NetFactory）+cli 10 文件改经 contracts+契约等值守护测试 4 例；直连边 16→0；实现包零改动防双真相源。
- **治理收口（tl2285）**：go/cli 声明 publicEntrypoints=[internal/cli]——deep-import 门禁从零生效转实跑试点首模块（先实测后开=绕入口深导入存量 0 达成「为 0 再开」）。

## 二、内存批①②③

- **空闲驱逐与保存屏障竞态修复（tl2309，P1）**：①离开序号竞态（两连离开交叉旧回调 80ms 后误驱逐→tabEvictionLeaveSeq 递增+回调捕获(tab,seq)+屏障入口废弃非最新）②在途保存屏障（超时不恢复=persistenceDetached 残留静默 no-op 重开丢内容→中止恢复绑定+等待窗后重验）。count=3 绿（时序竞态件偶发×3 口径）。
- **前端预算快照统一（tl2311，P1）**：多真相源收敛（currentResourceBudgetSnapshot 单调版本号唯一出口）+2048<<20 负数 bug 红绿实证修+乱序防护（拒旧 version+stats budgetVersion 回报）。
- **切换分层计时新基线（tl2310）**：五段打点 tab#seq 聚合单行 greppable+三组实测数（large 空闲字节=双视口 10.1 倍/append-only 可省 90% 读字节）+一键关闭——tl2314 依赖地基就位。

## 三、安全批

- **CodeQL path-injection 三波 365 条（tl2296 波1-3）**：agent 151+desktop 152+control/checkpoint/memory 62——235 函数入口 DotDotCheck barrier+GOOS=linux 编译补通；波4 长尾继续。
- **xss 单点（tl2297）**：writeJSONStatus 改 Marshal（查询认 Marshal 不认 Encode，字节恒等）。
- **Dependabot 4PR+预存红清零（tl2298/tl2295）**：vite critical 四处锁+mvdan/sh 回退 3.14.1（3.15 确定性回归，上游适配 tl2308 立项）+updater 五处 marker arm 上移（known-failures.json 退役）。

## 四、GC 验收关键路径（tl2323）

**resume 403 状态分裂根治**：virtualResumeTarget 要求 Dir(path) 精确等于 global 单一 AllowedDir，GC 契约对真实项目会话统一走 /p/global/resume（路径在项目目录）→403 状态分裂（PC 204 手机 403）。修=AllowedDirsFn 逐请求 live 目录集 hook（global+注册项目根会话目录）+连带缺口同笔修（虚拟 history 裸会话名解析）。安全边界=bearer 不变/子目录穿越仍拒/无写面。

## 五、UX 批

- **自定义地址 https bug（tl2316）**：裸 ip 默认补 http+「启用 https」开关默认关（复制链接右侧，跨会话持久）+「复制链接」三语修正。
- **effort 控件空窗消失（tl2319）**：两态拆分占位恒显（同容器填值零跳动）+词汇表级缺失维持隐藏。
- **解析容错加固（tl2321）**：缺 index 并行 delta 塌缩形态红实证修（按序推断 id 路由）；重复 ID 重写缓议不做（减法优先）。

## 六、测试与门禁

- **bash 冷启动防护（tl2271）**：Once 预热+预算 500ms→5s 双不等式护栏（158 滞留件）。

## ⬆️ 升级提醒

1. **覆盖安装即可**：数据/会话/记忆目录完全兼容。
2. **go 依赖升级含 wails 2.17.2 与 mvdan/sh 回退**——出包链已全量门禁。
3. **path-injection 治理推进中**：波1-3 已随本版滚合，剩余域（波4）在下批继续。
4. **内部包（非 Release）**，不推送 tag/CI。

## 安装

staging 内部安装：`restart_update` → `set_target "staging"` → `execute`。
