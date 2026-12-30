// Run: node scripts/tsx-test.mjs src/__tests__/tl2572-settings-dead-keys.test.ts
//
// tl2572（包 172）设置词典退役键负钉。
//
// 背景：tl2563 第二阶段列出 23 条词典键，源码里找不到字面量。本件逐条核实
// （静态第二遍 + 运行时探针）后确认其中 22 条已退役——最后引用随对应控件或
// 说明行一起移除，三语一并删除。第 23 条 settings.localserver.desc 三语本就无此
// 键，只需钉住「保持不存在」，相似的 localserver.desc 不在本件范围。
//
// 删键的真实风险是「运行时拼出来的键被删后，键名原文直接显示给用户」，所以
// 光钉「三语都不再含该键」不够，这里同时钉住四件事：
//  ① 三语退役键负钉：值面（key in dict）与源文本面（"key" 字面量）都不存在，
//     en / zh / zh-TW 各一条——把键加回任何一语即红；
//  ② 源码零引用：src/ 下非测试、非词典文件不得再出现这些键——再引用即红
//     （静态引用同时会被 tsc 拦：DictKey = keyof typeof en）；
//  ③ 拼接键排除：源码里所有 `settings.…${ 动态模板的静态前缀，都不得成为任一
//     退役键的前缀——新增一个能拼出退役键的模板即红；
//  ④ 守门自证：扫描确实读到设置页主体文件、确实能找到活键引用、确实收集到
//     模板前缀——避免「空扫描全绿」（零命中不算通过）。
//
// 历史说明：任务 155 / tl1337 / tl1787 当年选择「渲染退役、键保留在册」，其
// 断言已随本件改为退役负钉（见这三个测试文件内的 tl2572 注记）。

import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

const srcDir = fileURLToPath(new URL("..", import.meta.url));
const localePath = (name: "en" | "zh" | "zh-TW"): string =>
  fileURLToPath(new URL(`../locales/${name}.ts`, import.meta.url));

// 22 条已删键（顺序同任务书）。第 23 条单列在文末。
const RETIRED_KEYS = [
  "settings.modelCapabilityFilter.retired",
  "settings.webSearchModelHint",
  "settings.subagentHint",
  "settings.sessionStorageHint",
  "settings.compactRatioCustomHint",
  "settings.quickCommandsHint",
  "settings.contextBudgetCompressHint",
  "settings.modelRangesCompactHint",
  "settings.rangesFoldVetoHint",
  "settings.rangesFoldVetoHintOn",
  "settings.modelContextWindowGuide",
  "settings.providerReasoningProtocolHint",
  "settings.botSimpleHint",
  "settings.botMobileRemoteLoopbackNotice",
  "settings.botControlApiHint",
  "settings.yoloHint",
  "settings.addProvider.preset.stepfunResponsesDesc",
  "settings.hookMatchHint",
  "settings.sessionVersions.hint",
  "settings.recoveryCopiesPreviewFeedWarm",
  "settings.recoveryCopiesMainFileHint",
  "settings.recoveryCopiesScanFirstBody",
] as const;

const ABSENT_FROM_START = "settings.localserver.desc";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

// ── ① 三语退役键负钉 ───────────────────────────────────────────────────────
const DIALECTS = [
  ["en", en],
  ["zh", zh],
  ["zh-TW", zhTW],
] as const;

console.log("\ntl2572 settings dead keys (retired keys stay gone, three locales)");
for (const [name, dict] of DIALECTS) {
  const inValues = RETIRED_KEYS.filter((key) => key in dict);
  ok(inValues.length === 0, `${name} drops all ${RETIRED_KEYS.length} tl2572 retired keys (value level; back: ${JSON.stringify(inValues)})`);

  const source = readFileSync(localePath(name), "utf8");
  const inSource = RETIRED_KEYS.filter((key) => source.includes(`"${key}"`));
  ok(inSource.length === 0, `${name} locale source has no retired-key residue (double-quoted key literal; back: ${JSON.stringify(inSource)})`);

  ok(!(ABSENT_FROM_START in dict) && !source.includes(`"${ABSENT_FROM_START}"`),
    `${name} keeps settings.localserver.desc absent (it never existed in any dialect)`);
}

// ── 源码扫描（② 零引用 / ③ 模板前缀 / ④ 自证 共用一次遍历）────────────────
// 只走 src/ 的普通文件；跳过词典、测试与依赖目录（node_modules 是指向别的树的
// 目录联接，Dirent 对联接报符号链接，不跟进）。
const SKIP_DIRS = new Set(["node_modules", "__tests__", "locales"]);
const SCANNED_EXT = /\.(ts|tsx|mts|js|mjs|cjs|json|ya?ml)$/;
function collectSourceFiles(dir: string, out: string[]): void {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (SKIP_DIRS.has(entry.name)) continue;
      collectSourceFiles(`${dir}/${entry.name}`, out);
    } else if (SCANNED_EXT.test(entry.name)) {
      out.push(`${dir}/${entry.name}`);
    }
  }
}
const sourceFiles: string[] = [];
collectSourceFiles(srcDir.replace(/[\\/]$/, ""), sourceFiles);
const rel = (full: string): string => full.slice(srcDir.length).replace(/\\/g, "/");

const templatePrefixes = new Set<string>();
const references: string[] = [];
const LIVE_KEY = "settings.restartRequired";
const LIVE_TEMPLATE_KEY = "settings.sessionStorage.stage.v3_only";
let liveKeySeen = false;
for (const file of sourceFiles) {
  const text = readFileSync(file, "utf8");
  if (text.includes(LIVE_KEY)) liveKeySeen = true;
  for (const key of RETIRED_KEYS) {
    if (text.includes(key)) references.push(`${rel(file)} -> ${key}`);
  }
  for (const match of text.matchAll(/`settings\.[A-Za-z0-9_.]*\$\{/g)) {
    templatePrefixes.add(match[0].slice(1, -2));
  }
}

// ── ② 源码零引用 ───────────────────────────────────────────────────────────
ok(references.length === 0, `no source file references a tl2572 retired key (scanned ${sourceFiles.length} files; hits: ${JSON.stringify(references)})`);

// ── ③ 拼接键排除 ───────────────────────────────────────────────────────────
const reachable: string[] = [];
for (const key of RETIRED_KEYS) {
  for (const prefix of templatePrefixes) {
    if (key.startsWith(prefix)) reachable.push(`${key} <- \`${prefix}\${…}\``);
  }
}
ok(reachable.length === 0, `no settings.* template prefix can compose a tl2572 retired key (${templatePrefixes.size} prefixes; reachable: ${JSON.stringify(reachable)})`);

// ── ④ 守门自证（零命中不算通过）────────────────────────────────────────────
const ANCHOR_FILES = [
  "components/SettingsPanel.tsx",
  "components/ExperimentalLabSection.tsx",
  "lab/lab-layout.yaml",
];
const scanned = new Set(sourceFiles.map(rel));
for (const anchor of ANCHOR_FILES) {
  ok(scanned.has(anchor), `scanner actually read ${anchor}`);
}
ok(liveKeySeen, `scanner finds a live key reference (${LIVE_KEY}) — the reference scan is not blind`);
ok(templatePrefixes.has("settings.sessionStorage.stage.")
  && [...templatePrefixes].some((prefix) => LIVE_TEMPLATE_KEY.startsWith(prefix)),
  `template scan collects real prefixes (has settings.sessionStorage.stage.; ${LIVE_TEMPLATE_KEY} is template-reachable)`);

// 三语键集一致：三语一起删的落点（zh / zh-TW 以 Record<DictKey, string> 在编译期强制，
// 这里在测试面再钉一次，防止只删一语后靠运行时回退到英文而无人察觉）。
const enKeys = Object.keys(en).sort().join("\n");
ok(Object.keys(zh).sort().join("\n") === enKeys, "zh key set mirrors en exactly");
ok(Object.keys(zhTW).sort().join("\n") === enKeys, "zh-TW key set mirrors en exactly");

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
