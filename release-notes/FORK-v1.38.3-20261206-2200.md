# FORK-v1.38.3-20261206-2200（内部包）

包142：**分包重构 D/E/F/G 四批全收官（一期）**——session/remote/topic/history/workspace 五域出包+②collab 投递核+③takeover 镜像子系统+④runtime；**回合卡死保险丝**（tl2056 settle 看门狗，今日装机现场实锤缺陷当日修复）+**events 老化治理**（机制+存量归档执行 148MiB）+ CodeQL 候验面+ 体验修复四件。分包二期（binds.go 物理收拢冲刺 tl2065）与实验室四簇（collab/settings/manage/catalog）已交付挂起随包143。

<!-- claims: feat-tl2011,feat-tl2012,feat-tl2013,feat-tl2014,feat-tl2056,feat-tl2059,feat-tl2060,feat-tl2061,feat-tl2064,feat-pkg142-f1w2,feat-pkg142-takeover -->

> 内部包（非 Release）。基线 = 包141 构建点 `35123d38f6`（1111 staged）。范围 17 笔合并/11 支。

## 一、分包重构四批收官（一期，tl1942 主线）

- **D 批 session 域五波**（tl2011）：波1 基础簇 12 件（错误族/基座/trash/lease/planner）+波2 S3a/b 轻簇 10 件+波3a 复筛 4 件+波4 ④runtime R1/R2（wake_arbiter+yielding）+波5 R3-R5a（write_authority/runtime 纯面/events wire）——累计迁 `internal/desktop/session` **≈3,150L（②collab）+12 件（D 基础）**，宿主件三类定性框架落地（Locked 编排/锁内扫描壳/绑定方法=留根铁律），**可机械化出包面穷尽**。
- **E 批 remote 域**（tl2012）：desktopremote 包落地（视图 14 类型+纯叶 9+Tab 类型族+Registry 状态结构 Hooks 16 面）；38 文件终态结算+头号判据入册（**wails 绑定签名类型必须留绑定包**）+W2 泵链簇尝试回退（28 红如实登记，五项解剖产出防重做）。
- **F 批内容域**（tl2013+F1-W2）：topic 基座簇 9 件（HostHooks 13 面）+history 4 件+**workspace 平台族 15 文件整族迁**（GOOS 三平台交叉编译矩阵绿）。
- **G 批收官件**（tl2014+tl2026）：**方法棘轮门禁落地**（check-app-method-ratchet.mjs 基线 2,141 锁定+红绿闭环实测——新增非委托 App 方法即红）+**装配根纯装配实质达成**（app.go 494 行零函数）+SCC 精确口径定谳 299→276（binds.go 物理收拢冲刺 tl2065 已立项排包143 首段，SCC<100 冲刺随二期）。
- 宿主件三类定性框架（Locked 编排/锁内扫描壳/绑定方法）+D14 迁包工具集（scripts/d14-migration/）两件方法论资产随包沉淀。

## 二、回合卡死保险丝（tl2056·P1）

**settle 状态机缺看门狗**（今日装机现场实锤：工具 37.8s 完成有 result_digest 但 state 卡 unknown，48 分钟静默挂死只能重启；同族 TTS toggle 第 2 例——修模式不修形态）：①Go 看门狗 45s（到点 ERROR grep 锚+host 标记+notice 推进，破坏即红双态实测）②持久化失败三处 slog.Error+契约测试③前端「结果待核验」黄牌 DOM 级可区分（data-testid=tool-card-unverified）。agent 包全量 356.4s 零红。

## 三、events 老化治理（装机卡死 I/O 叠加项根治）

- **机制段**（tl2059）：aging lane 两级键（观察档默认关/动作档走 tl1172 L2 原语）+读路径生产链钉（归档态 schema-2 走真实产品链逐字一致）+子目录盲区修复。
- **存量执行**（用户 Aa Ba 确认，rx 退出态）：A 名单 77/77 zstd 归档（215.8MB→60.1MB 3.59×，**释放 148.4MiB**，零跳过零残留）+B 核心 67 slug 回收；校验四层（逐件物化守恒/全量 sha256/Go 产品同版本解码器抽验/沙箱演练先行）。盲区 87 件候下批。

## 四、体验修复四件

- **tl2060 朗读偶现无声**（状态污染族）：根因=tl2022 C 覆盖缺口 desync 形态（入口 resume 被 paused 标志门住漏流态暂停）；修=朗读入口 cancel+无条件 resume+三态复查二次 reset+onstart 3s 超时打点带全状态快照；32 钉+破坏即红双态。
- **tl2061 CDP 调试端口固定化**：本地服务卡单输入框（0=随机默认/1-65535 固定，占用回退随机+WARN）；真机六 boot 实测；**顺手修两真 bug**（cdp-endpoint.txt pending 残留根因+多根候选死 boot 残留值抢先落盘）。
- **tl2064 主题使用率遥测**：beacon 信封加 theme 桶字段（workbench|classic|unknown，boot/daily/counters 全带，复用单通道零新建）；真实通道端到端（3 测试 beacon 204+recent 读回）；≥2 周数据支撑 workbench 砍留决策（classic ≥90% 出砍议案候拍板）。
- **tl2059 随件**：实验键入宪法 IV eventsRotation 卡家族子键。

## 五、随件与门禁

- manifest 符号锚体系首战：滚合冲突合成（tabcore 换位 9+新增 1+anon 盲区 3）+E2 六字段迁入重钉+takeover 两行迁入——行号漂移 churn 六轮史终结后首包零重钉负担。
- integrity 基数 860→**865/865**（tl2059 五锚）→合并树实测多轮绿；棘轮 2,141 锁定零新增 App 方法（全包 17 笔合并仅 takeover 装配闭包 1 件 D14 合规新增）。
- bundle 棘轮 initial raw 3552.0→3553.1（tl2061 实测+1.0 报备）。
- 同包同名函数双分支撞车随件消解（callTabAdoptSessionLease ViaHost 改名，两 seam 宿主归宿核验同一点）。

## 已知事项

- **SCC 276**（299→276，<100 候裁）：binds.go 物理收拢冲刺 **tl2065 已立项排包143 首段**（2,141 方法按域分卷），续段后重测。
- 预存红台账沿用（7 条 desktop+守卫红 2 条 OrderedTopicIDs/TurnTraceCallSites 候换代或退役）+tl1387 2 条+满载 flake 族。
- E 批余量 22 文件候视图受控漂移拍板（包143）；F1 转换器族整批专项（400-500L）候拍板；events 盲区 87 件候下批。
- 实验室四簇（②collab/①catalog/⑤manage/settings）已交付挂起随包143（独立分支门禁全绿）。
