# Reasonix Fork 桌面版 1.38.3-20270102-0756（包 174 首版）

<!-- claims: a9f8d5b53a,ada74a6104,da142dad7e,2c72b8eaef,059a13e1c3,03e73bc0f9,d1f7538092,659d12aec7,5fdb18e9ce,28b82ed8c7,1c34f057af -->

> 包 174 首版（GC identity 收口批+174 首批）。构建点 `a9f8d5b53a`（三线归一：tl2631 修复线+gofmt/bundle 主线+远端 #158/#159）。上版 1259（构建点 a87245c5b7+撞面修复）后滚合的全部交付面见 claims。

## 主要交付（语义族）

- **tl2631 P1 修复**：档位继承（effort=null）会话发送主路径断（GC 173v3 真机复验不通过）——parseInboxSettings 放行 effort 显式空串+state=inherit（方案 A 单点修），双端破坏即红实证。
- **tl2650/2651**（GC 性能面）：标签/目录并行化+预读移除改同目标在途共享。
- **tl2653**（RX 桌面端）：「未分组」虚拟分组（对照 GC 端，分组头+计数+不落库）。
- **tl2652**（steer 准入判据统一）：共享 admitExactTurnSteer+差异收敛显式参数。
- **tl2586 r1**：发送按钮遮挡状态文案返修（六态图标映射+固定 30px 方形+Tooltip 双行）。
- **tl2654**（筛选下拉向下展开）：四控件换 SettingsSelect+menu 钳制。
- **tl2616**（events 写放大根治重做）：写侧追加复用生产化+大样本临界折叠。
- **PR #157/#159/#158**：Actions 事件切换（fork 限制）+test full 53 失败事件二分收口。

## 候裁决

- tl2485 r2 × tl2507/tl2515 steer 语义矛盾（tl2652 已统一判据实现，语义取舍候定）。
