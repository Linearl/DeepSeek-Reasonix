# Fork v1.38.3-20261201-0131（内部包 · 包132）

- 日期：2026-12-01
- 基线：v1.38.3-20261130-2324（包131）
- 构建：`scripts/build-local-installer.sh`（BUILD_EXIT=0；首次 E1b 拦截=主仓被他会话切至 `wt-tl1901-lab-switch-criterion` 分支，ff 归位 main-v2-stable 后重建过；fork-integrity 857/857）

## 本包内容

### 重构（tl1904 · 1875 附件剥离特性清理，方案B彻底删）

用户 20261201 拍板：实测性价比太低（收益仅磁盘 100MB+/decode/replay 防线三项，且双份 sidecar 架构付出同步成本），**方案B彻底删、不做回迁工具**（存量少量图片失联已接受，转线后完全无副作用）。竞品三问结论：zcode 拿的是 DB 页收益，我方 JSONL 架构没有该项收益。

- **Go 面**（`e44b840773`）：整文件删 5（`attachment_detach.go` / `attachment_migrate.go`+测试 / 迁移桥 / tl1896 测试）；挂点回原状（session_load 删 hydrate、session_events 删 hydrate+3 处 detachedCopy 回 msgs、compact 删 fold detach）；gate 链删（boot / config 字段+setter+render labTier 行+渲染行 / settings 四读写点）。internal+desktop build 0 错。
- **前端面**（`7cf7c67a9c`）：实验室开关卡+迁移区 UI（AttachmentMigrateSection 整函数）+ lab 四注册表（yaml/default/lightKeys/paneRegistry union+白名单）+ tier 三处 + labFlags/settingsViewTypes + bridge 接口与 mock 三方法 + wailsjs 生成物三方法 + App 两处 + 三语 12 键×3 + task562 豁免。全仓残留终扫清零，tsc 0 错。
- **manifest 行号刷新**（`a3be11866d`）：tl1652 行号对账双红随删改刷新（SessionStorageRestartPending 436/835→434/831）。
- **附带**（他会话 tl1901 docs×2 随 ff 并入）：宪法增补 D13 开关终局准入判据 + desktop/AGENTS.md 实验室开关退役判据。

### 验证

agent 全包 334s ok / config 26s ok / tsc 0 错 / 前端全门禁 14/14 / task562 47/47 / config 实验键门禁 / fork-integrity 857/857 / bundle 3446.8≤3447.5（删除后体积反降，棘轮不动）。

## 验收提示

1. 实验室 → 存储组：「附件剥离」开关卡与「存量迁移」区应**消失**（特性退役）；
2. 会话读写/压缩/加载无回归（读写侧行为回到 1875 引入前逐字节一致）；
3. 存量已剥离的少量历史图显示失联=已接受后果（用户 20261201 拍板，转线后彻底无副作用）。

## 关联

- tl1904（清理任务）；1896/1897 历史见包131 notes；决策=autopilot 会话执行（用户 00:42/01:0x steer 链）
