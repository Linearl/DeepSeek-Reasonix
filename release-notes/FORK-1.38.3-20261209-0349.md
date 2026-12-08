# FORK-1.38.3-20261209-0349（内部包）

包145：**体验治理包**——**首屏包体 -33%**（initial gzip 730.7→479.3，懒边界守卫机制化）+**远端 #185 定时炸弹消除**（六面事件直通清零 -96.7~-99.2%）+**棘轮历史首次降线**（bundle 四线 no-drip 下调锁定+deferred 双口径上线）+**远程文件浏览落地**（SFTP 赋能 WorkspacePanel 双栏树+富只读预览，零新依赖）+**三面板虚拟化**（挂载行 -95~-97%、FPS 5→30-57）+**分段压缩单位错位返修**（装机 B 组实测 P1：31 段过细→作废链全闭）+遥测三信号补采（数据驱动精简收口的前置）。

<!-- claims: feat-tl2099,feat-tl2118,feat-tl2115,fix-tl2120-unit-alignment,feat-tl2122,feat-tl2121,feat-tl2116,feat-tl2117 -->

> 内部包（非 Release）。基线 = 包144 构建点 `0942023705`。范围八支滚合（含补滚一支/装机返修一支）。**任务号-分支名对照**：feat-tl2116=tl2117 首屏止血、feat-tl2117=tl2118 直通清零、feat-tl2118=tl2119 远程文件浏览（协调线号位笔误已全链更正，分支沿用派单名）。

## 一、首屏与流畅度（膨胀治理三主线落地）

- **tl2117 首屏包体止血**（feat-tl2116）：①failureKind 抽独立小模块+Popover lazy 消除 CapabilitiesPanel 136.9KiB 击穿 ②bridge.ts 5,728 行 dev mock 拆 bridgeBrowserMock 按需动态导入（bridge-*.js 71.1→6.4KiB）③en.ts 懒词典 ④非首屏面转按需懒加载 ⑤check-lazy-boundaries 静态守卫+红绿对偶 4 断言。**initial gzip 730.7→487.4（-33.3%）**。
- **tl2115 懒加载 manualChunks**：协作中心+15 弹层懒拆（~510KiB 焊死 index.js→≤380KiB 段）+按域 CHUNK 化+mermaid 4.83MiB/worker 双份去重（**dist 净减 870.4KiB**）+**棘轮四线 no-drip 下调锁定**（initial 500.0/largest 260.0/raw 2700.0/largest raw 950.0——**历史首次降线**）+deferred 双口径门禁上线+守卫扩面 30 目标。
- **tl2121 虚拟化批1**：TasklistPanel/HistoryPanel/CollabInboxPanel 接 @tanstack/react-virtual（挂载行 **600→14-25 即 -95~-97%**、交互 FPS 5→30-57）+五常驻区 React.memo+四主容器 contain: layout style（Windows 背景图主题包显式回退）。
- **tl2118 直通清零**：六面 Wails 事件直通统一三态节奏（首事件立即渲染/在途标脏/post-commit 排干）——**面1 远端流式宿主渲染 120→1（-99.2%，远端 #185 定时炸弹机制性消除）**+五面 60→1~2（-96.7~-98.4%）；破即红双 harness 14/14×3+16/16×8 稳定；tl2100 守护全绿。

## 二、远程文件浏览落地（tl2119，用户拍板「借鉴开源不重复造轮子」）

SFTP 赋能既有 WorkspacePanel：**远程 Tab 右侧文件页双栏文件树+富只读预览**（文本/图片/视频/PDF 浏览器原生 object）。M1 路径守卫照 filebrowser ScopedFs 成熟算法（词法前缀+逐操作 symlink 求值+255 跳上限）；M2 只读服务头检查单照 filebrowser raw.go+32MiB 内存 LRU+另存为下载；M3 RemotePanel 树压扁/排序/编码顺修。**红线全守**：零新前端依赖（三组开源实测否决 react-arborist/react-pdf/monaco——TL2115 棘轮零压力）+sftpfs 本体零改动+三页业务不动。评估结论：协议层零缺口（pkg/sftp v1.13.13 上游全覆盖），工时校准 3.5-5→2.75-4.25 人日。

## 三、分段压缩单位错位返修（tl2120，包144 装机 B 组实测 P1）

装机现场：31 段×4 并发→压缩窗口分钟级→context changed 连续作废。根因=拍板 tokens vs 实施 bytes 混用+digest ceiling 双口径接管+固定 32 封顶。修法=①指数表全链 tokens（base=max(窗口/8,64K tokens) 拍板逐字）②ceiling=max(budget×8,min(tiers)) 同口径不再二次接管③封顶挂钩窗口 ceil(窗口/min(tiers))×2。**验收四条全过**：1M 窗/3.4M fold 段数实测 **7∈[5,9]** 档位可辨+破坏即红（bytes 混用回退即红 31+ 段）+作废率 0（注入写入压力 pass 反面钉）+悬浮卡段数==实收请求段数。

## 四、协作群聊补全（tl2099 补滚）

纯 Agent 协作群 v2：channel_create 建群工具+入口资格校验（ContactIsDeputyOfHumanChannel）+HumanMuted 免扰（人类通知红点唯一消费面）+副管理员分配面——**rx 点名滚合缺口补滚**（交付后未 merge 被漏记，摘 wt 归巢复核实锤——出包 checklist ⑤ 漏合核查防线的立案来源）。建群入口随本包装机可测。

## 五、遥测三信号补采（tl2122）

panel_open（38 项）/dock_tab（8 项）/lab_nondefault_group（7 组）闭集白名单——复用既有 beacon counters 单通道零新通道；默认关实验键+组合 fail-closed+按日 claim 防重发；三信号回环+真实通道 204 双实证+隐私代码级断言（拒路径/自由文本/未知 id）。**数据驱动精简收口（54 项 recommended/6 处设置撕裂/状态栏 18 项）的 2 周观察期自此起算**。

## 六、质量账

- 满载统一终验：最终 tip 根模块全量（读数见出包台账）；tl2120 满载 agent 包第三轮纯绿 427s；tl2118 全量 886 套件 85 失败全甄别预存零归属。
- bundle 棘轮四线**下调锁定**（initial 500.0/largest 260.0/raw 2700.0/largest raw 950.0——包144 的 732.8/436.7/3584.0/1589.6 全线回落，降线通道首次生效）+deferred 双口径（839.6/900.0+115.4/130.0）。
- 方法棘轮 2033→**2036 补记账**（tl2119 M1/M2 刚性+3 滚合时漏上调——tl2118 合并点 FAIL 实锤补记；滚合棘轮读数差异当场定谳判例入台账）。
- integrity 873/873 全程绿。

## 七、已知遗留（候排）

P1 剩余波3：ProjectTree 虚拟化（候 tl2118 面面收敛）/ChannelChatPanel 虚拟化（候波3）/实验室空卡清理+设置 @modified 过滤（候遥测满 2 周数据驱动）。tl2011-2013 分包批次 D-F 搁置候裁。tl1552 跨线。

## 八、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-<BUILD_TS>`（从 20261209-0000 直升无 breaking）
2. **首屏体感**：冷启动加载更快（首屏 JS -33%）；网络面板可见协作中心/群聊为按需加载
3. **流畅度**：任务总览/历史列表/协作收件箱大列表滚动流畅（500+ 项不卡）；远端会话流式输出不卡顿不白屏
4. **远程文件浏览**：远程 Tab 右侧文件页双栏树+点开文件只读预览（文本/图片/PDF）+另存为下载；路径穿越构造被拦
5. **分段压缩**：大会话压缩分段数合理（不再几十段）；分段悬浮卡与实际一致；压缩期间收消息不再整轮作废
6. **协作群聊**：副管理员建群入口可用；人类免扰开关生效（红点不再打扰）；群聊跳底+搜索（包145 滚合 tl2109 面回归）
7. 导出日志：后台打包+自动打开文件管理器（包144 tl2113 面回归）
8. CodeQL/遥测：无新增告警；beacon 三信号默认关（实验特性档 rx 定档位）
