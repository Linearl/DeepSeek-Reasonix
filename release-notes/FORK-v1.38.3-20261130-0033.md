# Reasonix Fork 桌面版 v1.38.3-20261130-0033 — Release Notes（过程包）

> 基线：包126（v1.38.3-20261129-2306）。
> 构建点：`0033 构建时 HEAD`（本包全部 rx 侧直提，零新分支）。
> <!-- claims: -->
> **Fork 与上游差异全览**：见 [FORK-vs-upstream.md](./FORK-vs-upstream.md)。

## 概览

**tl1870/1871/1852 三件收口包**：任务面板与任务列表工具两实验开关**拆除常开**（关闭态分支与条件量一并删除，入口/工具恒在）、任务面板**项目数据源切换**（按前台会话项目默认+下拉切全局/任意项目+项目库首任务懒创建）、guardian 11 键磁盘存量零实例结案。

## ✨ 本包内容

- **tl1870 两开关拆除常开**（用户拍板「拆净关闭分支只留开启态无条件量」）：Go 侧字段/setter/渲染行/tier renderKeys/boot 门控全删（tasklist 工具无条件注册）；前端 flag/灯/开关渲染行/palette 门控 state 与条件展开/快捷键 enabled/三语开关键全拆；实验室卡仅保留数据库路径配置载体（onKeys 清空）。净删 149 行。
- **tl1871 任务面板项目切换**（设计文档 97 行原案）：打开面板**默认前台会话所在项目**的数据源（activeTab 推导）；toolbar 新增**数据源下拉**（全局+全部项目，三语）；项目态读 `<项目根>/.reasonix/tasklist/tasklist.db`；切换经既有 effect 自动重拉（代号栅栏防错乱）；fixture 环境跳过（harness 零变化）。
- **tl1871 配套·tl.py 懒创建**（1746 Q2 口径落地）：写路径遇新目录自动 `makedirs`+新库补最小 schema（CREATE IF NOT EXISTS，无 DROP 绝不动既有数据）——项目级任务库**首任务自动开库**（实测新库 add/stats 过、全局库回归过）。
- **开关修复随包**（2306 已修未验）：任务列表工具开关「无法切换」——SettingsView 读回四处补齐（写后读回 undefined 致弹回）。
- **tl1852 结案**：guardian 11 键在 `%APPDATA%/reasonix` 整树 141 万文件零实例（双工具交叉验证），无需清理。

## ⬆️ 升级提醒

1. 覆盖安装即可；两开关已从实验室移除（面板/工具**恒开**），存量 `experimental_tasklist_panel/tools` 键由 deprecated 清单承接（加载 WARN 不阻断）。
2. 项目任务库路径 `<项目根>/.reasonix/tasklist/`，首次写任务时自动创建；面板下拉选到未建库的项目会显示「数据库不存在」错误卡（属预期，跑一次 `tl.py --db <路径> add` 即建）。
3. 未验证项：GC 手机端联调（进行中）。

## 📦 安装

覆盖安装 `v1.38.3-20261130-0033`；差异全览见 FORK-vs-upstream.md。
