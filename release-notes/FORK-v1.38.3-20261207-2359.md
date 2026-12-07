# FORK-v1.38.3-20261207-2359（内部包）

包143：**历史债务清偿包**——SCC 断环冲刺收官（278→**195 定格**，用户裁 C' 如实报数）+E 批余量主体清偿（15 文件迁 desktopremote，**方法棘轮 IMPROVEMENT -27：2127→2100 锁定**）+**回合收尾看门狗**（用户截图 18 分钟「工作中」挂态+停止按钮空转双现场修复）+**CodeQL 真修归零**（#355-358 用户拍板不 dismiss）+设置搜索补强（「级联审批」可搜）+体验精简三件。波3 编排段按一期二期切分随包144（tl2083），包144 五线（D14 收官+协作中心信件留痕 tl2081）已排班。

<!-- claims: feat-tl2065b,feat-tl2068,feat-tl2076,feat-tl2071,feat-tl2056r1,feat-tl2057,feat-tl2069,feat-tl2079,feat-tl2070 -->

> 内部包（非 Release）。基线 = 包142 推讫点 `39fa2905b7`。范围九支/十笔合并+rx 直提三笔（readme rev4 / gitignore 卫生 / tl2082 CDP 调试技能内置——单独注记不进 claims）。

## 一、历史债务清偿（分包二期收官面）

- **SCC-A 续段**（tl2065 续段 A·feat-tl2065b）：46 个带 `*App` 包级函数分档（迁 6 五域五卷+留根 40 三档定性），SCC 278→199→**195 定格**（主会话独立复测一致；全迁模拟上界 183，残结=app.go 字段面+留根编排件非方法符号非债——用户裁 C'）。**metrics 族整迁 appstats**（tl2079，包144 波1 预支滚合）：607 行零 App 耦合聚合族归位域包，`persistMetricsEvent` 留根同签名适配器，零新增 App 方法零行为变更（tl1665 恒关语境）。
- **F1 行转换器族整批迁 dhist**（tl2071·feat-tl2071）：5 件+实读闭包 905L（垫片形态，类型留根零 models.ts 漂移）；W2 单函数波纹失控未复现（先实读圈定全清单再一次性整批对策生效）；11 符号表全落实+死壳 3 删；两路满载零回归，**tl2013 W2 遗留预存红收口**（TestHistoryForTabRestoresPlannerDisplayAfterReload 双树均未红）。
- **E 批余量波0-波2**（tl2070·feat-tl2070，58 文件 +3213/−2742）：波0=tl2066 两候拍板收口（A1 异步 bootstrap 合同重写+B1 大小写变体排除）；波1 族①状态机段（25 纯 Registry 方法+5 文件+共享 serve HTTP 层）+**①a 视图受控漂移登记制落地**（4 类首发+白名单+反影锁+守护钉三钉红绿双态）；波2 族②serve 段（Manager/watchdog/model 协议核+13 视图 DTO 漂移登记+credProxy 域接缝 CredentialProxySeam+EventSink 适配器——判据「绑导出方法 977→980 红」实测）。**方法棘轮 IMPROVEMENT -27：2127→2100 锁定**。波3 编排段如实定格随包144（tl2083）。
- **misc 基建**：tl2082 ll-cdp-reasonix-debug 技能脱敏内置（rx）。

## 二、回合卡死第二层保险丝（tl2056r1·P1 返修）

**回合收尾状态不翻**（用户截图「工作中 18分25秒」挂态+停止按钮连点 12 次空转——rx 装机日志与主会话后端 sweep 两路互证：后端 Controller 已 finished，前端「工作中」标签真源 segmentHasRunningWork 三层并集与会话级 State.running 脱钩，既有四层看门狗全盯 State.running 零触发）：①turnFinalizeStallVerdict 四道门纯函数（工作面并集+用户门豁免+静默≥45s+内容完成代理压死长静默 bash 假阳性）+活跃 tab 5s sweep+`turn_finalize_stall` ERROR 打点+dispatch 翻态（running 工具→unverified 复用包142 待核验面）②折叠头落「已工作」过去态+`data-finalize-stall` DOM 锚+待核验黄牌（不做「收尾中」文案=翻态后语义不真）③**rx 候选验收并入**：停止 no_op_receipt 消费→「回合已结束」反馈（zh/zh-TW/en）。同族第 3 形态收口（TTS→工具结果→回合收尾）。验收：破坏即红双态（去武装 2 红/去翻态 7 红→还原 42 绿）+相关面 144 断言绿+DOM 复现闭环（≤50s/停止路径 ≤1s）。

## 三、CodeQL 真修归零（tl2076·用户拍板不 dismiss）

#355-358 四条告警改写成查询可证明形式（形态从 github/codeql main 源码逐条核实：#358 DotDotCheck barrier/#356-357 ReplaceSanitizer 链式 ReplaceAll——NewReplacer 不在建模内=告警根因/#355 RegexpCheckBarrier）：**防护语义零变更**（最小 diff +40/−2，返回值逐字节不变已证明）；修前红 3/3（payload 注入假 role key/loopback 直达传输层/穿越串逃逸）→定向 8/8 绿。复扫 state=fixed 随推送触发 CI。

## 四、设置搜索补强+体验精简

- **tl2069**：设置搜索「级联审批」搜不到——根因=pane 内硬编码 SettingsField 行不属布局数据（63 个 pane 行键同漏全量扫描）；`searchKeys` 搜索别名机制 39 键（yaml≡default 双写）+命中器两段匹配（精确优先/子串兜底，修「会话存储」子串影蔽真回归）；**全量条目可搜断言破坏即红**（红演示 91/18→151/0）；随件收口 task722 预存红（Go 双视图断言读路径 D14 迁移欠账）。
- **tl2057**：右栏「上下文窗口」徽章 6 态精简（充足/待压缩/到阈值/近上限/已超限/压缩中）+「投影失效 · 全量回退中」→「回退全量」；hover title 全称承载（判定逻辑/短路顺序/tone 零变化——守护测试 55 断言+破坏即红）。
- **tl2068**：右侧边栏收起时标题栏三点未右移贴边——classic 收起态漏覆盖窗口控件 156px safe 预留（真机 CDP 实锤 1124×1.5dpr≈1690 与截图吻合）；`:not` 三门覆盖 18px。

## 五、质量面随件

tl2073（tl2066 候拍板收口）/task722 预存红收口/tl2013 W2 预存红收口/manifest 3 锚重钉/棘轮基线 2127→2100 锁定/TestRemoteWindowReconnectRepointsWindow 预存顺序依赖红 basecheck 实锤（全量绿）。

## 六、已知遗留（随包144）

波3 编排段（tl2083：7 文件+泵链 ~2,800 行 hooks 扩面 16 面）/包144 波1 三线（tl2080 help×dock 重叠 A 修法/tl2077 catalog C3C4 接力/tl2081 协作中心信件留痕）/tl2069 别名扩登记（其余卡 pane 深层子行）。

## 七、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-20261207-2359`（从 2200 直升无 breaking）
2. **回合收尾看门狗**：长回合结束后 ≤45s 折叠头离开「工作中」落「已工作」过去态+待核验黄牌；点停止若回合已结束→「回合已结束」反馈（不再空转）
3. 设置搜索「级联审批」→跳转协作中心卡；「回答风格」「局部压缩」回归正常
4. 右侧边栏收起→标题栏三点贴边（classic 布局）
5. 右上角「上下文窗口」卡：6 态短徽章+hover 全称；投影失效显示「回退全量」
6. 分包回归抽查：远程会话（desktopremote 大改面：开关/多会话/恢复路由/待定选择/快照）/历史页/冷会话压缩
7. CodeQL：复扫 #355-358 state=fixed（推送后 CI 自动）
