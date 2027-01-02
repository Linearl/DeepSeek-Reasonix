# Reasonix Fork 桌面版 1.38.3-20270103-0010（包 175 首版）

<!-- claims: 46dd3f2123,9448015241,c6f30644df,8ecb865ab6,450c0d380c,5adca8102a,82f2c23174,f8e95f696a,5838572cba,b43df6c5c3,9f158233ef,6cb5a66350,26af1e56d4,43130b5a84,ecee57dea8,50dc7b6904,98b4d0c657,1fc778b717,814fd629e7,f442d06fd1,e8d7ec72da,c919dcc71c,5f3a6af8c2,d72fb2f53c,8a1985146e,92c842446c,e9d8a714b6 -->

> 包 175 首版（引导队列+steer 消费+审批屏障+网关端点+性能与基建批）。构建点 `7df270301c`（六支第三波滚合+合并点门禁：repolint clean（Composer 组合 +9 no-drip 抬）/tsc 0/bundle 9 PASS（组合 520.3/283.2/2759.5 全在线内）/desktop TestTl2401+2491 真跑绿/control 定向 58.6s 绿/servepool 绿；agent 空载轮见下方门禁行）。上版 0756（构建点 a9f8d5b53a）后的全部交付面见 claims（merge SHA 列表，宁全勿缺）。

## 本包主件（六支第三波）

- **tl2679 引导队列语义方案 A**（9448015241）：「加入队列」真排队（durable envelope）拔「按下即当轮注入致 shelf 恒空」根因；「插入当前轮」显式入口走 tl2680 消费层；Task 258 反转 shelf 行+时间戳行+三语。44 用例+三套断言修形。
- **tl2680/tl2485 r3 steer 消费 invocations+徽章**（c6f30644df）：带技能 steer 当轮真展开执行（`env.Invocations` 进 loader，治标否决退役）；SteerPayload Display（用户侧斜杠面）/Text（模型侧组合）分离，事件/回放三处斜杠形态喂徽章契约。control Steer/Inbox 100 PASS+破坏即红×2。
- **tl2681 审批级联屏障 P1**（46dd3f2123）：attended/delegated+ask 模式审批永不转发（tl2602 同语义屏障补齐，ask 有审批无的不对称闭合）；`CascadeSource.LiveResponder` 声明式活应答面（零值 fail-closed）；审批等待上限 60s 独立（超时回退 requireHuman 本地面板；ask 10min 不动）。9 格矩阵钉。
- **tl2677 M 棒 网关 delete-session 端点**（8ecb865ab6）：`POST /p/<virtual-id>/delete-session`（204 回收进 .trash 禁硬删/404/409/501 分型防泄露）；不向 owning serve 转发；与 GC 端 ff2a9c6 分型 Toast 契约对齐。GC 重出包候出包链。
- **tl2672 context usage gauge 增量化**（450c0d380c）：per-message wire-shape 表+controller SWR；bench 155k token 102.6→14.1ms/op（6.6×）、allocs 106×。
- **tl2683 自动验证覆盖率自动生产**（5adca8102a）：`scripts/auto_coverage.py`（--pack/--nums/--override 纯读库）；174 批登记 28.6%（14 件清单口径）/63.6%（库口径）双轨。

## 本包其余滚合（第一/二波，随 claims）

tl2676 P1 大会话 save_bump 治本（miss 20→0/锁等待 777→2ms）、tl2671 级联等待状态条、tl2657 提问导航左移、tl2656/2658/2660-2663/2669/2670/2673-2675 GC 侧与前端件、pr171/pr173 CI 修合流、tl1539 ①段收口与门禁债收口。

## 门禁与验证口径

- 合并点门禁：repolint clean（Composer 组合 +9：2679+2681 前端叠加，no-drip 单文件 -update 代收编 7df270301c；baseline 缝合两处翻车已修复 504d597993/13b607fa01，教训入册）、tsc 0 错误、bundle 9 PASS、desktop TestTl2401/2491（tl.py 新守卫内嵌副本真跑）绿、internal/control 定向 58.6s 绿、servepool 绿。
- internal/agent 空载干净轮（2680 交付注记的负载型 flaky 群复核）：构建前后台在跑，读数见出包台账。
- 176 五件超长测试拆分 PR 出包前定点：2/5（#179/#180 可合，#174-#178 对应 tl2666-2668 未到）——按用户判据整批留 176，不并入本包。

## 上版以来行为变化提示

- 引导消息（steer）带技能时：默认进队列（shelf 可见），「插入当前轮」才当轮展开执行；transcript 中以徽章渲染（不再裸露展开正文）。
- 审批/级联：切询问模式下 attended/delegated 来源的审批不再转发给子会话；等待上限 60s 后回退本地面板人工应答。
- Global 会话左滑删除：网关端补齐 delete-session（此前静默失败），失败分型 Toast，删除进回收桶。
