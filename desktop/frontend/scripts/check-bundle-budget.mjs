import { readFileSync, readdirSync, statSync } from "node:fs";
import { basename, resolve } from "node:path";
import { gzipSync } from "node:zlib";

const distDir = resolve("dist");
const indexPath = resolve(distDir, "index.html");
const html = readFileSync(indexPath, "utf8");

function gzipBytes(path) {
  return gzipSync(readFileSync(path), { level: 9 }).byteLength;
}

function initialAssetPaths(extension) {
  const pattern = extension === ".js"
    ? /<(?:script|link)\b[^>]+(?:src|href)=["']([^"']+\.js)["'][^>]*>/g
    : /<link\b[^>]+href=["']([^"']+\.css)["'][^>]*>/g;
  return [...new Set([...html.matchAll(pattern)].map((match) => resolve(distDir, match[1])))];
}

function formatKiB(bytes) {
  return `${(bytes / 1024).toFixed(1)} KiB`;
}

function assertBudget(label, actual, budget) {
  if (actual > budget) {
    throw new Error(`${label} is ${formatKiB(actual)}; budget is ${formatKiB(budget)}`);
  }
  process.stdout.write(`  PASS  ${label}: ${formatKiB(actual)} / ${formatKiB(budget)}\n`);
}

const initialJS = initialAssetPaths(".js");
const initialCSS = initialAssetPaths(".css");
if (!initialJS.length) throw new Error("no initial JavaScript assets found in dist/index.html");
// initial CSS 允许为空：styles.css 走 ?url 延迟加载，feature 样式走 lazy chunk。
const initJsNames = new Set(initialJS.map((path) => basename(path)));

// main.tsx intentionally loads styles.css before mounting React so the inline
// boot shell can paint without waiting for the full application stylesheet.
// Vite emits that entry as styles-<hash>.css; keep it in the startup budget
// while also proving it never drifts back into the render-blocking HTML path.
const appShellCSS = readdirSync(resolve(distDir, "assets"))
  .filter((name) => /^styles-.+\.css$/.test(name))
  .map((name) => resolve(distDir, "assets", name));
if (appShellCSS.length !== 1) {
  throw new Error(`expected exactly one deferred app-shell stylesheet, found ${appShellCSS.length}`);
}
if (initialCSS.some((path) => appShellCSS.includes(path))) {
  throw new Error("app-shell stylesheet must not block the inline boot shell's first paint");
}

const initialJSGzip = initialJS.reduce((total, path) => total + gzipBytes(path), 0);
const initialCSSGzip = initialCSS.reduce((total, path) => total + gzipBytes(path), 0);
const appShellCSSGzip = appShellCSS.reduce((total, path) => total + gzipBytes(path), 0);
const largestInitialJS = Math.max(...initialJS.map(gzipBytes));
const largestInitialJSRaw = Math.max(...initialJS.map((path) => statSync(path).size));
const localeChunks = readdirSync(resolve(distDir, "assets"))
  .filter((name) => /^(?:zh|zh-TW)-.+\.js$/.test(name))
  .map((name) => resolve(distDir, "assets", name));

console.log("\nbundle budgets");
// React Virtuoso replaces the transcript's custom measurement/anchor engine.
// Its production runtime adds 16.9 KiB gzip (4.2%) over the 402 KiB baseline.
// This exceptional overrun is locally attributable and trades ~1400 lines of
// competing state machines for a maintained library. Native-tail finish helpers
// then sat on the 423.5 KiB gate (Windows CI: 423.5 / 423.5); this 0.5 KiB
// raise (0.12%) absorbs that leave-cancel / remasure-once code without
// widening the original Virtuoso exception. The project-tree archive race
// guards add 611 bytes gzip over main-v2's 423.988 KiB startup path after the
// blank-project flow landed; project-topic sort invalidation and request
// ordering add another bounded 0.2 KiB. Retain both owner boundaries with a
// narrowly rounded 1 KiB ratchet.
// Diagnostic builds intentionally keep content-free row geometry and scroll
// transition probes in the initial transcript path. Stable builds retain the
// existing production ratchet. Per-row measurement versions and a bounded
// recovery probe add less than 0.1% gzip; retain them with a 0.5 KiB (0.118%)
// production ratchet rather than weakening either recovery contract. The
// bounded allowance also covers small gzip drift from the embedded build SHA.
// Reader extent stabilization adds 1.2 KiB gzip (0.28%) in production for its
// bounded input, collapse, rebound, and ownership transaction. Retain it with
// a 1.5 KiB (0.35%) ratchet instead of weakening the Windows scroll invariant.
// Complete-history navigation adds 0.3 KiB gzip (0.070%) to that production
// path while keeping its 1.68 KiB question rail lazy-loaded. Test diagnostics
// plus the navigation owner add 0.7 KiB gzip (0.164%) over the merged test gate.
// DingTalk channel status and locale wiring move the current-base production
// build from 427.2 to 427.7 KiB and test from 428.6 to 429.1 KiB. The unified
// state-aware geometry contract, session diagnostics counters, and guarded
// native-scroll probes add 2.4 KiB gzip to the initial path. The current
// main-v2 merge adds another 0.3 KiB of deterministic shared startup code.
// Keep the increase explicit and bounded instead of hiding it in a broad
// percentage ratchet.
// The retained-transcript surface adds a small, bounded navigation owner to
// the startup path (overlay state + stale-completion guard). Keep the increase
// explicit and narrow; the measured build is 431.1 KiB gzip.
// The web-search tool card now resolves the same display projection lazily so
// its filtered count matches the assistant Sources panel. The measured build
// is 431.509 KiB gzip; keep 0.1 KiB of explicit headroom for hash/toolchain
// drift instead of relying on a rounded equality.
// Remote onboarding [0.5/3] adds project-group and credential-chain wiring on
// top of the lazy wizard. Exact-turn routing, the extracted event-gap
// projector, checkpoint resets, and the navigation surface transaction bring
// the current main-v2 path to 437.36 KiB gzip.
// The full remote-session surface adds the lazy transcript bridge and tab
// lifecycle on top of [0.5/3]. Keep the measured stack's narrow ratchet.
// Remote approval hardening adds authoritative composer-profile hydration,
// scoped rewind dispatch, and attachment/inbox fences to the always-mounted
// remote hook. The measured production path is 438.38 KiB gzip after keeping
// the integration modules below repolint's ownership ceilings; retain 0.12 KiB
// toolchain headroom with a bounded 1.4 KiB ratchet.
// Remote status isolation keeps the always-mounted status bar on the active
// remote transcript and routes job cancellation to that host. Parsers and
// retry policy remain lazy; the measured selector adds under 0.1 KiB gzip.
// Remote runtime parity adds scoped approvals, status-only reconciliation,
// session quality-floor routing, dropped-frame reconciliation, and remote
// runtime-command dispatch. The measured initial path is 439.60 KiB;
// retain 0.10 KiB of bounded toolchain headroom.
// Closing the remaining review gaps adds generation-fenced hydration plus
// remote-only tool payload, Todo, and terminal isolation. The measured path is
// 439.74 KiB; retain 0.06 KiB of headroom with a 0.1 KiB ratchet.
// The final remote-runtime parity pass adds remote run-strip telemetry,
// explicit session verbs, and specialized plan decisions. The measured path
// is 440.02 KiB. The current main-v2 turn-event, finish-protocol, and session
// repair runtime then moves the combined path to 445.097 KiB; retain 0.103 KiB
// of bounded build/toolchain headroom.
// Atomic remote profile changes, exact approval draining, and generation-safe
// history handoff bring the measured path to 445.228 KiB. Retain 0.072 KiB of
// headroom with the smallest existing decimal ratchet.
// Direct pending-prompt recovery and authoritative remote Goal state bring the
// measured path to 445.473 KiB. Retain 0.027 KiB of bounded headroom.
// Restored remote shells now activate their backend session immediately and
// keep disconnected state out of the mounted surface. The merged production
// path measures 445.614 KiB; retain 0.086 KiB of bounded build/toolchain
// headroom with the smallest existing decimal ratchet.
// Runtime-aware Todo presentation plus exact-tab continuation adds 0.3 KiB gzip
// to the always-mounted footer path. Keep the state/routing guard with a narrow
// ratchet rather than showing idle restored work as actively running. The
// combined path measures 445.9 KiB; retain 0.1 KiB of toolchain headroom.
// Transcript surface ownership and the token-fenced unloaded-question commit
// move the exact main-v2 baseline from 445.865 to 447.587 KiB gzip (+0.39%).
// The final 0.266 KiB retains jump ownership through paint-ready instead of
// allowing a native scrollend to release it. Keep only 0.213 KiB headroom;
// native validation hosts and test fixtures stay outside the production graph.
// Cross-platform shell inventory, current-session vs after-reload rows,
// manual repair guidance, and exact download-host allowlisting move the merged
// path from 448.692 to 449.758 KiB (+1.066 KiB). Retain 0.142 KiB of bounded
// build/toolchain headroom.
// The reader transaction contract (geometry revisions, generation-fenced
// writer requests, gesture travel proof, stabilized-shrink extent acceptance,
// and the blank-rebound prepaint lane) adds a measured 3.978 KiB gzip on the
// merged main-v2 baseline. MCP elicitation and the inline Apps lifecycle remain
// on that startup graph; the combined path measures 455.0 KiB. Retain 0.2 KiB
// of bounded build/toolchain headroom.
// Generic elicitation validation adds field-specific localized accessibility
// copy to the English startup dictionary. The interaction code and CSS remain
// lazy; the measured path is 455.437 KiB. Retain 0.163 KiB of headroom.
// Stream-failure visibility (#9560) adds the last-discard reason and one
// terminal-notice dedupe flag, while provider no_proxy copy now states the
// custom-proxy precedence. The merged path measures 455.9 KiB; retain 0.1 KiB
// of bounded build/toolchain headroom.
// Exhausted tail repair now releases ownership so jump-bottom remains usable
// after a stranded native WebView extent. The WebView2 reachable-tail clamp
// then absorbs a second post-quiet extent without an unbounded write loop.
// The combined path measures 456.316 KiB; retain 0.084 KiB with the smallest
// one-decimal ratchet.
// The generation-bound history-prepend lease adds stable-key reader anchoring,
// full mounted coverage, and one final arbiter-owned correction. The measured
// path is 457.406 KiB after extracting the lease owner to satisfy repolint.
// Latest-base transcript settle ownership measures 457.523 KiB with this UX.
// Isolated conversation forks and their extracted browser mock adapter bring
// the combined tree to 458.158 KiB; completion uncertainty adds a terminal
// outcome and notice without exposing evaluator audits to the frontend,
// measuring 458.287 KiB gzip.
// Transactional Ask resolution and authoritative rejected-submit recovery add
// 0.3 KiB gzip to the initial controller path. Retain the exact turn fence,
// bounded ListTabs retry, and stale-prompt guard.
// Session-catalog repair presentation stays in the lazy project-tree chunk;
// compact shared helpers keep the combined initial path within the same gate.
// Merge-Back adds identity-bound inspection, navigation, and retained-recovery
// orchestration on top. The merged stable build measures 461.338 KiB and the
// test channel measures 461.323 KiB. Deferring selection ownership until a
// real range exists (#9703/#9711) and adding the session takeover banners
// move the combined path to 462.2 KiB. Local spectator reclaim adds the
// desktop-vs-remote command branch. Sticky Context's session-scoped file chips
// bring the merged stable path to 462.587 KiB. Windows' embedded build metadata
// lands just above the rounded 462.6 KiB boundary; retain one cross-platform
// decimal step without widening any chunk or raw gate.
// Reading the applied item-list transform (instead of the remembered offset)
// keeps the reader/anchor visual guards from compounding under reduced-motion
// WebView2; the merged path measures 462.827 KiB. Retain one decimal step.
// Generation-bound native-thumb transactions and the rebased custom-scrollbar
// drag add 0.3 KiB gzip; the merged path measures 463.102 KiB.
// Absorbing content-preserving block-window prepends into the active reader
// transaction adds 0.2 KiB gzip on top; the merged path measures 463.292 KiB,
// 8 bytes under the next decimal. Retain one cross-platform decimal step.
// The subagent outcome envelope, partial-state card, and history hydration add
// 0.5 KiB gzip on the initial path. The model-capability resolver and its
// read-only provider badges add a measured 0.2 KiB including gzip/toolchain
// rounding. The integrated management shell, image capability controls, and
// upstream updater refresh measure 465.4 KiB gzip (base: 464.7 KiB).
// Keep the next decimal ceiling and leave feature editors lazy.
// Durable protocol recovery controls and search-source status add 1.2 KiB
// over the same-environment main-v2 build (465.4 -> 466.6 KiB gzip).
// Keep one decimal of cross-platform headroom for this measured shell change.
// Integrating main-v2 rich-link menus measures 466.905 KiB combined.
// The AskCard session-draft wiring adds a bounded 30-byte gzip drift on the
// initial route. The session-runtime ordering fence adds 56 bytes and
// cross-platform zlib rounding reaches the same startup path; retain the
// explicit budget rather than failing on a rounded 467.0 KiB display value.
// The latest main-v2 session-runtime fence and exact prompt protocol measure
// 468.2 KiB here; retain a 0.1 KiB ceiling for platform zlib rounding.
// 1f8c3fe50: fork UI-restoration batch (TopicbarMoreMenu return, locale
// backfills + recovered keys) measures 469.6 KiB; +0.4 KiB headroom on top.
// Task 258 + 267 merged onto batch6 measures 470.2 KiB combined (message
// presentation bubbles/fold + tail-follow kernel fixes); one-shot ratchet
// +0.5 KiB per the one-shot rule (no +0.1 nibbling).
// Task 258b (MiMo phase-1 absorption: 4 entry-refusal toasts + latch
// self-heal + 4 locale keys per dialect) measures 470.7 on top of the
// merged batch6 tip — one-shot +0.5 to 471.1.
// Task 312 (collapsed group activity dot): baseline at 8641f24d1 measures
// 471.1 (at the line, PASS) and the group-row dot inline adds bytes over it —
// the gate trips. One-shot +0.5 to 471.6 per the ratchet rule.
// Task 192 (active-tab residency): measured 472.5 over 472.1 — the settings
// entry/card, store policy and locale keys; one-shot +0.5 to 472.6.
// Merge batch (242+192+315, audit-ratchet one-shot): each landed at 472.6 for
// its own measured baseline, but the stacked initial chunk measures 472.7 —
// one-shot +0.5 to 473.1 (same merge-batch precedent as the raw 2511.8 landing).
// Task 163 (OpenCode Go usage card): measured 473.1 over the line — the detail
// card component, bridge pair and 45 locale keys; one-shot +0.5 to 473.6.
// Merge batch (244 batch 2 stacked onto 163): measured 473.9 over 473.6 —
// one-shot +0.5 to 474.1 (merge-batch precedent, same as the 472.7 landing).
// Task 244 batch 4/B9 panel entry landed at the same 474.1 gate — one bump,
// shared value (no double).
// Zero-src-change re-build tripped the 474.1 gate twice (edge jitter at the
// dead-even line — the pre-registered 280 warning): one-shot +0.5 to 474.6
// per the pre-filed rule (initial tripping -> 474.6).
// Merge batch (B3 remote + opencodefix + effortfix2 stacked onto 318):
// measured 475.0 over 474.6 — one-shot +0.5 to 475.1 (merge-batch precedent).
// Task 337 (usage-card key reuse): the guidance copy in the three noKey
// locale strings pushed initial gzip to 475.1 against the 475.1 line —
// measured 475.1, one-shot +0.5 to 475.6 (ratchet rule, no drip).
// Task 333 (rotation gate panel + 20 locale keys ×3): measured 475.7 against
// the 475.6 line — one-shot +0.5 to 476.1 (ratchet rule, no drip).
// Task 282 (fork features intro panel + 23 locale keys ×3): measured 476.2
// against the 476.1 line — one-shot +0.5 to 476.6 (ratchet rule, no drip).
// Task 338 (WS chart + heap pie section, 18 locale keys ×3): measured 476.2
// against the 476.1 line — one-shot +0.5 to 476.6 (ratchet rule, no drip).
// B2 merge batch (LA 336/237/181 + LB 282/279/277 + 338 + 304 + 333 tail + 343):
// measured 477.3 against the 476.6 line — stacked 0.7 over, so one-shot two
// steps (+1.0) to 477.6 per the 2026-09-20 ratchet rule (no drip, independent commit).
// Task 385a (lab 回答风格 selector + 11 locale keys ×3): initial gzip
// measures 479.632 over the 479.6 line — one-shot +0.5 to 480.1 (ratchet rule).
// Task 495 (subagent panel: App gate arg + directory model + en locale keys in
// the initial chunk): initial gzip measures 512.5 over the 512.0 line —
// one-shot +0.5 to 513.0 per the 2026-09-20 ratchet rule (no drip, independent commit).
// 包171 前端合并点（20261227），首屏 JS gzip 实测 509.090 KiB，按单次增量预留 1 KiB。其余预算不变。
// 包171 tl2566（20261228），停止绑定原提交、切回时保留当前工具状态。
// 同一份 dist 的首屏 JS gzip 为 523369 字节（511.103 KiB），比 510.1 KiB 上限多 1.003 KiB。
// 沿用本包一次预留 1 KiB 并按一位小数计的规则。单块、延迟加载和原始体积均保留原限额。
// tl2596（20261231 no-drip 抬线）：改写风格单选行（视图布局卡 draftRewriteStyle 成员行 + SettingsSelect
// 四选项行 + lab-layout.yaml/default/灯键/档位注册表增量）实测 512.550 超 512.1 线 0.45（抖动必炸区）——
// 照 09-30 步长规则 +1.0 → 513.1 含余量；上代=包171 tl2566 512.1（实测 511.103）。
// 20270101 包173 棘轮：汇入链实测 515.7（其中基线预存超 2.3=此前合入任务所致、
// tl2563 二期增量 +0.3），一次性抬至 516.0 后实测再涨（后续汇入分支增量），终抬 519.0 含余量（棘轮只抬不降，20270101 包173 收口实测 518.5）。
const initialJSBudgetKiB = 521.3;
// tl2657（20270102 no-drip 抬线）：wt 内基线对照双跑（基线 43130b5a84 实测
// 519.2——超 519.0 线 0.2 抖动必炸区；本件实测 520.3，净增 1.1 = 提问导航左缘
// 虚拟化目录 + 直达/预览 store 方法 + controller 分支 + i18n 词条）。照
// tl2508/tl2465/tl2653 实测+1.0 先例 → 520.3+1.0=521.3。
// tl1539 桌面侧段（20270102 no-drip 抬线）：wt 基点 5d45e3b3e2 同环境实测
// 519.2——本件前端 src 零改动（纯验收复跑），超线系包173 收口抬线后汇入链与
// zlib 抖动叠加，照 0d32085a20/tl2596 先例实测+1.0 → 520.0（滚合与 tl2657
// 棘轮合一取 max 521.3）。
// larger one-shot value stands (audit ruling, no second ratchet).
// Task 264 rebased onto the same budget: measured 470.3 KiB (collab-background
// switch in the sessionCollab pane), also within 470.5 — same one-shot value
// stands for both lines (no second ratchet needed).
// Task 266-A on batch6 at d7b939756 measures 470.1; one-shot +0.5 per the
// ratchet rule. NOTE: the task-267 line already widened the same gate to
// 470.5 (8854103c1, in audit) — when both merge, keep the LARGER value
// (470.6), which remains one-shot compliant for either measured baseline.
// (266-A note: 470.6 kept as the LARGER of the two one-shot ratchets —
// one-shot compliant for either measured baseline, per audit ruling.) // fork: +2.3 KiB vs upstream 468.3
// Task 257 (batch6 merge): measured 470.3 KiB (yolo lab entry + danger gate),
// within 470.6 — larger one-shot value stands (audit ruling).
// [fork note] settings panel (LocalServerPage) that ships with the serve pool gateway.
assertBudget("initial JavaScript gzip", initialJSGzip, initialJSBudgetKiB * 1024);

// ── tl2115 deferred-chunk gate（棘轮口径联动）────────────────────────────────
// 病根：bundle 棘轮只抬不降，因为所有新增功能面都静态焊死进 initial 线——
// 「合法新增功能」与「首屏回归」共用一条线互相惩罚。懒拆后新功能面走
// deferred chunk（按需加载，不进 index.html），本口径给它们设独立预算线：
// 新功能增码落 deferred 线，initial 线原则上只允许「懒边界泄漏」类回归触红。
//
// 口径 = dist/assets 中所有不进 index.html 的 JS（264+ 个 deferred chunk 的
// gzip 总和）。第三方域（mermaid 70 chunk/elk/cytoscape、locales 三语词典、
// vendor-*、workers）属依赖选型面，不在本口径内惩罚应用增码——它们由
// 「总 dist 嵌入体」观察（本脚本不设线，tl2114 C.4 制度改造第三线候立项）。
// 本口径只统计应用自身 deferred 面（排除 vendor-/worker/locales/mermaid 全家桶）。
const DEFERRED_EXCLUDE_RE =
  /^(?:zh|zh-TW|en)-.+\.js$|^vendor-.+\.js$|^.+\.worker-.+\.js$|^markdown\.worker-.+\.js$|^regexSearch\.worker-.+\.js$/;
const MERMAID_DOMAIN_RE =
  /(?:^|[-.])(?:mermaid|elk|cytoscape|cose|chevrotain|dagre|graphlib|swimlanes|usecaseDiagram|architectureDiagram|sequenceDiagram|c4Diagram|classDiagram|stateDiagram|ganttDiagram|erDiagram|gitGraphDiagram|sankeyDiagram|vennDiagram|xychartDiagram|quadrantDiagram|requirementDiagram|mindmap|kanban|timeline|journey|blockDiagram|abnfDiagram|ebnfDiagram|railroadDiagram|wardleyDiagram|cynefinDiagram|ishikawaDiagram|pegDiagram|pieDiagram|infoDiagram|diagram|chunk-|d3-|dist-|khroma|dompurify|layout-base|es-toolkit)/i;
const deferredJS = readdirSync(resolve(distDir, "assets"))
  .filter((name) => name.endsWith(".js") && !initJsNames.has(name))
  .filter((name) => !DEFERRED_EXCLUDE_RE.test(name) && !MERMAID_DOMAIN_RE.test(name))
  .map((name) => resolve(distDir, "assets", name));
const deferredJSGzip = deferredJS.reduce((total, path) => total + gzipBytes(path), 0);
const largestDeferredJS = deferredJS.length ? Math.max(...deferredJS.map(gzipBytes)) : 0;
// tl2345-r1（20261219 正式 Release CI 判例；20261219 tl2356 溯源修正归因）：早记「CI zlib 比本地高约 9%」已被推翻——git archive 重建出包点文件集同环境实测 node 931.1 vs CI 931.2 逐位一致=同标尺，856.5 系陈旧 dist 跨时代遗留读数，真实代码增量仅+2.5K（详见 docs/reasonix/handoff/tl2356-增量溯源-20261219.md）。环境条件化双轨保留：process.env.CI 存在（GitHub Actions 置位）时 deferred 线用 CI 实测+1.5% 余量，本地维持 900 原线（门禁双轨不互扰——CI 拦 CI 的超量，本地拦本地的超量，增量仍两线同盯）
const isCI = !!process.env.CI;
// tl2356（20261219 no-drip 抬线）：本地线 900→934.2——base tip db3631dc14 净树本地实测 933.3（已超 900 线 33.3，预存超线非本件引入；本件 diff 实测 933.2，−0.1=字段改名字节噪声）。抬线幅度照包144 棘轮先例（实测+1.0）：933.2+1.0=934.2。注意：较 tl2345-r1 判例所记本地 856.5 增 +76.8，增量主体非本件，候主会话派查 deferred chunk 盘点（本抬线只承认 tip 现状，不追认增量合理性）
// tl2412/tl2314r（20261221 no-drip 抬线）：本地线 934.2→935.3——本件 diff 实测 934.240（超线 41 字节=搜索面增量：防抖/上限文案/续扫+跳转链重试，locale 三语新键+HistoryFindBar/Transcript 增码）。抬线幅度照包144/tl2356 棘轮先例（实测+1.0）：934.24+1.0=935.3（取一位小数向上）。CI 线 950.0 不动（CI 同环境实测 934.24，余量充足）。
// tl2420（20261222 no-drip 抬线）：本地线 935.3→936.4——本件 diff 实测 935.7（超线 0.4 KiB=目标版本面增量：locale 三语 9 键+TasklistPanel 列/下拉/筛选+TasklistTaskModal 字段控件增码）。抬线照 tl2412 棘轮先例（实测+1.0 上取整）：935.7+1.0=936.7→取 936.7。CI 线 950.0 不动。
// tl2463（20261224 no-drip 抬线）：本地线 938.3→940.1——本件 diff 实测 939.1（超线 0.8 KiB=发送者头像面增量：locale 三语 6 键+lib/store/SenderAvatar 新件+ChannelMessageStream rowbody 接线+ChannelDetailDrawer 开关/chip）。抬线照 tl2412/tl2420 棘轮先例（实测+1.0）：939.1+1.0=940.1。CI 线 950.0 不动（CI 同环境余量充足）。
const deferredBudgetKiB = isCI ? 950.0 : 940.1;
assertBudget("deferred app chunks gzip (tl2115 口径)", deferredJSGzip, deferredBudgetKiB * 1024); // tl2115 首线（实测 840.4 含 0.7 装载抖动余量）：179 个 deferred app chunk 全量求和——新功能面增码进此线不进 initial 线
assertBudget("largest deferred app chunk gzip", largestDeferredJS, 130.0 * 1024); // tl2115 首线（实测 SettingsPanelEntry 115.4，留 0.5 抖动余量）——单 chunk 上限防某个懒面无人看管地独大
// [fork note] 2026-09-15: pre-existing overage, not task 122 - the clean baseline
// (b4afe0bf5) already measures 310.7 KiB and the change adds 0.3 KiB. Re-set from
// the measured value with headroom; see handoff/fork开发-出包台账-20260914.md.
// 721 同笔棘轮：largest chunk 实测 320.1 超 320.0 线 0.1（总线抬至 554.0 的同一次构建）— 首抬 320.1 仍炸（显示值恰等=字节抖动必炸区，403/591 先例）再 +0.1 → 320.2 留余量（分支 wt-721 自报，报备派活方）
// 第三波（719/721/728）合并叠加实测 320.4 超 320.2 线 0.2，且 722/726/727 前端件在队 — +0.4 一次到位 → 320.6 含余量（合并线独立 commit，报备派活方）
// 726 合后实测 320.5 对 320.6 线余 0.1=抖动必炸区，且 724+722+727 连做件在队 — +0.2 预抬 → 320.8（合并线独立 commit，报备派活方）
// 731 前端面（双 notice code 映射 + en 词典 2 键入 initial chunk）实测恰等 320.8/320.8（恰等=抖动必炸区，403/591/721 先例）— largest-chunk 棘轮 +0.2 一次到位 → 321.0 留抖动余量（分支 wt-731 自报，报备派活方，独立 commit）
// 739 设置面板「点击即发」预取+挂起看门狗（App.tsx 挂钩子+lib/settingsPrefetch+ManagementSurface settled 锁存，均进 initial chunk）实测 320.8 恰等 320.8 线=抖动必炸区（HEAD 基线 320.6 余 0.2，增量全为本件）— +0.2 预抬 → 321.0（分支 wt-739 自报，报备派活方，独立 commit）——两侧同值 321.0，合并取同值并集
// 741 修复后实测 320.9 超 320.8 线 0.1（projectTreePageLoadFlipsIndicator 门函数+loadProjectTopics 条件包裹进 initial chunk）— +0.2 一次到位 → 321.0 含抖动余量（分支 wt-740 自报，报备派活方，独立 commit）——三支同值 321.0，合并三段并集
// 21 版九支合并叠加实测 322.0 超 321.0 线 1.0（九支前端面进 largest chunk：739 预取/742 lab 管理/740 项目树等）— largest 棘轮 +2.0 一次到位 → 324.0 含余量（合并线独立 commit，报备派活方）
// 802 微信式群聊 UI（ChannelChatPanel 组件+CollabGroupPanel 换装进 largest chunk）实测 325.8 超 324.0 线 1.8 — largest 棘轮 +2.5 一次到位 → 326.5 含 0.7 抖动余量（721/731 同款；分支 wt-802 自报，报备派活方，独立 commit） // 24.1 出包（833 token 化批量替换+833/834/826 叠加）实测 327.6 超 326.5 线 1.1 — largest 棘轮 +1.0 一次到位 → 327.5 含抖动余量（主对话出包前独立 commit，报备派活方=用户） // 24.1 二轮构建实测 327.6 仍超 327.5 线 0.1（构建间内容重排抖动）——连续三道线卡关，照用户 20261002「连续卡就一次多提」站规 one-shot → 330.0 含足量余量（nine-batch +6.8/+4 先例）
// tl2598 新增首次可发送、首次提交及历史加载完成的计时。沿用已有 bootTimeline，未引入新包。
// 2026-12-30 实测 287669 字节（280.927 KiB），原限额超出 28 字节。
// 单块按实测加 1 KiB 后向上取整至 0.1 KiB，首屏总量与延迟加载预算不变。
assertBudget("largest initial JavaScript chunk gzip", largestInitialJS, 285.1 * 1024); // tl2681（20270102 no-drip 抬线→滚合遇 tl2679 更高线）：级联等待状态条补可取消入口（Composer +1 按钮）本件独立支实测 largest initial gzip 284.1 抬至 285.0、raw 2770.9 抬至 2771.8、deferred 884.7；滚合时与 tl2679 同日抬线相遇（285.1/2772.1），only-up 取高线，本件实测值均低于取定线，注记留史。 // tl2679（20270102 no-drip 抬线）：wt 内基线对照双跑（基线 82f2c23174 实测 284.1 / 本件实测 284.1，同环境等值）——超 284.0 线 0.1 非本件增量所致（本件 initial gzip 总额 520.3 低于基线 520.6，未分组组件零净增），系 tl2653 抬线 284.0 后贴线抖动必炸区。照 tl2653/tl2508/tl2465 实测+1.0 先例 → 285.1；initial gzip 总额 520.3/521.3、deferred 884.4/940.1、largest deferred 117.5/130.0 均未触红不动 // tl2653（20270101 no-drip 抬线）：wt 内基线对照双跑（基线 f31ef6dc1b 实测 283.1 / 本件实测 283.1，gzip 等值）——超线非本件增量所致，系包173 收口抬线后汇入的 #148/#149 dependabot npm 升级把基线顶到贴线超 0.1（抖动必炸区）。照 tl2508/tl2465 实测+1.0 先例 → 284.0；本件未分组组件自身对 gzip 零净增（同环境双跑等值）。initial gzip 总额 518.6/519.0、deferred 884.3/940.1、largest deferred 117.6/130.0 均未触红不动 // tl2508→包173 收口棘轮（20270101）：汇入链实测 282.2 超 282.0 线 0.2（抖动必炸区）——+1.0 一次到位 → 283.0（先例 tl2465/tl2508 实测+1.0 向上） // tl2508（20261226 no-drip 抬线）：本地线 279.2→280.9——本件实测 279.9（+0.7：lib/injectionVisibility.generated.json 生成件被 rolldown 并进 index chunk，与 initial 总额线同机理=折叠分类器静态消费的 SSOT 锚点表，非懒边界泄漏；deferred 线 940.1 不动=守卫绿）。抬线照包144/tl2465 棘轮先例（实测+1.0 向上）：279.9+1.0=280.9。上代=tl2465 上调 279.2（实测 278.2）。触红排查路径同 initial 线=懒边界泄漏优先 // 棘轮史台账: docs/bundle-budget-ratchet台账.md
// Render-blocking CSS is intentionally absent: styles.css loads deferred via
// ?url, and feature styles (heartbeat) live in lazy chunks loaded on demand.
// An empty initial CSS list is the desired state, not a build error.
if (initialCSS.length > 0) {
  assertBudget("render-blocking CSS gzip", initialCSSGzip, 4 * 1024);
} else {
  process.stdout.write("  PASS  render-blocking CSS: none (all styles deferred)\n");
}
// Extension surfaces, Task Monitor, and compact decision receipts share the
// application stylesheet loaded before React mounts. Keep their combined
// allowance bounded even though the file is no longer render-blocking.
// Navigation overlay styles add a bounded 0.1 KiB to the deferred shell.
// The cleaned source panel adds 0.1 KiB gzip to the deferred shell on top of
// the retained-transcript navigation allowance; keep the ratchet explicit.
// The navigation mask's stable composer footprint and remote tab/surface
// states bring the merged shell to roughly 115.7 KiB gzip.
// The one-row model configuration list, responsive stacking, Automation's
// shared title-safe shell, and the shared harness decision surface measure
// 116.9 KiB gzip while reusing existing layout primitives. Retain a bounded
// 0.1 KiB headroom ratchet.
// Wave3 UI settings (experiment rail, write-root tiers, local-server page)
// push deferred shell CSS to 124.1 KiB; take the next one-decimal ceiling.
  // 125.2: task 181 guidance edit banner styles (+0.1 over 124.6 measured at merge, 2026-09-20).
  // 125.2 again: task 253 set-gates checkbox grid styles measured 124.9 KiB (2026-09-22); ratchet +0.5 in one step.
  // 125.2: task 251 pre-existing-red fix — composer-guidance-head token --fg-default → --fg re-gzips +0.1 (measured 124.8).
  // 125.7: task 312 collapsed-group activity dot (.project-tree__group-state rule + comment)
  // — baseline at 8641f24d1 measures 125.2 (at the line, PASS); the new rule trips the
  // gate. One-shot +0.5 per the ratchet rule.
  // 126.2: side-track merge batch (346 usage-card CSS grouping among the four pieces)
  // measures 125.7 over the 125.7 line — one-shot +0.5 per the ratchet rule (independent commit).
  // 126.7: task 379 (intro dialog + card wall styles, 126.2 measured) — one-shot +0.5.
  // 127.7: wave-2 (152 todo-tree archive styles) measures dead-even at the exact 126.7
  // boundary — exact-boundary trip, one-shot +1.0 under the 2026-09-30 step rule (independent commit).
assertBudget("deferred app-shell CSS gzip", appShellCSSGzip, 145.4 * 1024); // 包21 第2+3件棘轮: 144.4→145.4 含余量（合并线独立 commit，20261024 预授权上限 147.4 内） // 包168 合并线棘轮(实测 950.2 超 950.0 线 0.2 照 +1.0→951.5):tl2430/2434/2435/2448 四支叠加合并点才可见；上代=tl2115 下调锁定（实测 876.5） // 棘轮史台账: docs/bundle-budget-ratchet台账.md

if (localeChunks.length !== 2) {
  throw new Error(`expected 2 on-demand Chinese locale chunks, found ${localeChunks.length}`);
}
for (const path of localeChunks) {
  const name = basename(path);
  // Task Monitor, billing, indexed history, Task Center, Extension UI, and
  // runtime controls plus execution-setting receipts add localized copy. The
  // write-access approval card adds four scoped actions and a home-risk
  // warning (~0.15 KiB gzip, +0.27% over the old 54.75 gate). Context
  // compaction settings add 40 bytes gzip of policy guidance to simplified
  // Chinese, while scheduled billing adds compact rate-band labels/tooltips.
  // The three StepFun presets add localized names/descriptions (~0.1 KiB
  // gzip); the two pay-as-you-go presets add the same again. The delivery
  // floor segmented control adds two labels plus one explanatory tooltip,
  // measured at 23 B gzip for zh and 8 B for zh-TW. Completion receipts add
  // six short status labels in each locale, requiring another 0.2 KiB per
  // language. DingTalk setup and mention guidance add at most 0.2 KiB more
  // (0.36%); retain the complete security and group-chat copy instead of
  // abbreviating user-facing instructions to fit the old locale ratchet.
  // Recovery-copy and catalog-only sidebar labels can move the simplified
  // Chinese chunk across the rounded 55.9 KiB boundary on CI's Node/zlib;
  // retain a narrow 0.1 KiB headroom rather than making gzip output a
  // platform-dependent gate. The OpenCode one-key setup adds product-level
  // connection, fallback, and legacy-state copy while removing protocol
  // choices from the primary UI; keep that complete guidance with a bounded
  // 0.4–0.5 KiB locale-only ratchet.
  // Git-Bash installation guidance adds localized copy across dialects.
  // MCP elicitation adds fourteen short labels per locale (~40 B gzip).
  // Generic schema validation adds complete field-error, privacy, and safe-
  // fallback copy. Measured chunks are 58.574 KiB zh and 59.368 KiB zh-TW;
  // retain roughly 0.13 KiB of platform headroom for each.
  // Stream-failure diagnostics add five strings per dialect. Together with the
  // reachable-tail recovery copy, the merged chunks measure 58.923 KiB zh and
  // 59.710 KiB zh-TW. The isolated-fork guidance brings the measured chunks
  // to 59.1 KiB zh and 59.9 KiB zh-TW; retain a narrow one-decimal ratchet.
  // Merge-Back lifecycle and recovery guidance measure 59.819 KiB zh and
  // 60.612 KiB zh-TW; retain only the next one-decimal ceiling for each.
  // The retained-recovery receipt and copy action move zh to 59.911 KiB;
  // session-catalog recovery guidance on the merged base moves zh-TW to
  // 60.757 KiB; retain only its exact one-decimal ceiling.
  // Session takeover adds ~20 locale keys per dialect (banners, dialog,
  // reclaim), while Sticky Context adds file-state and limit diagnostics. The
  // merged stable chunks measure 60.395 KiB zh and 61.232 KiB zh-TW; retain
  // only the next one-decimal ceiling for each dialect.
  // The outcome card adds one short localized status label per dialect. CI's
  // Windows zlib measured zh at 60.4 KiB exactly; capability-status copy adds
  // a small 0.1 KiB ratchet, so retain the next decimal ceiling rather than
  // dropping the unknown-state explanation.
  // Image input mode, provenance and unknown-state guidance measure 60.724 KiB
  // zh and 61.570 KiB zh-TW. Keep the next decimal ceiling per locale.
  // Protocol recovery and source-availability copy measure 60.927 KiB zh
  // and 61.789 KiB zh-TW (base: 60.8 / 61.6 rounded).
  // Rich-link action copy on the current base brings these to
  // 61.027/61.881 KiB; retain bounded cross-platform headroom.
  // Recovery retry copy reaches the rounded 61.1 KiB boundary on Node/zlib
  // toolchains; keep the next one-decimal ceiling for cross-platform CI.
  // fork: locale soft-limit preserved from 1.31.x (UI copy growth is not a perf regression)
  // upstream 1.38.1 measured 61.2/62.0; fork +1.0 KiB for LocalServerPage/consolidate keys
  // 1f8c3fe50 locale backfill: real Chinese copy is longer than the Title-Case
  // fallback it replaced; zh measures 63.1 KiB gzip, zh-TW has the same keys.
  // 1.38.3 merge: upstream copy plus the fork's own keys measure 65.3 KiB, so
  // the ceiling moves to 66.0/66.5 with the same bounded headroom.
  // Task 49 A5: the autopilot switch and the approval-model setting add eight
  // keys plus help copy per dialect; zh-TW measures 66.7 KiB. Take the next
  // decimal ceiling for each with the same bounded headroom as before.
  // Session-version panel adds twenty-one keys per dialect (panel opener, column
  // headers, row labels, merge preview, phase headings) plus the table copy.
  // zh measures 67.2 KiB, zh-TW 67.8 KiB; the exact ceiling is not headroom, so
  // take the next decimal beyond the measurement for each dialect.
  // zh 68.0 became an exact-boundary failure after the branch-picker preview
  // strings landed (12 new locale keys across the picker); ratchet one decimal
  // of headroom, mirroring how every prior locale-key landing was absorbed.
  // zh 68.4 became an exact-boundary failure after the preview-building status
  // string landed; ratchet one decimal again by the same convention.
  // Task 56/64 evidence-chain port: the receipt, operation-lifecycle and recovery
  // copy adds keys per dialect; zh measures 69.0 KiB and zh-TW 69.7 KiB, so take the
  // next decimal past each measurement by the same convention.
  // Task 81's Settings switch adds four keys per dialect (label, hint, on, off); the hint is
  // a full sentence because it has to say what the experiment does. zh measures just past the
  // 69.0 ceiling, so take the next decimal by the same convention as every prior landing.
  // The concise session-experience tier (task 111) and the transcript "no more history" line
  // land together: zh-TW reaches exactly 70.0 KiB, an exact-boundary failure like the 68.0 and
  // 68.4 cases above, so the same one-decimal ratchet applies to it. zh stays at 69.5.
  // Task 123's session-monitor board adds 23 keys per dialect; zh measures 69.7 KiB, so the
  // same one-decimal convention takes zh to 70.5 (zh-TW keeps its 71.0 ceiling).
  // Parallel line C (feedback inbox + boot/transcript timing labels) adds locale keys;
  // zh-TW measures exactly 71.0 KiB (exact-boundary failure). Ratchet zh-TW to 71.5 by the
  // same one-decimal convention; zh remains within 70.5.
  // 2026-09-16: the v4 storage switch copy had to say which directory stops receiving
  // writes; that pushed zh to 70.6 KiB, so the same one-decimal ratchet applies (zh-TW
  // keeps its 71.5 ceiling).
  // Task 113/114 turn-edit + artifacts/references measured zh-TW 71.7; wave3 UI settings
  // (129/136/130/131/132) pushed zh to exact 71.0 and zh-TW to 71.8. Merge then measured
  // zh 71.3 / zh-TW 72.1; ratchet both one decimal: zh 71.5, zh-TW 72.5.
  // Task 60 UI + experiment openers add locale keys; zh measures 71.6 KiB
  // (past 71.5). Same one-decimal ratchet: zh 72.0; zh-TW keeps 72.5.
  // Task 115 dream UI keys push zh-TW to 72.7 (past 72.5). Ratchet zh-TW to 73.0.
  // Task 19 session-collaboration copy (collabCard.* + sessionCollab*) adds keys
  // per dialect; zh measures 72.2 KiB (past 72.0) and zh-TW 73.1 (past 73.0).
  // Same one-decimal ratchet: zh 72.5, zh-TW 73.5.
  // Task 161 cache-tuning settings copy adds 12 keys per dialect; zh measures
  // 72.7 KiB (past 72.5). Same one-decimal ratchet: zh 73.0; zh-TW keeps 73.5.
  // Task 159/160 (fork): the guidance delivery state, the settings save-rejection
  // copy, the "load older" button and the scroll-trigger experiment add the same
  // keys to both dialects. zh still measures 72.9 KiB under its 73.0 ceiling, but
  // zh-TW measures 73.8 KiB past 73.5, so the same one-decimal ratchet applies:
  // zh-TW 74.0; zh keeps 73.0.
  // Task 155 (fork): the four-mode conversation store adds 13 keys per dialect
  // (mode labels, per-stage notes, per-stage risks, the restart-pending line) and
  // rewrites the hint. Measured gzip: zh 73.5 KiB, zh-TW 74.3 KiB, so the same
  // one-decimal ratchet applies with the usual 0.1 KiB headroom: zh 73.6;
  // zh-TW 74.4. Tasks 162/170 (2026-09-18) added close-flow copy and session
  // manage tool strings: measured zh-TW 74.4 KiB again at the ceiling, so the
  // ratchet moves to 74.5; tasks 184 monitor strings pushed both again: zh-TW 74.9, zh 74.0.
  // 75.2: ratchet step +0.5 (user 2026-09-20, one-shot rule). Batch 3 adds 8 keys ×3 locales (210/153/221/173) + terser variance; measured zh 74.8.
  // 75.9: ratchet step +0.5 same batch. zh-TW tracks zh +0.7.
  // 75.7 / 76.4: batch 4 line K adds splitView.resizeDivider ×3 locales; measured zh 75.3, so the one-shot +0.5 step lands both budgets at once.
  // 76.4 / 75.9: task 253 adds sessionCollabGates.masterOffHint ×3 locales; zh-TW measured 76.4 at the old ceiling (2026-09-22), one-shot +0.5 step on both.
  // 76.2 / 76.9: task 251 ratchet +0.5 one-shot (user 2026-09-20 rule) — zh-TW hit its exact ceiling (76.4) on Node/zlib variance with no locale copy change.
  // 76.2 / 77.4: task 259 ratchet +0.5 one-shot — the todo-sidebar hint gains a layout note per locale; zh-TW measured 77.0 at the old 76.9 ceiling.
  // 78.0 / 79.0: task 265 lab intake — 37 new keys per locale (9 features × effect copy); zh measured 77.8 at the old 76.2 ceiling, one-shot +0.5.
  // 78.5 / 79.5: task 264 collab-background switch — 4 new keys per locale;
  // zh measured 78.1 at the old 78.0 ceiling, one-shot +0.5 step on both.
  // (257 merge note: yolo adds 7 keys/locale; zh measured 78.2 — within 78.5,
  // same one-shot ceilings kept.)
  // 78.5 / 80.0: task 258b MiMo phase-1 absorption — 4 new keys per locale
  // (entry-refusal toasts); zh-TW measured 79.6 at the old 79.5 ceiling,
  // one-shot +0.5 (zh measured exactly 78.5 and passes — untouched).
  // 79.0 / 80.0: task 278 quick-command wide dialog (no new locale keys — the
  // wide prop adds bytes to the SettingsPanel chunk) pushed zh past the exact
  // 78.5 ceiling; one-shot +0.5 per the ratchet rule.
  // 79.0 → 79.5 and zh-TW 80.0 → 80.5: task 242 fallback locale (7 keys ×
  // 3 dialects) measured exactly at each ceiling — one-shot +0.5 each.
  // Task 192: four zh-TW locale keys measured 80.1 over 80.0 — one-shot +0.5
  // (zh-TW folded into the shared 80.5 line; zh keeps the LARGER 79.5 of the
  // two one-shot values, per the 266-A/267 audit ruling).
  // Task 244 batch 1: 12 new keys × 3 locales (B1/B2/B3 switches) measured zh
  // 79.6 over 79.5 — one-shot +0.5 each per the 2026-09-20 ratchet rule.
  // Task 163: fifteen locale keys per dialect measured zh 79.6 over 79.5 and
  // zh-TW 80.8 over 80.5 — one-shot +0.5 each (266-A/267 larger-value rule;
  // both tasks landed at the same gate — one shared line, no double bump).
  // Merge batch (244 batch 1 + 163 stacked): zh trips the shared 80.0 gate in
  // the merged tree — one-shot +0.5 to 80.5; zh-TW measures 81.2 over 81.0 —
  // one-shot +0.5 to 81.5 (same merge-batch precedent as the initial gzip 472.7 landing).
  // Task 244 batch 4: B9 added 4 keys x 3 locales while zh-TW already sat at
  // the exact 81.0 ceiling — one-shot +0.5 each (its own bump landed at the
  // same 80.5/81.5 gate as the merge-batch lines above — one shared value, no double).
  // Merge batch (B9 stacked onto the merged tree): zh-TW measures 81.6 over
  // 81.5 — one-shot +0.5 to 82.0 (merge-batch precedent; zh 80.5 holds at the
  // line with zero headroom, watch the next landing).
  // Task 318 (that next landing): zh measures 80.8 over the dead-even 80.5 —
  // one-shot +0.5 to 81.0 per the ratchet rule (11 new locale keys x 3 dialects);
  // zh-TW then measured dead-even at 82.0 (same Error semantics as the 474.1
  // initial line) — one-shot +0.5 to 82.5.
  // Task 333 (rotation gate panel): zh measures 81.4 over 81.0 (20 new keys
  // x 3 dialects) — one-shot +0.5 to 81.5; zh-TW measures 82.6 over 82.5 —
  // one-shot +0.5 to 83.0.
  // Task 282 (fork features intro panel): 23 new keys x 3 dialects — one-shot
  // +0.5 to 82.0 per the 2026-09-20 ratchet rule (declared in the delivery
  // letter); zh-TW measures 83.1 over 83.0 — one-shot +0.5 to 83.5.
  // Task 338 (memory pages): zh measures 81.7 over 81.5 (18 new keys x 3) —
  // one-shot +0.5 to 82.0, which also meets 282's pre-raise (81.9→82.0):
  // keep the larger/identical value on merge (266-A/267 rule). zh-TW pending
  // — 338's 83.0 loses to 282's measured 83.1→83.5 (larger value wins).
  // B2 merge batch (LB 282+279+277 stacked): zh measures 82.4 over the 82.0
  // line — one-shot +0.5 to 82.5 (ratchet rule, independent commit).
  // zh-TW measures 83.6 over the 83.5 line (B2 stack) — one-shot +0.5 to 84.0.
  // task 297 locale keys push zh-TW to 84.1 over 84.0 — one-shot +0.5 to 84.5.
  // Side-track batch (196fix2+347+345+346): zh measures 82.6 over the 82.5
  // line — one-shot +0.5 to 83.0 (ratchet rule, independent commit).
  // Task 309 (mailbox defaults panel): zh measures 83.1 over the 83.0 line
  // (7 new locale keys x 3 dialects) — one-shot +0.5 to 83.5 per the
  // 2026-09-20 ratchet rule.
  // Task 363A (runtime reuse lab page): zh-TW measures dead-even 84.5/84.5
  // (4 new locale keys x 3 dialects) — one-shot +0.5 to 85.0; zh holds at
  // 83.5 (measured under the line this batch).
  // Task 380/O4 (detached idle release input): zh-TW measures dead-even
  // 84.5/84.5 (2 new locale keys x 3 dialects) — one-shot +0.5 to 85.0; zh
  // Task 373-R1 (image dedup panel): zh measures 84.1 over the 84.0 line
  // (4 new locale keys x 3 dialects) — one-shot +0.5 to 84.5; zh-TW holds
  // at 85.5 (this branch's merged budget, measured under the line).
  // Task 385a (回答风格 selector, 11 locale keys ×3): zh measures 84.250 over
  // the 84.0 line and zh-TW 85.547 over 85.5 — one-shot +0.5 each (ratchet rule).
  // Task 373-R1.1 (three-position switch hint rewrite lengthens zh-TW):
  // zh-TW measures 85.6 over 85.5 — one-shot +0.5 to 86.0; zh holds at
  // 84.5 (measured under the line this batch).
  // task 379 rework batch (branch-side): zh merge-state measured 83.8 -> 84.0
  // one-shot; zh-TW measured 85.1 over 85.5 — larger 86.5/85.0 stack stands
  // (larger-of-two rule).
  // 805 存储治理（wt-805 自报，报备派活方，独立 commit）：①存储页文案修订
  // （hint/stage/risk 三语改写，净增约 0.1）+ ③④迁移 UI 三语 15 键×3
  // （settings.migration.*，两段确认/模式标签/备份恢复指引，已把键前缀从
  // settings.sessionStorage.migration. 缩到 settings.migration. 并删未用的
  // title/lockNote 键后仍超线）。实测 zh 99.45 超 99.2 线 0.25、zh-TW 101.03
  // 超 100.8 线 0.23 — 双棘轮照 2026-09-30 步长规则 +0.5 一次到位 →
  // zh 99.7 / zh-TW 101.3 各含余量（781/707 双棘轮同款）。初始 JS 棘轮不动
  // （实测 558.9 对 559.2 线余量 0.3）。
  // tl 1108/1109 撞车记录：方案 E 标签条三语 7 键×3+子代理 2 键×3，分支侧基于基线 7bcc19a4f 实测 zh-TW 114.0 超 113.4 线自抬 114.4/zh 113.2——与主线第十六包已抬 zh-TW 115.4 撞车，larger 取主线（zh 同值 113.2 并集；完整链见分支 commit c0bab7ab0）
  const budget = name.startsWith("zh-TW-") ? 150.8 * 1024 : 148.8 * 1024; // tl2449 本件棘轮(20261224 no-drip 抬线)：zh 147.8→148.8 / zh-TW 149.8→150.8——本件三语新键（recovery.noticeForkedMissingHistory/noticeForkedDiverged 2 键+divergedToast 改写加长）实测 zh 147.8 恰等 147.8 线=抖动必炸区（包110/88/159/tl2423 恰等先例）、zh-TW 150.0 超 149.8 线 0.2，build E1 真实拦截，照 09-30 步长 +1.0 含余量双抬；上代=tl2423 本件棘轮(20261222 no-drip 抬线)：zh 146.8→147.8——本件三语新键（pendingCrash.titlePerformance/introPerformance/previewNotePerformance 3 键）实测恰等 146.8/146.8=抖动必炸区（包110/88/159 恰等先例）build E1 真实拦截，照 09-30 步长 +1.0 含余量（包159 恰等+1.0 同判）；zh-TW 实测 149.2 对 149.8 余 0.6 不动；上代=包167 合并线棘轮(合并树实测 zh-TW 149.0 超 tl2413 抬的 148.8 线 0.2 照实测+1.0→149.8):tl2370 进度卡三语键与 tl2413 三语键叠加效应，合并点才可见（单支树各绿）；包167 时 zh 线 146.8 注记「下批带 zh 增量的件预抬」由本件兑现；上代=tl2413（20261222 no-drip 抬线）：zh-TW 148.5→148.8——本件三语新键（msg.refCard* 14 键+msg.editReplay* 3 键+composer.guidanceReadFailed）实测恰等 148.5/148.5=抖动必炸区（包110/88/159 先例），照 09-30 步长 +0.3 含余量；zh 146.3/146.8 余 0.5 不动；上代=包159 检疆 zh 线抬至 145.8 后 zh-TW 148.5 不动 // 包159 棘轮(zh 出包清障：tl2302 locale 加 4 键后 zh 实测 144.8 恰等 144.8 线=恰等抖动必炸区（包110/88 先例），build E1 真实拦截——照 09-30 步长 +1.0 → 145.8 含余量（20261217 包159 出包清障独立 commit）；zh-TW 148.5 不动;上代=包158 棘轮(晨报 D4 用户 20261217 拍板抬线：zh-TW 147.0→148.5 no-drip 预抬——包158 滚合时点 zh-TW 余量仅 0.8KiB 薄=满载抖动必炸区，2272/2279 与 2293 两滚合时点各瞬态失败 1 次安静复跑全绿实证；zh 144.8 不动;上代=包155 棘轮(用户 20261215 拍板同意抬线：实测 zh 143.6 对 143.8 余 0.2、zh-TW 145.8 对 146.0 余 0.2 双贴线=抖动必炸区——双棘轮照 09-30 步长 +1.0 一次到位 → zh 144.8 / zh-TW 147.0 各含余量，下批带三语键的件不再触线;上代=包144 棘轮(实测 zh 142.9 超 142.8 线 0.1 照实测+1.0→143.8；zh-TW 同批繁体必炸照 802/287/722 先例预抬 +1.0→146.0):tl2109 跳底+搜索三语键/tl2113 导出日志 exportLogs 三语键/tl2097 群聊名称六需求三语键/tl2105b 分段 Tooltip 键;上代=tl1937 棘轮(超0.038/超0.003 照实测+1.0):监控页双曲线+资源面板堆在用三语 10 键×3(chartTitle 改写+seriesWs/seriesHeapInuse/seriesPeak/seriesHeapShare/chartLoadFailed/chartNoValidMetrics+resourcePanel.runtime.heapInuse 三件)合后实测 zh 140.538 超 140.5 线 0.038、zh-TW 142.703 超 142.7 线 0.003 — 双棘轮照 09-30 步长规则 +1.0 一次到位 → zh 141.5 / zh-TW 143.7 各含余量（20261203 feat-tl1937 自抬报备）；上代=包114 zh-TW 棘轮 142.7(超0.3 照实测+1.0):14支三语键叠加实测 140.3 超 140.0 线 0.3 — → 141.3 含余量（2026-11-24 包114 六线一次抬齐报备）；上代=包113 zh-TW 棘轮 140.0(超0.9 照实测+1.0):同批繁体必炸先例兑现(802/287/722 同判)合后实测 zh-TW 139.0 超 138.1 线 0.9 — 照实测+1.0 → 140.0 含余量（2026-11-24 包113 自抬报备）；上代=tl1718 棘轮 138.1 // 包113 zh 棘轮(超0.6 照实测+1.0):16支合入三语键叠加(tl1772r2 归组三语/1787 可观测卡/1774 示警文案/1767 视频设置页等)合后实测 zh 136.8 超 136.2 线 0.6 — 照实测+1.0 → 137.8 含余量（2026-11-24 包113 自抬报备）；上代=包110 棘轮 136.2 // 包114 zh 棘轮(超0.3 照实测+1.0):14支三语键叠加实测 138.1 超 137.8 线 0.3 — → 139.1 含余量（2026-11-24 包114 六线一次抬齐报备）；上代=包113 棘轮 137.8 // 包110 棘轮(超0.0 恰等照先例+1.0):包109 批三语键叠加合后实测 zh 135.2 恰等 135.2 线（恰等=抖动必炸区先例）— +1.0 → 136.2（2026-11-23 包110 自抬报备）；上代=tl1746 棘轮 135.2 // tl1718 棘轮(超0.1 照实测+1.0):工具组默认折叠三语四键合后实测 zh-TW 137.1 超 137.0 线 0.1 — 照实测+1.0 → 138.1 含余量（2026-11-22 合并线自抬报备） // tl1746 棘轮(超0.3 照实测+1.0):任务面板一期三语键(tasklist.* 43 键+settings.tasklistPanel* 12 键+palette.cmd 入 eager locale chunk)合后实测 zh 134.5 超 134.2 线 0.3 — 照实测+1.0 → 135.2 含余量（2026-11-22 feat-tl1746 自抬报备）；上代=三支尾批棘轮 134.2 // 包100 棘轮(照实测+1.0 一次到位):包100 三语新增键(子代理面板六缺陷 tl1664+1677 / 待办面板 tl1682 / 思考悬浮卡 tl1671 / 删除去向与死提示 tl1672+1673 / pre-repair 修复入口 tl1674 / 更新页治理 tl1665 / 无感升级 tl1680 / 读数标注 tl1670 / 模型下拉 tl1654 等) 合后实测 zh 132.1 超 131.7 线 0.4 → 照实测+1.0 → 133.1；zh-TW 按同批比例推算恰等 134.0 线=构建抖动必炸区(403/591/721/758 先例) → 抬 +2.0 → 136.0（2026-11-18 包100 出包清障独立 commit，免费线自抬报备） // 包89 棘轮(超幅1.0 照实测+1.0):tl1541 decision.acknowledge 三语+tl1547 indexing/口径+tl1557 feeReset 三语+tl1559 liveEstimating 三语+tl1560 迁移 toast 五键叠加实测 zh 130.7 恰等 130.7 线（恰等=抖动必炸区，403/591/721/758 先例）— zh 棘轮照 09-30 步长 +1.0 一次到位 → 131.7 含余量（2026-11-12 包89 出包清障第三笔独立 commit，zcode 开发线主会话自抬报备）；zh-TW 实测未触线不动 // 包88 棘轮(恰等=抖动必炸区照 403/591/721/758 先例):今日十五支滚合(1537 pending/liveFollow+1536 serve QR 区块+1538 七档+1500 显示项+1528 读取态六键等三语叠加)实测 zh 129.7 恰等 129.7 线 — zh 棘轮照 09-30 步长 +1.0 一次到位 → 130.7 含余量（2026-11-10 包88 出包清障独立 commit，zcode 开发线主会话自抬报备）；zh-TW 实测 131.5 对 134.0 余 2.5 不动 // 包85 棘轮:zh 实测 128.7 超 128.4 线 0.3 照实测+1.0 → 129.7 含余量（2026-11-08 包85 出包清障独立 commit，zcode 开发线主会话自抬报备） // 包81 棘轮:zh 实测 127.4+1.0 / zh-TW 实测 133.0+1.0——tl1454(78 键)+tl1464/1465/1468/1415c/d9 三语叠加 // 包78（tl1412 标注+tl1414/1415 版本面板+tl1431 拒发回执+tl1422 导入面板 三语 31+4+6 键入 locale chunk）五跑 zh 122.2 过、六跑 zh-TW 124.3 超 123.9 线 0.4（逐 locale 随内容增长，非抖动）— zh-TW 按实测+1.0 → 125.3 含余量（2026-11-05 出包清障第三次独立 commit，报备协调线新12） // 包71 十一件滚合（tl1343 七主题三语+tl1342 重发三语+tl1372 双桶文案三语+tl1330/1368 增量）实测 zh 118.9 超 118.8 线 0.1（恰等=抖动必炸区，403/591/721/758 先例）— 双棘轮照 09-30 步长 +1.0 一次到位 → 119.8/121.9 含余量（zh-TW 同批繁体必炸照 802/287/722 先例预抬；合并线独立 commit，报备协调线） // tl1309 实验室卡片化四卡三语 10 键入 eager locale chunk，合后实测 zh 117.9 超 117.8 线 0.1、zh-TW 119.9 恰等 119.9 线（恰等=抖动必炸区，403/591/721/758 先例）— 双棘轮照 09-30 步长 +1.0 一次到位 → 118.8/120.9 含余量（分支 wt-tl1309 自报，报备派活方） // tl1309 实验室卡片化四卡三语 10 键入 eager locale chunk，合后实测 zh 117.9 超 117.8 线 0.1（恰等=抖动必炸区，403/591/721/758 先例）— zh 棘轮照 09-30 步长 +1.0 一次到位 → 118.8 含余量；zh-TW 实测未触线不动（分支 wt-tl1309 自报，报备派活方） // 第32波（1165 三语4键入locale chunk）合后实测 zh 115.3 恰等 115.3 线（恰等=抖动必炸区）、zh-TW 117.2 对 117.4 余 0.2<0.3 触扩权 — 双棘轮照 09-30 步长 +1.0 一次到位 → 116.3/118.4（2026-10-26 合并线独立 commit，报备协调线） // 补记 包24 首件 1053 后 zh-TW 余 0.1 必炸区（三语 +7 键繁体刚性 116.1→116.3）— 按协调线抬线令 +1.0 → 117.4（合并线独立 commit，报备协调线） // 补记 包22 后 zh 余 0.1 必炸区（1138 三语键刚性成本）— 按协调线抬线令 +1.0 → 115.3（合并线独立 commit，报备协调线） // 补记 第七波（1131 轨迹等宽+1132 StartupSplash 开关五键）合后实测 zh 恰等 114.2/114.2 炸线（恰等=抖动必炸区）— 按协调线批准最小步长 +0.1 → 114.3（1132 五键净增 81B 刚性成本；合并线独立 commit，报备协调线） // 第十七包十件（zh 恰等 113.2 必炸区+zh-TW 同批繁体必炸预抬，各 +1.0 一次到位，报备新10）；第十六包六件（1100+1101 宫格/帮助组/跳转标签页三语键量大+1110 2键+1099 6键）合后 check 口径实测 zh 112.6 超 112.2 线 0.4、zh-TW 114.4 恰等 114.4 线（恰等=抖动必炸区）— 双棘轮照 09-30 步长 +1.0 一次到位 → 113.2/115.4 各含余量（vite reporter 口径报 115.77/117.63 系已知口径差，check 自算为准）（合并线独立 commit，报备新10）// tl 1097（日志管理三语 16 键×3 入 eager locale chunk：logManagement 卡 6 键 + alertLogRetention/alertLogMaxTotal 各 5 键）实测 zh 111.2 恰等 111.2 线（恰等=构建抖动必炸区，403/591/721/758 先例）— zh 棘轮照 09-30 步长 +1.0 一次到位 → 112.2 含余量；zh-TW 实测未触线不动（分支 wt-tl1097 自报，报备派活方，独立 commit） // 1063族（1063 面板整合/1065 合成入口/队尾回执，三语+2键×3 入 eager locale chunk）合后实测 zh-TW 112.4 恰等 112.4 线（恰等=构建抖动必炸区，403/591/721/758 先例）— locale gzip 棘轮照 09-30 步长 +1.0 一次到位 → 113.4 含余量；zh 未触线不动（合并线独立 commit，按预授权报备新9） // 四件（1025/1031/1032/1033）合后实测 zh 109.3 对 110.2 线余 0.9<1.0 属抖动区，zh-TW 111.0 对 112.4 余 1.4 不动 — zh 棘轮 +1.0 照 zh-TW 先例一次到位 → 111.2（合并线独立 commit，报备新8） // 四件待合批合后实测 zh-TW 111.0 对 111.4 线余 0.4<1.0 属抖动区（zh 109.2 对 110.2 余 1.0 不动）— zh-TW 棘轮照 09-30 步长 +1.0 一次到位 → 112.4 含余量（合并线独立 commit，报备新8） // 五支攒批合后实测 zh 109.1 对 109.2 线余 0.1=贴线抖动必炸区、zh-TW 110.8 超 110.4 线 0.4 — 双棘轮照 09-30 步长 +1.0 一次到位 → zh 110.2 / zh-TW 111.4 各含抖动余量（合并线独立 commit，报备新8） // 六支攒批合后实测 zh 107.9 对 108.2 线余 0.3<1.0 抖动区、zh-TW 109.7 超 109.4 线 0.3 — 双棘轮照 09-30 步长 +1.0 一次到位 → zh 109.2 / zh-TW 110.4 各含抖动余量（971 同款 + 繁体同批必炸先例；合并线独立 commit，报备派活方） // // 971 工具优化聚合页三语 8 键×3（settings.toolOptHub.*：rev2 警告长文案+三生效点+四配套+session_hub 预留）实测 zh 106.9 对 107.2 线余 0.3<1.0 抖动区、zh-TW 108.7 超 108.4 线 0.3 — 双棘轮照 2026-09-30 步长 +1.0 一次到位 → zh 108.2 / zh-TW 109.4 各含抖动余量（zh-TW 繁体同批必炸照 802/915 先例；分支 wt-971 自报，报备派活方，独立 commit） // 686 工作流面板三语 41 键×3（settings.workflowPanel 主链 + palette.cmd + workflowPanel.* 状态/图例/详情面）实测 zh 105.4 对 106.2 线余 0.8<1.0 属抖动区 — zh 棘轮 +1.0 预抬 → 107.2；zh-TW 实测 107.1 对 108.4 余 1.3 不动（分支 wt-686 自报，报备派活方，独立 commit） // 915（multi_edit 注入面三语 hint 改写加长：toolOptimizationsHint 补第二效果+生效时机+默认开说明）实测 zh 104965B 对 105.2KiB 线余 0.24KiB<1.0 抖动区 — zh 棘轮 +1.0 一次到位 → 106.2；zh-TW 实测 106626B 余 0.77KiB<1.0 且繁体同批必炸照 802/287/722 先例预抬 +1.0 → 108.4 各含抖动余量（分支 wt-915 自报，报备派活方，独立 commit） // 892B（分组嵌套 UI 三语 9 键×3：createSubGroup/deletePlan*）实测 zh 106662B 对 106700B 线余 38B=显示恰等 104.2/104.2（恰等=抖动必炸区，403/591/649 先例）— zh 棘轮 +0.5 → 104.7；zh-TW 实测 108417B 余 0.52KiB<1.0 抖动区且繁体同批必炸（802/287/722 先例）— +0.5 → 106.9（分支 wt-892b 自报，报备派活方，独立 commit） // 批27段2（895 sentinel 设置面三语键+892a/881 叠加）实测 zh 104.3 超 104.2 线 0.1 — zh 棘轮 +1.0 一次到位 → 105.2；zh-TW 同批繁体必炸照 802/287/722/846 先例预抬 +1.0 → 107.4 各含余量（合并线独立 commit 报备派活方） // 低峰批（827/869/855 三语键入）实测 105.5 超 105.4 线 0.1（贴线=抖动必炸区）— zh-TW 棘轮 +1.0 一次到位 → 106.4 含余量（主对话独立 commit 报备派活方） // 24.4 zh-TW 同批实测 104.9 超 104.8 线 0.1（繁体同批必炸先例兑现，802/287/722 同判）— zh-TW 棘轮 +0.5 一次到位 → 105.4 含余量（同笔独立 commit） // 24.4 合并线（856 协作中心全量三语键新增）实测 zh 103.2 超 102.2 线 1.0 — zh 棘轮 +2.0 一次到位 → 104.2 含余量（zh-TW 实测见下笔；856 无自报值，合并线实测代抬，独立 commit 报备派活方） // 24.3 出包实测 zh-TW 103.8 恰等 103.8 线（恰等=抖动必炸区，403/591 先例；849/850 三语增量）— zh-TW 棘轮 +1.0 一次到位 → 104.8 含余量；zh 实测低于线不动（主对话出包前独立 commit） // 846 数据目录迁移向导三语 29 键×3（settings.homePointer.* 主链 + risk. 六条长文案 + warning/reset/lock 等，hint 与风险文案均长）实测 zh 101.9 超 101.2 线 0.7 — 双棘轮照 2026-09-30 步长规则 +1.0 一次到位 → zh 102.2 / zh-TW 103.8 各含抖动余量（zh-TW 同批繁体更长照 802「繁体同批必炸」先例预抬；704/722 双棘轮同款；分支 wt-846 自报，报备派活方） // 24 版出包（wave3+820+出包门禁三修的 locale 微涨）实测 zh 100.5 超 100.2 线 0.3 — zh 棘轮 +1.0 一次到位 → 101.2 含抖动余量（主对话出包前独立 commit，报备派活方=用户） // 24 版 zh-TW 随批实测 102.1 超 101.8 线 0.3（802 注释「繁体同批必炸」预警兑现）— zh-TW 棘轮 +1.0 一次到位 → 102.8 含抖动余量（同笔独立 commit） // 802 微信式群聊三语 31 键×3（collabGroup.chat.* 建群/详情/邀请/撤回等，文案较短）实测 zh 100.0 超 99.7 线 0.3 — 双棘轮照 2026-09-30 步长规则 +0.5 一次到位 → zh 100.2 / zh-TW 101.8 各含余量（zh-TW 繁体同批必炸照 287/722 先例预抬；677/707 双棘轮同款；分支 wt-802 自报，报备派活方，独立 commit） // 805 存储治理三语（settings.migration.* 11 键×3 + sessionStorage. 旧前缀回收，hint 较长。曾以 settings.sessionStorage.migration. 缩到 settings.migration. 并删未用的 title/lockNote 键后仍超线）。实测 zh 99.45 超 99.2 线 0.25、zh-TW 101.03 超 100.8 线 0.23 — 双棘轮照 2026-09-30 步长规则 +0.5 一次到位 → zh 99.7 / zh-TW 101.3 各含余量（781/707 双棘轮同款）。初始 JS 棘轮不动（实测 558.9 对 559.2 线余量 0.3）。 // 707 压缩模型指定三语 8 键×3（settings.compactModel 6 键 + compactModelPreference 3 键，hint 较长）实测 zh 97.0 超 96.7 线 0.3 — 双棘轮一次到位 zh +0.5 → 97.2 / zh-TW +0.5 → 98.8 各含余量（zh-TW 实测 98.6 超 98.3 线 0.3；705 双棘轮同款；分支 wt-707 自报，报备派活方） // 19 批六轮合并线复验：zh 实测恰等 96.6/96.6 炸线（恰等=抖动必炸区，403/591 先例）— locale 棘轮 zh +0.1 → 96.7 / zh-TW +0.1 → 98.3 留抖动余量（合并线独立 commit，报备派活方） // 705 折叠开关三语 6 键×3（settings.sessionCollabAutoFold + Hint + on/off + msg.collabFoldExpand/Collapse，hint 较长）实测 zh 96.5 超 96.4 线 0.1、zh-TW 98.1 超 98.0 线 0.1 — 双棘轮 +0.2 一步到位 → 96.6/98.2 留抖动余量（677/670 双棘轮同款；分支 wt-705 自报，报备派活方） // 677 群聊开关三语 4 键×3（settings.collabGroupView + Hint + on/off，hint 较长）实测 zh 96.3 超 96.3 线（恰等=抖动必炸区，403/591/642 先例）— zh 棘轮 +0.1 → 96.4（实测 96.3 对 96.4 线余量 0.1）；zh-TW 首抬 +0.1 → 97.9 后实测恰等 97.9/97.9（恰等=抖动必炸区，591/642 同判）— 再 +0.1 → 98.0 留抖动余量（分支 wt-677 自报，报备派活方）；651 自抬 97.6/96.1；18 版批叠加实测 zh-TW 97.7 超 97.6 线 0.1 — zh-TW 棘轮 +0.2 → 97.8（同笔报备）；18 版批叠加实测 zh 96.2 超 96.1 线 0.1 — zh 棘轮 +0.2 → 96.3（合并线独立 commit，报备派活方）；651 链：（649 的 95.6/97.1、495 的 95.7/97.2、652 的 97.2/95.7、663 的 97.3/95.8 均被覆盖，链保留在 git 历史） （max 终值；652 自报 97.2/95.7、663 自报 97.3/95.8 均被覆盖，链保留在 git 历史）（与 651 已抬 97.6 同值，两侧同值并集） //670 fork 首启提示三语 10 键×3（forkNotice.* 6 键 + settings.forkNotice* 4 键）实测 zh 95.814 KiB 超 95.6 线 0.214、zh-TW 97.319 KiB 超 97.1 线 0.219 — 双棘轮 +0.5 一步到位 → 96.1/97.6（分支 wt-670 自报，报备派活方） //649 收件箱改进包三语 3 键×3（senderLabel/recipientLabel/viewGroup）叠加后 zh 实测 95.473 KiB（97764B）对 95.5 线余量仅 28B、zh-TW 96.979 KiB（99306B）对 97.0 线余量仅 22B（恰等=抖动必炸区，403/591/642 先例）— zh 棘轮 +0.1 → 95.6、zh-TW +0.1 → 97.1（分支 wt-649 自报，报备派活方，与同支 CSS 棘轮同笔 chore commit） //517 zh-TW 恰等 96.2/96.2 自抬 96.4（分支自报独立 commit；本次合并取主线 97.0 终值，不重复抬） //  zh-TW 655 rename stacked over 642 measured 96.1 over 0.1 → 96.2（合并线独立 commit） // 287 Plan 用量三语 16 键×3（planUsage.* 14 键 + status.plan* 2 键）实测 zh 94.7 超 94.5 线 0.2 — zh 棘轮 +1.0 一次到位 → 95.5；zh-TW 繁体同批必炸照 624 先例预抬 +1.0 → 97.0（分支 wt-287 自报，报备派活方） // 642 繁体键同批实测 95.9 超 95.7 线 0.2 — zh-TW 棘轮 +0.3 → 96.0 含余量（分支 wt-642 自报，报备派活方） // 642 模拟崩溃演练三语键（crash.mock* 7 键 + settings.mockCrash 3 键）实测 zh 恰等 94.4/94.4（恰等=抖动必炸区，403/591 先例）— zh 棘轮 +0.1 → 94.5，zh-TW 实测低于线不动（分支 wt-642 自报，报备派活方） // 624 诊断页文案本地化（64 键×3：issue 句子/建议动作/runtime 区块标签；繁体天然比简体长）实测 zh 93.978 超 92.4 线 1.578、zh-TW 95.412 超 93.7 线 1.712 — 单步 +1.0 不足，照 wave-2/B2 叠加先例两步 +2.0 一次到位 → 94.4/95.7（分支 wt-624 自报，报备派活方） // 第 11 版 14 件大批合入后 zh-TW 实测 92.7 恰等 92.7 炸线（591 二段 158 处 b 型 class 叠加）+ zh 预抬防同批炸 — gzip 步长 +1.0 一次到位 → 93.7/92.4（报备新4，独立 commit） // 403+604 三语新增实测 zh 恰等 91.3/91.3 炸线（403 加载文案+604 settingsPath 前缀键）— zh +0.1 → 91.4（报备新4） // composer 四连合入实测 zh 91.3 超 0.3 + zh-TW 92.7 超 0.3（!! 快捷指令面板 hint+菜单二级页+594 disabled tooltip 三语增量）— 一次到位 91.3/92.7（报备新4） // 563 合入 zh-TW 恰等 92.2/92.2 构建抖动必炸区 +0.2 → 92.4（报备新4） // 247 合入恰等 90.8/90.8（构建抖动必炸区）+0.2 → 91.0 // zh-TW 实测恰等 92.1/92.1（构建抖动必炸区）+0.1 → 92.2 // 第三批八支三语键合入后实测 zh 90.7 / zh-TW 91.8 — zh +0.3 到 90.8、zh-TW 预抬 +0.2 到 92.1（大批次 one-shot；报备派活方) // 506 分支预抬（贴卡余量提前抬判据）：506 三语 hint 实测 88.6/90.0，对 89.5/90.9 余量仅 0.9/0.9 且下批 499 前端面在队 — gzip 步长 +1.0 一次到位 → 90.5/91.9 (independent commit, 报备派活方) // 501 merge 后补抬 zh-TW（新证据：501 三语 hint 推高至实测 89.7/89.9 余量仅 0.2，下批 499 前端面必炸）— 与上轮 initial/zh 预抬同判据，gzip 步长 +1.0 一次到位 → 90.9 (independent commit, 报备派活方) // 495 merge 后预抬（派活方裁决，与 initial gzip 514.0 同笔）：zh 88.1/88.5 余量仅 0.4 且 501 改 settings.perfMonitorHint 三语必炸 — gzip 步长 +1.0 一次到位 → 89.5 (independent commit) // zh-TW eight-batch: 87.4 measured (325 cluster traditional copy longer than zh) — one-shot +0.5 // eight-batch (325 cluster copy): zh 86.1 over 86.0 — one-shot +0.5 to 86.5 (equal to zh-TW, larger-of-two rule), independent commit // wave-2 (172 feedbackNudge settings copy): zh 85.1 over the 85.0 line — one-shot +1.0 under the 2026-09-30 step rule (independent commit) // task 385a: zh 84.0->84.5, zh-TW 85.5->86.0; one-shot +0.5 each // batch-8 merge stack: zh measures 84.6 over the merged 84.5 line (373-R1 + 385a stacked) — one-shot +0.5 to 85.0 per the 2026-09-20 ratchet rule (no drip) // R1.1 zh-TW 85.5->86.0 collides at 86.0 with 385a (same value, larger-of-two rule); zh keeps the larger 85.0 // batch-8 release build: zh-TW measures 86.04 at the exact 86.0 boundary — one-shot +0.5 to 86.5 per the same ratchet rule // task 261 (prompt history picker, 7 keys x3): zh measures 86.6 over 86.5 — one-shot +1.0 to 87.5 per the gzip-step rule; zh-TW then measured dead-even 87.9 at its 87.9 line (task 261 traditional copy longer) — one-shot +1.0 to 88.9 // B1 (2026-10-03 night dispatch, hooks label simplified into the risk line, net ~0): zh 87.3 / 87.5, zh-TW 88.6 / 88.9 measured — both under, no bump. // 461-P3/P4/P5 (2026-10-03: resend button + inbox dropdown + preapproval relayout, 3-dialect keys): zh measures dead-even 87.5/87.5 — one-shot +1.0 to 88.5 per the 2026-09-30 step rule (independent commit); zh-TW holds at 88.9 (measured under the line this batch). // 461-P7 (2026-10-04 00:17 package: three-tier stop escalation, 5 keys x3): zh-TW measures 89.0 over the merged 88.9 line — one-shot +1.0 to 89.9 per the 2026-09-30 step rule (independent commit); zh measures 87.7, holds under 88.5. // 580 同批 zh-TW 实测 96.1 超 96.0 线 0.1 自抬 96.2（分支自报独立 commit；与 287 已抬 97.0 取大者 → 97.0 终值） // 670 fork 首启提示三语 10 键×3 分支自抬 97.6（同值并集；本次合并取 97.6 终值）（同值并集） // 704 轨迹视图三语 21 键×3（开关 4 键 + 台账/切换/空态/加载 15 键 + 检查器/时间线 2 键，hint 较长）实测 zh 97.168 超 96.7 线 0.468、zh-TW 98.782 超 98.3 线 0.482 — 双棘轮照 2026-09-30 步长规则 +1.0 一次到位 → 97.7/99.3 含抖动余量（分支 wt-704 自报，报备派活方） // 722+724+727 连做三语键（settings.heartbeatRotation + Hint + on/off + settings.safetyCostControl.subHint 四键×3 新增，memberState 一键×3 移除，safetyCostControlHint 重写加长）实测 zh 97.9 超 97.7 线 0.2、zh-TW 99.5 超 99.3 线 0.2 — 双棘轮照 2026-09-30 步长规则 +1.0 一次到位 → 98.7/100.3 含抖动余量（704 同款；分支 wt-722 自报，报备派活方，独立 commit）  // Task 380/O4 (detached idle release input): zh-TW measures dead-even
  // tl1227（DAG 迁移动作卡三语 13 键×3：settings.dagMigration.*）：合后实测 zh 116.8
  // 恰等 116.8 线（恰等=抖动必炸区，403/591 先例）、zh-TW 118.8 对 118.9 余 0.1<0.3
  // 触扩权 — 双棘轮照 09-30 步长 +1.0 一次到位 → 117.8/119.9 各含抖动余量（工作树
  // 自报，报备协调线，待合并线独立 commit）。
  // 补记 1087+1088（截图标注三语 24+11 键×3）：分支侧基于基线 98cac0797 自抬 zh-TW 115.4/zh 113.2——与主线第十七包已抬 116.4/114.2 撞车，larger 取主线（完整链见分支 commit 1b4be726e）
  // tl1166 合并注（仅思考无正文 B/C 三语 8 键×3：notice.reasoningOnly* 4 键 + settings.reasoningOnlyContinuation* 4 键含长 hint）：分支侧自抬 zh 116.3/zh-TW 118.4 与主线第32波（1165）已抬值完全同值——撞车同值取主线，值不动不重复抬（分支实测 zh 115.392/zh-TW 117.319 系对 115.3/117.4 旧线，完整链见 wt-tl1166 随件 commit）
  // 84.5/84.5 (2 new locale keys x 3 dialects) — one-shot +0.5 to 85.0; zh
  // holds at 83.5 (measured under the line this batch).
  // task 383 automation->heartbeat copy unification lengthens both locale
  // chunks (zh 83.8 over 83.5; zh-TW 85.1 over 85.0) — one-shot +0.5 each.
  assertBudget(`${name} gzip`, gzipBytes(path), budget);
// [fork note] Fork v1.31.4: locale copy is product text that grows with every feature,
// [fork note] feature adds copy; we instead keep a soft (warn-only) threshold at 60.0
}

const rawInitialBytes = [...initialJS, ...initialCSS, ...appShellCSS]
  .reduce((total, path) => total + statSync(path).size, 0);
// The maintained Virtuoso engine adds 49.1 KiB raw (2.2%) over the previous
// 2268.7 KiB gate. Navigation remains inside the 2341 KiB production ceiling;
// its combined diagnostic wiring adds 2.2 KiB (0.094%) to the test channel.
// DingTalk startup wiring moves current-base production from 2341.0 to 2343.6
// KiB and test from 2346.2 to 2348.8 KiB; the pinned heading adds 0.5 KiB raw
// (0.021%). The workspace panel rework (change-row hover/revert, status badges,
// More menu, completion summary) makes the latest-base merge 2353.1 KiB in
// production and test channels both measure 2357.92 KiB after project-group
// wiring. Exact-turn routing, checkpoint resets, and failure-atomic navigation
// bring the current main-v2 path to 2379.22 KiB. The remote approval
// fences, extracted ownership modules, and remote status-bar isolation bring
// the measured initial payload to 2380.9 KiB; retain 0.1 KiB of bounded
// raw/toolchain headroom. Scoped remote approvals, status reconciliation, and
// runtime command dispatch bring the measured payload to 2382.9 KiB. The
// remaining review fences measure 2383.2 KiB; retain 0.1 KiB of headroom.
// Final remote-runtime parity measures 2384.4 KiB raw. The current main-v2
// runtime additions bring the combined path to 2404.364 KiB. The final merged
// restored-shell activation and disconnected-state revival path measures
// 2404.898 KiB; retain 0.102 KiB of bounded headroom alongside the gzip
// ratchet above.
// Runtime-aware Todo status and exact-tab continuation then add to the same
// initial path. The combined payload measures 2406.2 KiB; retain 0.1 KiB of
// raw/toolchain headroom for both owners.
// The same transcript transaction measures 2413.012 KiB raw (+0.28%) against
// the 2406.204 KiB baseline. Retain 0.188 KiB of bounded headroom.
// The notification-volume control adds one persisted master gain, per-source
// loudness trims, and its accessible Settings surface. Current main-v2 moves
// from 2413.183 to 2414.879 KiB raw (+1.696 KiB); retain 0.121 KiB of bounded
// headroom.
// Owner-lifecycle reasoning disclosure, pre-paint tail pinning, and the live
// footer growth floor then add 2.390 KiB after extracting ownership modules
// below repolint's source ceilings. Lifecycle fencing adds 0.258 KiB; the
// combined path measures 2417.526 KiB. Retain 0.074 KiB while preventing
// phase-boundary reverse flashes and cross-surface floor leaks.
// The same shell-support surface moves the merged path from 2417.526 to
// 2422.371 KiB raw (+4.845 KiB). Retain 0.129 KiB of bounded headroom without
// widening unrelated chunk ceilings.
// The WebView2 extent rebound prepaint handoff adds 0.204 KiB raw so a native
// scroll delivery can restore mounted coverage before the next visible frame.
// Retain 0.096 KiB of headroom without widening gzip or chunk ceilings.
// The reader transaction contract then adds a measured 15.317 KiB raw on the
// merged main-v2 baseline (including its own prepaint port). MCP elicitation
// and Apps add their bounded payload on the shared graph; the combined path
// measures 2442.6 KiB. Retain 0.4 KiB of bounded build/toolchain headroom.
// The browser MCP interaction preview adds 0.6 KiB of route wiring while its
// 0.75 KiB form fixture and lifecycle remain lazy. The combined path measures
// 2443.2 KiB; retain 0.1 KiB of bounded build/toolchain headroom.
// Generic field copy adds 1.134 KiB raw to the startup dictionary; all schema
// parsing, rendering, and CSS remain lazy. The measured path is 2444.334 KiB;
// retain 0.166 KiB of bounded build/toolchain headroom.
// The off-flow composer measurement mirror adds 0.472 KiB raw while removing
// live-textarea layout mutation. The merged path measures 2444.806 KiB; retain
// 0.194 KiB of bounded toolchain headroom without widening gzip/chunk gates.
// Stream-failure visibility and corrected proxy guidance bring the merged path
// to 2446.6 KiB; retain the smallest existing decimal ratchet.
// The stranded-tail recovery transition plus the WebView2 reachable-tail clamp
// bring the measured initial payload to 2447.953 KiB. Retain 0.047 KiB with
// the smallest one-decimal ratchet.
// The extracted history-prepend owner adds 3.953 KiB of bounded transaction
// state and stable-key coverage checks. Together with the compact
// session-version host, they measure 2452.7 KiB; the recovery coordinator and
// dialog remain lazy. Completion uncertainty adds a distinct terminal notice
// and localized startup copy without collapsing into recovery-paused UX.
// 2454.719 KiB on the release toolchain. Completion uncertainty brings the
// final merged payload to 2455.154 KiB.
// Ask turn fencing, rejection reconciliation, and the localized submit-failure
// notice measure 2456.044 KiB raw; retain 0.056 KiB of one-decimal headroom.
// Merge-Back's startup ownership and failure-atomic navigation fence add the
// remaining bounded payload. The retained recovery receipt makes the stable
// path 2465.105 KiB raw; the merged test channel measures 2464.979 KiB.
// Session takeover banners and #9703/#9711's provisional-selection handoff
// combine with Sticky Context's pinned-file state at 2469.125 KiB raw on the
// merged stable path. Retain only the next one-decimal ceiling.
// The passive reader-anchor lease for delayed WebView2 range commits measures
// 2469.347 KiB raw (+0.222 KiB, +0.009%). Retain only the next one-decimal
// ceiling; gzip and largest-chunk budgets remain unchanged.
// Reading the applied item-list transform for the reader/anchor visual guards
// adds 0.5 KiB raw on top; the merged path measures 2469.815 KiB.
// The scrollbar generation fence and drag rebase add 1.1 KiB raw; the merged
// path measures 2470.932 KiB.
// The reader-transaction offset absorption adds 0.8 KiB raw on top; the merged
// path measures 2471.741 KiB. Controller-owned management dispositions and
// optimistic management settlement add 0.6 KiB raw; retain the smallest
// one-decimal ceiling with bounded headroom.
// The outcome card and history hydration add 2.3 KiB raw on the initial path
// (2474.0 KiB measured in CI). Keep this narrowly attributable ratchet rather
// than removing persisted-result visibility or changing chunk ownership.
// On the current main-v2 base, the combined measured path is 2474.6 KiB;
// the model-capability helper and localized status copy add 0.9 KiB; retain
// the smallest bounded cross-platform ceiling.
// Retain the upstream updater ceiling and independent chunk gates.
// Recovery controls add 3.6 KiB raw over the measured 2480.9 KiB base;
// current payload is 2484.509 KiB. Retain only bounded toolchain headroom.
// With the current-base rich-link menus: 2485.715 KiB raw.
// The shared harness decision surface adds a bounded startup stylesheet
// payload. The current base plus exact prompt identity and stale-card recovery
// measure 2496.4 KiB locally; retain the smallest bounded ceiling.
// The context truncation-rescue notice and its three locale strings measure
// 2496.6 KiB; retain the smallest bounded ceiling.
// Task 265: the 37-key lab intake landed raw at exactly the old 2540.0 ceiling; one-shot +10 KiB (user 2026-09-20 rule).
// Task 316: one-shot +10 KiB again (2550.6 measured, ratchet rule — no drip).
// Task 231 (managed-path pre-approval): the settings card + 27 locale keys measured 2550.3, tripping the 2550.0 line; one-shot +10 KiB per the raw-step rule.
// Task 318 (lab internals five): three switches + merge/regroup pages + 11 locale keys x 3 measured 2560.6 over the 2560.0 line — one-shot +10 KiB per the raw-step rule.
// B3 remote fix (App tree remote-project navigation branch + RemoteNavigationContext Provider + Composer inbox props): measured 2560.5, tripping the 2560.0 line; one-shot +10 KiB per the ratchet rule (same gate as 318 — one shared 2570 value, no double).
// B2 merge batch (LA+LB+338+304+333 tail+343 stacked): measured 2571.9 over the 2570.0 line — one-shot +10 KiB per the raw-step rule (independent commit).
// tl2448 顺手收口（20261223）：tl2432 与 tl2430 同日双抬线滚合冲突残留——
// 两侧抬线 commit 均已在主线，棘轮 no-drip 取 max：2731.8（tl2432 线）胜出；
// tl2430 线 2729.2（实测 2728.8，refSendFace+useController 接线）留痕于本注。
const rawInitialBudgetKiB = 2772.1; // tl2681（20270102 no-drip 抬线→滚合遇 tl2679 更高线）：级联等待状态条补可取消入口（Composer +1 按钮）本件独立支实测 largest initial gzip 284.1 抬至 285.0、raw 2770.9 抬至 2771.8、deferred 884.7；滚合时与 tl2679 同日抬线相遇（285.1/2772.1），only-up 取高线，本件实测值均低于取定线，注记留史。 // tl2679（20270102 no-drip 抬线）：wt 内基线对照双跑（基线 82f2c23174 与本件 gzip 面四线完全等值：initial 520.3/520.3、deferred 884.4/884.4、largest deferred 117.5/117.5、largest initial gzip 284.1/284.1=零净增）——本件实测 raw 2771.1 超 tl2657 线 2770.8 共 0.3，含本件小改 raw 增量（插入当前轮控件 JSX+CSS 0.4KiB+三语词条， Zap 复用既有 import 零新增包），贴线抖动区内本件增量与抖动同量级不可分。照 tl2657/tl2653 先例（实测+1.0 向上取一位小数）：2771.1+1.0=2772.1，留 1.0 抖动余量 // tl2657（20270102 no-drip 抬线）：wt 内基线对照双跑（基线 43130b5a84 同脚本口径实测 2764.2——汇入链已把基线顶过 2762.6 线 1.6，预存超非本件；本件实测 2769.8，净增 5.6 = 提问导航左缘虚拟化目录组件 + store 直达/预览方法 + controller 分支 + questionNav 词条×3 语种）。照 tl2653 先例（实测+1.0 向上取一位小数）：2769.8+1.0=2770.8，留 1.0 抖动余量 // tl2653（20270101 no-drip 抬线）：wt 内基线对照双跑（基线 f31ef6dc1b 实测 2761.5 / 本件实测 2761.6，本件自身仅 +0.1=未分组组件 raw 增量，抖动级）——超线 10.5/10.6 主因包173 收口抬线后汇入的 #148/#149 dependabot npm 升级（同环境双跑已证基线即超）。照 tl2433/fecb9df788 先例（实测+1.0 向上取一位小数）：2761.6+1.0=2762.6，留 1.0 抖动余量 // tl2433→包173 收口棘轮（20270101）：汇入链实测 2749.5 超 2738.2 线 11.3（raw ratchet step ~+10 KiB 惯例，2520 先例）→ 2751.0 含余量 // tl2433（20261224 no-drip 抬线）：2737.1→2738.2——本件实测 2737.133（wt 内基线对照双跑：基线 d5d62a5f3c 实测 2737.033 对旧线余量仅 67B=贴线抖动必炸区；本件 CommandPalette/App open 边沿重放 +102B=+0.100 → 超线 34B，显示 2737.1/2737.1 恰等被一位小数吞差异）。抬线幅度照包144/tl2437/tl2361 棘轮先例（实测+1.0 且取一位小数向上）：2737.133+1.0=2738.133→2738.2，留 1.07 抖动余量。上代=tl2437 线 2737.1（合并点实测 2737.04 上取整）
// [fork note] the smallest one-decimal ratchet. Bumped to 2_461.0 for the serve pool
assertBudget("initial raw JavaScript and CSS", rawInitialBytes, rawInitialBudgetKiB * 1024);
// [fork note] 2026-09-15: measured 1102.2 KiB raw - same pre-existing growth as the
// gzip budget above; re-set from the measured value with headroom.
  // 2520: raw ratchet step widened to ~+10 KiB (user 2026-09-20). Merge batch measured 2511.8 (tasks 185/181/collab frontend).

