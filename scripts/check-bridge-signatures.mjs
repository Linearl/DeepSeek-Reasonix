#!/usr/bin/env node
// check-bridge-signatures: prove the three layers of the Wails method surface
// agree - the Go App methods (authority), the gitignored wailsjs bindings
// generated from them, and the hand-written AppBindings mirror in bridge.ts.
//
// tl1831-d3 measured all three gates (tsc / drift check / bridge-json-tags)
// green on a stale wailsjs while `DeletePreRepairBackup(dir string, force bool)`
// and its generated binding disagreed: 983 bridge methods - the largest segment
// of the contract - had no gate at all. This is that gate, shaped like CI's
// existing fresh-generate step but runnable locally before it (tl1842, G1+G2).
//
// Three comparisons:
//   Go vs wailsjs   a bound App method missing from (or disagreeing in arity
//                   with) App.d.ts means the gitignored bindings are stale:
//                   run `wails generate module` in desktop/. Build-tag-gated
//                   files (windows/darwin/linux variants) are exempt from the
//                   must-appear direction because CI generates on one platform
//                   only; everything else must round-trip.
//   wailsjs vs Go   a binding with no App method behind it means the method
//                   was retired from Go and the bindings are stale.
//   wailsjs vs bridge.ts
//                   every AppBindings entry must have a generated counterpart
//                   (dead-contract detection - the reverse direction the
//                   in-tsc drift check never had), and every declared entry
//                   must agree on arity with the generated binding. Generated
//                   methods without a declaration are the existing
//                   runtime-delegation segment: call sites drive declarations
//                   (tsc forces one the first time a component calls the
//                   method), so they are counted, not failed.
//
// Usage: node scripts/check-bridge-signatures.mjs [repoRoot]
// Exits non-zero on drift, so it can gate `pnpm typecheck` (pretypecheck) and
// the build chain.

import { readFileSync, readdirSync, existsSync } from "node:fs";
import { join, resolve } from "node:path";

const repoRoot = resolve(process.argv[2] ?? ".");
const desktopDir = join(repoRoot, "desktop");
const generatedPath = join(repoRoot, "desktop/frontend/wailsjs/go/main/App.d.ts");
const bridgePath = join(repoRoot, "desktop/frontend/src/lib/bridge.ts");

/** AppBindings entries whose Go counterpart is retired (tl1842 挂账): the method
 *  exists in Go only as an UNBOUND package-level function, so it never reaches
 *  the wailsjs bindings, yet frontend code still calls it. Each entry here keeps
 *  the gate green on a documented debt; a NEW manual-only name still fails, and
 *  a listed name that starts resolving (App method bound) must be removed. */
const KNOWN_MANUAL_ONLY = {
  HeapBreakdownPath:
    "Go side is desktop/perf_read_app.go:268, a package-level func Wails does not bind; PerfMemorySection.tsx:94 still calls it, so the export-path read fails at runtime. Fixing needs an App-method binding (behavior change) - follow-up task, not a checker exception to grow.",
};

/** Top-level comma count of a parameter list string (arity). Depth-aware so
 *  `a func(int, error) string, b int` counts 2, not 3, and TS generics
 *  (`Record<string, any>`) do not split. */
function paramArity(inner) {
  let trimmed = inner.trim();
  if (trimmed === "") return 0;
  if (trimmed.endsWith(",")) trimmed = trimmed.slice(0, -1).trimEnd(); // trailing comma
  let depth = 0;
  let count = 1;
  for (const ch of trimmed) {
    if (ch === "(" || ch === "[" || ch === "{" || ch === "<") depth += 1;
    else if (ch === ")" || ch === "]" || ch === "}" || ch === ">") depth -= 1;
    else if (ch === "," && depth === 0) count += 1;
  }
  return count;
}

/** Index of the ')' closing the '(' at `open`, or end of text. */
function matchingParenFrom(text, open) {
  let depth = 0;
  for (let i = open; i < text.length; i += 1) {
    if (text[i] === "(") depth += 1;
    else if (text[i] === ")") {
      depth -= 1;
      if (depth === 0) return i;
    }
  }
  return text.length;
}

/** Bound App methods: `func (r *App) Name(params)` in desktop/ root .go files
 *  (non-test). Wails binds exported App methods only; a context.Context first
 *  parameter makes wails skip the method, so those are excluded too. Root level
 *  only - desktop/cmd etc. are separate binaries, not the bound surface. Each
 *  method records whether its file carries a //go:build constraint. */
function parseGoAppMethods() {
  const methods = new Map();
  let entries;
  try {
    entries = readdirSync(desktopDir, { withFileTypes: true });
  } catch {
    return methods;
  }
  for (const entry of entries) {
    if (!entry.isFile() || !entry.name.endsWith(".go") || entry.name.endsWith("_test.go")) continue;
    const source = readFileSync(join(desktopDir, entry.name), "utf8");
    const constrained = /^\/\/go:build /m.test(source.slice(0, source.indexOf("\npackage ")));
    const re = /^func \(\w+ \*?App\) ([A-Z]\w*)\(/gm;
    let match;
    while ((match = re.exec(source)) !== null) {
      const name = match[1];
      // match[0] ends at the '(' opening the parameter list - measure there,
      // never at the receiver parens.
      const open = match.index + match[0].length - 1;
      const close = matchingParenFrom(source, open);
      const paramText = source.slice(open + 1, close);
      if (/context\.Context/.test(paramText.split(",")[0] ?? "")) continue;
      methods.set(name, { arity: paramArity(paramText), constrained, file: `desktop/${entry.name}` });
    }
  }
  return methods;
}

/** Generated bindings: `export function Name(arg1: T, arg2: U): ...;` */
function parseGeneratedBindings() {
  const methods = new Map();
  if (!existsSync(generatedPath)) return methods;
  const source = readFileSync(generatedPath, "utf8");
  const re = /^export function ([A-Za-z0-9_]+)\(([^)]*)\)/gm;
  let match;
  while ((match = re.exec(source)) !== null) {
    methods.set(match[1], { arity: paramArity(match[2]) });
  }
  return methods;
}

/** All `interface Name(extends ...)? { ... }` blocks of one file, brace-matched,
 *  each with its extends clause split into names. */
function parseInterfaceBlocks(source) {
  const blocks = new Map();
  const re = /^(?:export )?interface (\w+)(?:\s+extends ([^{]+))?\s*\{/gm;
  let match;
  while ((match = re.exec(source)) !== null) {
    const name = match[1];
    let depth = 1;
    let i = re.lastIndex;
    while (i < source.length && depth > 0) {
      if (source[i] === "{") depth += 1;
      else if (source[i] === "}") depth -= 1;
      i += 1;
    }
    const extendsNames = match[2]
      ? match[2].split(",").map((s) => s.trim().split(" ")[0]).filter(Boolean)
      : [];
    // Comments first, so prose like "the UI (see settings)" cannot register a
    // phantom method.
    const segment = source
      .slice(re.lastIndex, i - 1)
      .replace(/\/\/[^\n]*/g, "")
      .replace(/\/\*[\s\S]*?\*\//g, "");
    blocks.set(name, { segment, extendsNames, end: i });
  }
  return blocks;
}

/** The full hand-written AppBindings surface: the AppBlocks declaration blocks
 *  (interface merging may split it) plus every interface on its `extends` chain,
 *  following `import type {...} from "./x"` hops into src/lib. Both declaration
 *  forms are collected - signature `Name(params): Ret` and property
 *  `Name: typeof GeneratedApp.Name;`. */
function parseBridgeAppBindings() {
  const bridge = readFileSync(bridgePath, "utf8");
  const libDir = join(repoRoot, "desktop/frontend/src/lib");
  const files = new Map([[".", parseInterfaceBlocks(bridge)]]);
  const importIndex = new Map(); // interface name -> module specifier
  for (const m of bridge.matchAll(/import type \{([^}]+)\} from "\.\/([^"]+)"/g)) {
    for (const name of m[1].split(",").map((s) => s.trim().split(" ")[0]).filter(Boolean)) {
      importIndex.set(name, m[2]);
    }
  }

  const segments = [];
  const visited = new Set();
  const queue = ["AppBindings"];
  while (queue.length > 0) {
    const name = queue.shift();
    if (visited.has(name)) continue;
    visited.add(name);
    const specifier = importIndex.get(name) ?? ".";
    if (!files.has(specifier)) {
      files.set(specifier, parseInterfaceBlocks(readFileSync(join(libDir, `${specifier}.ts`), "utf8")));
    }
    const block = files.get(specifier).get(name);
    if (!block) continue; // a type the chain references but that carries no members here
    segments.push(block.segment);
    for (const parent of block.extendsNames) queue.push(parent);
  }

  const methods = new Map();
  for (const segment of segments) {
    // Signature form: Name(params): Ret; params may wrap lines and contain
    // callback parens - arity comes from the balanced param list.
    const sigRe = /([A-Z][A-Za-z0-9]*)\s*\(/g;
    let match;
    while ((match = sigRe.exec(segment)) !== null) {
      const open = match.index + match[0].length - 1;
      const close = matchingParenFrom(segment, open);
      const paramText = segment.slice(open + 1, close);
      if (!methods.has(match[1])) {
        methods.set(match[1], { arity: paramArity(paramText), form: "signature" });
      }
    }
    // Property form: Name: typeof GeneratedApp.Name; (arity rides on wailsjs).
    for (const m of segment.matchAll(/([A-Z][A-Za-z0-9]*)\s*:\s*typeof GeneratedApp\./g)) {
      if (!methods.has(m[1])) methods.set(m[1], { arity: null, form: "property" });
    }
  }
  return methods;
}

const goMethods = parseGoAppMethods();
const generated = parseGeneratedBindings();
const bridge = parseBridgeAppBindings();

// ── wailsjs models.ts namespace drift registry (tl2058 S2, 拍板 1b) ──────────
// The settings view-projection domain moved to internal/desktop/settingsview;
// wails therefore emits those wire classes under the `settingsview` namespace
// instead of `main` (31 classes: the 24 settings view types + 7 same-mechanism
// leaf types the compiler surfaced). The exemption is ONE-TIME and fail-closed:
// the table below pins EVERY namespace's expected class count (33 namespaces,
// measured post-drift on 2026-12-06; pre-existing domains like session/worktree
// keep their counts, main dropped 318→287, settingsview=31). Any new namespace,
// any count change in any namespace, any settingsview class outside the
// registry, or a registry class shadowed in main = FAIL. New migrations must
// extend the table explicitly in the same change.
//
// 包143 manage 簇二刷登记（2026-12-07，判例①别名命名空间漂移豁免续）：本簇 12 类
// wire 类型别名迁 internal/desktop/session（M1 存储迁移视图 4 + M2 manage_sessions
// 视图 6 + ptree 下沉类型 2），session 9→28 中的其余 7 类增量属先簇滚合欠账
// （catalog/takeover/collab 合入时未同步本表），如实并账：main 287→268、session 9→28。
//
// 包143 tl2070 波1 三刷登记（2026-12-07，判例①别名命名空间漂移豁免续）：remote
// 泵链状态机段迁 internal/desktop/remote，4 类绑定面 wire 类型随域漂移
// （RemoteTabOpenOptions/RemoteAskAnswer/RemoteTabSnapshot/RemoteSessionView），
// 波2 manager 核再漂 13 类（RemoteHostView 族），main 264→251、
// desktopremote 4→17。tl2083 波3 批3 三刷：inbox 协议核漂 3 类
// （InboxSnapshotView/InboxItemView/InboxReceiptView——拍板批 Inbox*View 2 类
// +ItemView 传递依赖如实并账），main 251→248、desktopremote 17→20。前端零 wailsjs models import（remoteTypes.ts
// 手写镜像），零前端跟改。main 反影锁随白名单机制同步覆盖 desktopremote。
// tl2113 随件并账（2026-12-08）：tl2105b（393ef4b1dd）在 internal/eventwire/wire.go
// 新增 CompactionSegment，主仓当时未重跑 wails generate module 故 models.ts 滞后；
// 本件新增 ExportLogs() (string, error) 零新增 wire 类，重跑 wails generate module
// 后实测 eventwire 40→41（差集仅 CompactionSegment），如实并账。
const modelsPath = join(repoRoot, "desktop/frontend/wailsjs/go/models.ts");
const EXPECTED_NAMESPACE_CLASS_COUNTS = {
  agent: 12, appstate: 1, appstats: 2, billing: 4, botapp: 1, capdiag: 16,
  effort: 2,
  history: 2, // tl2314: FindPage and FindHit, read-only earlier-message search.
  // event 6 = 4 + CompactionSegment（tl2105b 增量3 393ef4b1dd）+ TurnUserMessage
  // （tl2355 6a240047b8 TURN_STARTED 携带 userMessage，wire 类随 regen 现形；
  // build r1 门禁拦=NAMESPACE 登记未同笔，本笔登记即收口）
  checkpoint: 2, collab: 7, collabchannel: 6, collabinbox: 12, config: 3,
  // collabinbox 12 = 11 + DirectChainEntry（tl2147 93f07ecbdc 对话链回放读口
  // 全文 Body 结构化 wire 类，包147 claims 在册；tl2147 合并点未含 bridge 门致
  // 漂移滞留到 build r2——合并点门清单判例：Go wire 类型引用变化件合并点必含
  // check:bridge-signatures）
  // tl2370: CompactionRunStats（分段压缩进度卡统计 wire 类）event 6→7 /
  // eventwire 41→42（2 个命名空间各 +1；build r3 门禁拦=并入未同笔）
  control: 3, desktopremote: 22, event: 7, eventwire: 42, evidence: 1,
  // tl2554: heartbeat adds TaskRef, TaskDetail and TaskUpdate. The event and
  // history projections share provider.HeartbeatReceipt.
  heartbeat: 8, homemigrate: 1,
  // main 251 = 246 + 5（tl2159 详情弹窗/写通道 wire 类：TasklistTaskDetail/
  // TasklistTimelineEntry/TasklistTaskSaveRequest/TasklistTaskSaveResult/
  // TasklistWriteProbe——同笔 regen+登记，包147 判例 wire 类型变化必随件并账）
  // main 253 = 251 + 2（tl2160 新建任务 wire 类：TasklistTaskAddRequest/
  // TasklistTaskAddResult——同笔 regen+登记惯例）
  // main 255 = 253 + 2（tl2420 目标版本 wire 类：TasklistVersion/
  // TasklistVersionsResult——同笔 regen+登记惯例）
  // main 256 = 255 + 1（tl2573 对话本地链接目标 wire 类：LocalLinkTargetView）
  // main 255 = 256 - 1（tl2595 运行中编辑重发退役：EditAndResendView wire 类
  // 随 App.EditAndResendForTab 桥接删除而消亡——删除同笔登记，计数随件下调）
  // provider 20 = 16 + 4（tl2498/8fd617702f ask 落盘新增 provider DTO 四类：
  // AskRecord/AskRecordAnswer/AskRecordOption/AskRecordQuestion——同笔 regen+
  // 登记惯例，先例 fa2da12f4b provider 15→16；tl1539 桌面侧段验收补登。
  // tl2657 定向 regen 同笔现形 CompletedRead/PausedRead/ReadCompletion/ReadPause
  // 只读 DTO 四类亦在列；双棒独立收口同值 20，滚合合一留痕）。
  main: 255, open: 2, plugin: 1, pluginpkg: 1, projectiondb: 1, provider: 20,
  // tl2671 build 门独立同笔收口 provider 16→20（三棒同值，滚合合一）。
  skill: 3, // tl2613: UsageReport, UsageItem, UsageRecord.
  session: 28, settingsview: 31, stats: 3, tabcore: 18, taskcatalog: 2,
  taskmonitor: 4, theme: 10, turnevent: 1, window: 1, workflow: 12, worktree: 6,
};
const SETTINGSVIEW_NAMESPACE_REGISTRY = new Set([
  "AgentView", "AlertLogUsageView", "BotAccessView", "BotAllowlistView",
  "BotConnectionCredentialView", "BotConnectionSessionMappingView", "BotConnectionView",
  "BotControlView", "BotPairingView", "BotRouteView", "BotSelfUserIDsView",
  "BotSettingsView", "DesktopStartupSettingsView", "DingtalkBotView", "FeishuBotView",
  "NetworkProxyView", "NetworkView", "PermissionsView", "ProviderModelCapabilityUpdate",
  "ProviderModelCapabilityView", "ProviderModelCatalogUpdate", "ProviderModelOverrideView",
  "ProviderPresetView", "ProviderView", "QQBotView", "RepairGuidanceView", "SandboxView",
  "SettingsView", "ShellCapabilityView", "ShellInstallActionView", "WeixinBotView",
]);
// tl2087：effort 域迁包（internal/desktop/effort）后 wire 类型 EffortInfo/
// EffortDomainView 随源包进 effort 命名空间（根 effort_shims.go 以 = 别名保根，
// settingsview_shims.go tl2058 S2 先例同款；登记清单之外的新漂移仍然红灯）。
const EFFORT_NAMESPACE_REGISTRY = new Set([
  "EffortDomainView", "EffortInfo",
]);
const DESKTOPREMOTE_NAMESPACE_REGISTRY = new Set([
  // 波1：泵链状态机段（4 类）
  "RemoteAskAnswer", "RemoteSessionView", "RemoteTabOpenOptions", "RemoteTabSnapshot",
  // 波2：serve 段（13 类，manager/kernel 视图 DTO）
  "RemoteConnectionErrorDetailsView", "RemoteConnectionStatusView", "RemoteDirEntry",
  "RemoteFilePreview", "RemoteFingerprintView", "RemoteForwardInput", "RemoteForwardView",
  "RemoteHostInput", "RemoteHostView", "RemoteKnownHostLocationView", "RemoteSecretPromptView",
  "RemoteServerView", "RemoteWriteResult",
  // tl2167：属性浮卡 wire 类（RemoteFileInfo 大小/权限位/修改时间视图）
  "RemoteFileInfoView",
  // tl2083 波3 批3：inbox 协议核（3 类——拍板批 Inbox*View 2 类+ItemView 传递依赖，实测并账）
  "InboxItemView", "InboxReceiptView", "InboxSnapshotView",
  // tl2188r5：DirPager 分页视图（sftpfs wire 类，RemoteDirPageView 1 类）
  "RemoteDirPageView",
]);

function checkModelsNamespaceRegistry(problems) {
  let text;
  try {
    text = readFileSync(modelsPath, "utf8");
  } catch {
    problems.push(
      "models.ts namespace registry: desktop/frontend/wailsjs/go/models.ts is missing - run `wails generate module` in desktop/ before gating",
    );
    return;
  }
  const namespaces = {};
  const nsRe = /export namespace ([A-Za-z0-9_]+) \{/g;
  let m;
  while ((m = nsRe.exec(text)) !== null) {
    const start = m.index + m[0].length;
    let depth = 1;
    let i = start;
    while (i < text.length && depth > 0) {
      if (text[i] === "{") depth++;
      else if (text[i] === "}") depth--;
      i++;
    }
    const body = text.slice(start, i - 1);
    namespaces[m[1]] = new Set();
    const classRe = /export class ([A-Za-z0-9_]+)/g;
    let c;
    while ((c = classRe.exec(body)) !== null) namespaces[m[1]].add(c[1]);
  }
  for (const ns of Object.keys(namespaces)) {
    if (!(ns in EXPECTED_NAMESPACE_CLASS_COUNTS)) {
      problems.push(
        `models.ts namespace registry: unexpected namespace \`${ns}\` (${namespaces[ns].size} classes) - new namespace drift is not covered by the tl2058 S2 exemption; extend EXPECTED_NAMESPACE_CLASS_COUNTS explicitly in the same change`,
      );
    }
  }
  for (const [ns, want] of Object.entries(EXPECTED_NAMESPACE_CLASS_COUNTS)) {
    const got = namespaces[ns];
    if (!got) {
      problems.push(
        `models.ts namespace registry: namespace \`${ns}\` (${want} classes) is missing from models.ts - the registered shape regressed; run \`wails generate module\``,
      );
      continue;
    }
    if (got.size !== want) {
      problems.push(
        `models.ts namespace registry: namespace \`${ns}\` has ${got.size} classes, expected ${want} - new unregistered drift or a regression; if intentional, update EXPECTED_NAMESPACE_CLASS_COUNTS explicitly in the same change`,
      );
    }
  }
  // Per-namespace whitelist + main 反影锁（tl2070 泛化：settingsview 先例机制
  // 覆盖所有登记过漂移的命名空间）。
  const namespaceRegistries = {
    settingsview: SETTINGSVIEW_NAMESPACE_REGISTRY,
    effort: EFFORT_NAMESPACE_REGISTRY,
    desktopremote: DESKTOPREMOTE_NAMESPACE_REGISTRY,
  };
  for (const [ns, registry] of Object.entries(namespaceRegistries)) {
    const got = namespaces[ns];
    if (!got) continue; // missing-namespace already reported above
    for (const cls of got) {
      if (!registry.has(cls)) {
        problems.push(
          `models.ts namespace registry: class ${ns}.${cls} is not in the ${ns} registry - extend the registry explicitly in the same change or fix the type's home package`,
        );
      }
    }
    for (const cls of registry) {
      if (!got.has(cls)) {
        problems.push(
          `models.ts namespace registry: registered class ${ns}.${cls} is missing from models.ts - the registered drift regressed; run \`wails generate module\``,
        );
      }
      if (namespaces.main && namespaces.main.has(cls)) {
        problems.push(
          `models.ts namespace registry: class ${cls} is declared in BOTH main and ${ns} namespaces - a shadowing type exists in package main; remove it (aliases in the root shims file are the sanctioned root-side form)`,
        );
      }
    }
  }
}

const problems = [];

if (generated.size === 0) {
  console.error("check-bridge-signatures: FAIL");
  console.error(
    "  - desktop/frontend/wailsjs/go/main/App.d.ts is missing or has no bindings.\n" +
      "    The gitignored wailsjs is part of the contract chain: generate it before\n" +
      "    typechecking - run `wails generate module` in desktop/ (the pinned CLI is\n" +
      "    installed by `make wails-install`).",
  );
  process.exit(1);
}

// Go vs wailsjs: the freshness probe (content-based, not mtime-based).
for (const [name, go] of goMethods) {
  const gen = generated.get(name);
  if (!gen) {
    if (go.constrained) continue; // another platform's binding; may be absent
    problems.push(
      `${name}: bound App method (${go.file}) is missing from wailsjs App.d.ts - wailsjs is stale; run \`wails generate module\` in desktop/`,
    );
  } else if (gen.arity !== go.arity) {
    problems.push(
      `${name}: Go signature has ${go.arity} param(s) but wailsjs binding has ${gen.arity} - wailsjs is stale; run \`wails generate module\` in desktop/`,
    );
  }
}
for (const name of generated.keys()) {
  if (!goMethods.has(name)) {
    problems.push(
      `${name}: wailsjs binds it but no App method in desktop/ matches - the method was retired from Go; run \`wails generate module\` in desktop/`,
    );
  }
}

// wailsjs vs bridge.ts: entries the hand-written contract DOES declare must
// track the generated signature. Generated methods without a declaration are
// the existing runtime-delegation segment (call sites drive declarations, and
// several call sites feature-probe via `typeof app.X === "function"`), so they
// are counted in the summary rather than failed - declaring a method stays the
// developer's move the first time a component calls it.
let undeclared = 0;
for (const name of generated.keys()) {
  if (!bridge.has(name)) undeclared += 1;
}
for (const [name, entry] of bridge) {
  const gen = generated.get(name);
  if (gen) {
    if (entry.arity !== null && entry.arity !== gen.arity) {
      problems.push(
        `${name}: AppBindings declares ${entry.arity} param(s) but the generated binding has ${gen.arity} - mirror the current signature`,
      );
    }
    continue;
  }
  const go = goMethods.get(name);
  if (go?.constrained) continue; // another platform's binding; not in this d.ts
  if (KNOWN_MANUAL_ONLY[name]) continue; // documented debt, counted in the summary
  problems.push(
    `${name}: declared in AppBindings but absent from wailsjs App.d.ts` +
      (go ? ` (Go binding surface has it only behind a build tag; not verifiable here)` : " - dead contract, remove it or restore the Go method"),
  );
}

// Registry hygiene: a KNOWN_MANUAL_ONLY name that started resolving must leave
// the registry (upper-bound + new-is-red discipline).
for (const name of Object.keys(KNOWN_MANUAL_ONLY)) {
  if (generated.has(name)) {
    problems.push(
      `${name}: KNOWN_MANUAL_ONLY entry is stale - the method now resolves in wailsjs; remove the registry entry`,
    );
  }
}

checkModelsNamespaceRegistry(problems);

if (problems.length > 0) {
  console.error("check-bridge-signatures: FAIL");
  for (const problem of problems) console.error(`  - ${problem}`);
  console.error(
    `\n${problems.length} drift item(s) across ${goMethods.size} Go App method(s), ` +
      `${generated.size} generated binding(s), ${bridge.size} AppBindings entries.`,
  );
  process.exit(1);
}
console.log(
  `check-bridge-signatures: OK (${goMethods.size} Go App method(s), ${generated.size} generated binding(s), ` +
    `${bridge.size} AppBindings entries, ${undeclared} generated-but-undeclared (runtime delegation), ` +
    `${Object.keys(KNOWN_MANUAL_ONLY).length} documented manual-only debt: ` +
    `${Object.keys(KNOWN_MANUAL_ONLY).join(", ")})`,
);
