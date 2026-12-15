# FORK-1.38.3-20261214-1230（内部包）

包153：**装机返修+GC 联调包**——**GC 手机端经网关可用性三连修**（tl2211 冷启动 503 竞态 singleflight+tl2212 主工作区会话数据面接通[根因超任务书：目录错位+静默空成功双层]+tl2213 config 告警刷屏限频）+**大目录渲染堆叠返修**（tl2199r2，directDomUpdates 缺失 30 行叠 y=0 定谳+53 枚几何哨兵）+**跨项目 @ 引用 v2**（tl2214，用户推翻 v1 设计：绝对路径正常解析注入+坏路径两类 coded warn 提示+@D:\ 不弹缺陷定谳修复+提示可见性升级+文案三语化）。

<!-- claims: fix-tl2213,fix-tl2211,fix-tl2212,fix-tl2199r2,fix-tl2214 -->

> 内部包（非 Release）。基线 = 包152 `v1.38.3-20261214-0300`（build point `2bfdd3657d`）。**任务号-分支名对照**：五支一号一支直对照（fix-tl2213=tl2213、fix-tl2211=tl2211、fix-tl2212=tl2212、fix-tl2199r2=tl2199 R2 返修、fix-tl2214=tl2214）。**tl2208 已 cancelled**（用户推翻「只提示不解析」设计，tl2214 替代，rx 落账）。本包五件全部 20261214 当日派当日收（宿主重启后第二批，WIP-NOTES 冷恢复流程未再触发）。

## 一、GC 手机端经网关可用性三连修（tl2211+tl2212+tl2213，GC 线真机实测驱动）

- **tl2211 冷启动 503 竞态 singleflight**：stopped 项目首次展开 serve 冷启动实测 28s，期间并发请求秒回 503——Open 同项目并发改 channel-close 手写单飞（后来者阻塞共享 leader 结果：成功 nil/失败同一错误；flight 注册与 starting 同锁原子，旧「starting→return nil」根因分支不可达删除）；不引 x/sync（tl1619 清单口径）+886 泄漏族防线成对注册。GC v0.1.06 3 秒重试与本件叠加=503 窗口基本消掉。
- **tl2212 主工作区会话数据面接通**（根因超任务书一层）：①目录错位（主因）——桌面注册的 Sessions fn 与 AllowedDir 指向 CLI 遗留 sessions 目录（实测 64 旧文件）而桌面 Global tab 实读写 desktopSessionDir()（1437 个），fn 扫错目录恒空；②静默空成功放大器——gateway 对 fn 无数据一律 200 []。修=Sessions 契约加错误通道（501/503 分态、静默空成功退役）+目录两处对齐+标题回退链补齐（GC 显示会话标题而非文件名）。GC 侧零改动即可见真实会话列表。
- **tl2213 config 告警刷屏限频**：`deprecated key ignored` 每秒数条刷屏（滚动窗半日寿命元凶）——进程级每键去重+Undecoded 分支双打消除，同 key 5 次读取告警 5→1。

## 二、大目录渲染堆叠返修（tl2199r2，P1 装机实测）

- **成因定谳**：TanStack Virtual 双接线模式混用——useVirtualizer 漏 `directDomUpdates:true`（默认 false 时库定位回调全部早退）+JSX 沿用无内联偏移形态→30 挂载行全叠 y=0、视口 0px（与用户截图逐像素吻合）；非行高失配、非 CSS 层叠（次嫌证伪）。tl2199 原 35 钉漏检根因=只断言挂载行数从未断言 Y 坐标互斥。
- 修=补 directDomUpdates+getTreeRowKey+容器 height+行 translate3d（LineNumberCode 同款双保险）+**18 枚行布局几何互斥守护钉**（35→53 枚：浅目录/换行 48px 变高行/展开/74K 分块中间态终态/深滚 600000px 全覆盖）。破坏即红双向实证：基线原样 40 pass/13 fail→修后 53/53。同机制全仓 10 处扫描唯一错配已修。

## 三、跨项目 @ 引用 v2（tl2214，用户拍板推翻 v1 设计）

- **绝对路径正常解析**：@ 后盘符/POSIX 绝对/根锚定/根逃逸路径（workspaceRoot 外）→文件内容静默注入本回合（UNC 不 Stat 防 SMB 卡回合）；外部文件不拉入 AGENTS.md 指令链。
- **坏路径两类提示**：文件不存在（ref_path_not_found）vs 无法解析（ref_path_unresolved）coded warn 三语提示，含「消息本身已照发」；防误报三闸零改动（mention/email/URL）。
- **现网 @D:\ 不弹缺陷定谳修复**：v1 提示是 LevelInfo notice 被工作过程折叠区吞掉（settle 后自动收起，附件失败家族同病）——resolver 提示全升 LevelWarn（恒在折叠区外），附件失败可见性随件治好。
- 文案三语化（zh/zh-TW/en locale 化，替代 refs.go 硬编码英文）；形态边界=token 级任意位置（与既有 @ 语义一致，防误报面不变，候拍板追认）。

## 四、质量账

- 满载甄别：根模块全量读数见出包台账；前端甄别沿用包152 全量盘点证据链（87 件 rot+2 挂件已定性归包154 专项，专项代理在飞批1-3 销账中）——本包五支各自定向绿+全门禁（integrity 884/884 每笔合并点）+bundle 全 PASS 零超线。
- 预存红申报：remote-project-tree ENOENT（tl2070 删迁）/TL1867-1049 捕获族负载抖动（独立复跑 3/3 绿双证）/composer-goal-toggle 基线同红 rot（候拍板 A 专项清单）。——tl2234 收口（20261215）：composer-goal-toggle 实跑 238/238 绿（rot154 专项销账顺愈，收口）；remote-project-tree=tl2070 删迁环境税非断言红；TL1867-1049=负载抖动（3/3 绿在案）——三笔均收口。
- tl2208 cancelled 落账（rx）：v1 设计被推翻，tl2214 替代，勿按旧任务书修。

## 五、装机验收清单（rx/用户）

1. 设置→关于：版本 `1.38.3-20261214-1230`（从 0300 直升无 breaking）
2. **大目录堆叠**（tl2199r2）：NAS 浅目录+`1.程序代码/`（74,489 条）文件夹名逐行排列零叠字、长名换行撑开不重叠、滚动条恢复、进度条/刷新钮照常
3. **跨项目 @ v2**（tl2214）：①@ 绝对路径（含其他项目文件）→内容静默注入（模型可读到）②@ 不存在/非法相对路径→两类明确提示且消息照发 ③@mention/@email/URL 零提示 ④`@D:\` 应有反应（根目录列表注入）
4. **GC 联调**（tl2211/tl2212/tl2213，候 GC 侧挂机实测）：GC 手机展开 stopped 项目不再秒回 503；展开 global 显示真实会话列表（非空）且标题为会话名；desktop.log 零 deprecated key 刷屏
