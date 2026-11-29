# Reasonix Fork 桌面版 v1.38.3-20261129-2306 — Release Notes（过程包）

> 基线：包125（v1.38.3-20261129-2144，构建点 `f32eed7803` 之后主线）。
> 构建点：`2306 构建时 HEAD`（本包全部 rx 侧直提，零新分支）。
> <!-- claims: -->
> **Fork 与上游差异全览**：见 [FORK-vs-upstream.md](./FORK-vs-upstream.md)。

## 概览

**tl1746 二期（双通道）落地 + Global tasklist 数据迁移**：agent 侧获得只读 `tasklist` 查询工具（实验室开关、未稳定默认关），技能 `ll-tasklist-management` 随包自带 `tl.py` 脚本（外部 agent 即拿即用），任务库数据迁至 `.reasonix/tasklist` 脱离 git；附间距三档二次拍板 6/4/2 与 channel_invite 诊断身份补登记。

## ✨ 本包内容

- **agent tasklist 读工具（tl1746 二期双通道）**：`tasklist` 工具（action=show/list/search，**只读**，写永远走 tl.py/技能脚本）——实验室开关 `experimental_tasklist_tools`（**未稳定档默认关**，关=boot 不注册、模型不可见，UIDriver 式门控）；全链接线（config/render/tier/前端 types·bridge·labFlags·灯·渲染行·yaml·三语 locale·562 豁免）。
- **数据迁移（Q2 落地）**：Global tasklist 全量数据（db 快照 1809 行+changelog+备份+xlsx/html）迁 `<workspace>/.reasonix/tasklist`（脱离 git，独立 .git 随迁）；tl.py 默认路径四级候选自动定位（env→workspace→%APPDATA% 兜底→脚本旁）；`tl commit` 在脱离 git 后降级为滚动备份；面板默认路径同步（panel 委托共享 `internal/tasklist` 单源，防双实现漂移）。
- **技能自带脚本**：`ll-tasklist-management` embed 整目录化——`tl.py`+`_tl_lock.py` 随包内置，外部 agent（zcode 等）拿到技能即可运行（SKILL.md 补脚本用法与新路径说明），本机 skills 双写同步。
- **诊断身份补登记**：`channel_invite`（tl1721 交付时漏登的预存红）+ `tasklist`（新开关门控工具）进 `forkCollabToolNames`——boot 诊断身份门禁全绿。
- **间距三档二次拍板 6/4/2**：顶层项目分组间 8→6、项目块间 6→4、会话域任意相邻 5→2（五处+注释同步）。
- **测试面**：Go boot+config 全量、skill 全量（含 ll-tasklist-management 注册断言）、tsc 0 错、task562 47/0、desktop build+vet 绿。

## ⬆️ 升级提醒

1. 覆盖安装即可；**任务库新路径首次由 tl.py/面板自动定位**，无需手工配置（`TL_DIR`/`--db`/面板路径子项覆盖保留）。
2. 旧路径 `docs/reasonix/tasklist/` 的数据已迁出，残留 `tasklist.db`（app 持锁未迁的旧快照）在下次装机重启后弃用。
3. `tasklist` 工具默认关闭——需在 实验室 → 可观测性 开启并重启生效。

## 📦 安装

覆盖安装 `v1.38.3-20261129-2306`；差异全览见 FORK-vs-upstream.md。
