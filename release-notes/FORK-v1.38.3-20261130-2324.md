# Fork v1.38.3-20261130-2324（内部包 · 包131）

- 日期：2026-11-30
- 基线：v1.38.3-20261130-2117（包130）
- 构建：`scripts/build-local-installer.sh`（BUILD_EXIT=0，一次过；fork-integrity 857/857）

## 本包内容

### 修复

- **tl1896 附件剥离致投影失效修复（P1）**（`6cd88b4d14`）：消费侧统一 hydrate + 写侧 root 绝对路径——sidecar 同步纪律首选方案（sidecar 哈希口径零变化、零一次性成本）。
  - **根因①**：写侧 detach 改写了消息内容而 context sidecar（per_msg_hashes / transcript_version）未同步 → 投影校验失败（`stale_projection_serving`）→ 反复 rebuild 失败 → partial fold → 前缀漂移 → 缓存全 miss（20261130 实证：941K tokens 全价重算、上下文 592%）。
  - **根因②**：写侧落盘 root=`"."` 相对进程 cwd，跨路径时 `detach-*.bin` 引用悬空找不到。
  - **修复**：①`detachedCopy` 加 root 参，事件落盘 3 处传 `sessionWorkspaceRoot(sessionPath)`（fold 临时副本不落盘仍传 `"."`）；②JSONL/events 读侧加载**先 hydrate 再进哈希**——内存恒 data URL 形态，sidecar 哈希口径零变化，剥离开关开/关/迁移全兼容（用户口径：「开关只决定怎么存，读取应该都要支持两种形态」）。
  - **验证**：`TestTl1896ReadHydrateSidecarStable`（ref 盘上 load 还原 dataURL + 对照法证明 dataURL/ref 两形态 load 后 digest 一致）；agent 全包 553s ok；fork-integrity 857/857。
  - 连带：tl1897（方案B 写侧 bump+重算）随之废弃已 cancelled（可复活条件=1896 验证不过）。
- **更新提示音长曲截断修复**（`9dd16f38ee`，task678）：`playUpdateChimeSound` 原 `setTimeout(() => ctx.close(), 2000)` 无条件 2 秒关闭 AudioContext，长曲（如 mario）被掐断；close 改按曲长调度 `Math.max(2000, duration/1.25 + 600ms)`，无人/无鼠标事件时也不再截断。task512 66 断言 + task277 38 断言绿。

## 验收提示

1. 重开「附件剥离」开关 → 发大图 → 走多轮/触发压缩：投影不失效（无 `stale_projection_serving`）、sidecar 哈希一致、缓存命中恢复；
2. 更新提示音：触发更新音效，长曲完整播完不被 2 秒掐断。

## 上包遗留（包130 B 组操作卡仍候实测）

写证据门同轮 read→edit 放行 / `get_session_info` filePaths / 附件卡迁移区扫描+执行 / 1875 开关归位。
