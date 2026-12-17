# WIP-NOTES tl2287 R2（已交付，2026-12-17 留档）

**交付完成**：分支 `fix-tl2287r2`（基线 main-v2-stable tip `8f4eda529c`，未动主线），交付 commit=`4a89cdcb04`（kernel R2 语义改写）+`d46c2cecc5`（破坏即红 P8a/P8b+tl1241 改写）。滚合与 tl 状态由主会话收口（本件不写 tl done、不自行滚合）。

## 改动面（4 文件）
- `desktop/frontend/src/lib/transcriptKernel.ts`：①删 tl1241 measured demotion（restoreLanding 去实测入参——切面遗留/钳制伪影实测不再覆盖 tab 自身锚位记忆）；②correctAnchor `surfaceRestoreFirst` 前移+`restorePullGuard` 加 scope（tl2017 at-bottom-guard/tl2131 bottom-park-guard 对切面恢复首笔校正退出；流式 passive restore 语义 byte 级不变）。replaceSurface 贴底记忆 tail restore 与 R1 landing 豁免**保留**。
- `desktop/frontend/src/lib/useTranscriptKernel.ts`：restoreLanding wrapper 去实测入参（geometry 留给 tl1341 门）。
- `desktop/frontend/src/__tests__/tl2287-tab-switch-instant-landing.test.tsx`：P1–P7 原样保留（R2 兼容）；新增 P8a（demotion 路径）/P8b（guard 路径）破坏即红=钳制伪影形态（切面 scrollTop=入向底 9500）断言恢复 M=4000≠底、零 tail 写、零动画；harness 加 fake block（jsdom 无布局，blockTop 可答）。
- `desktop/frontend/src/__tests__/tl1241-bottom-landing-fix.test.ts`：S2 随语义反转改写（block 锚赢、绝不归 tail）；S2b/S3 去参断言不变；文件头记 R2 反转缘由。

## 终态读数
- tl2287 57/57、tl1241 32/32；定向族批 26 件全绿（tl1939/tl2005 首轮为环境红：扩展名笔误/缺 node_modules，隔离复跑 42/42、21/21 绿）。
- 红证双归因：红① 回加 demotion→P8a 红 5（top=9500 伪影底/anchor=tail/intent=tail=返修1053 形态）P8b 绿；红② 摘 scope→P8b 红 5 P8a 绿；均已回退。
- tsc 门 18 条基线外诊断本件归属=0（全为他人欠账+fresh wt wailsjs 缺失）；静态门 single-scroll-writer/restore-landing-sites 双 OK；vite build exit=0；bundle 10/10 PASS（initial 490.9/500、zh-TW 146.9/148.5）无超线无抬线。

（本文件更早版本=tl1902 留档与重启前 R2 冷恢复锚，重启续接已完成，冷恢复锚内容已被本交付取代。）
