#!/usr/bin/env node
// tl2359 B2：桌面 WireEvent 顶层字段来源检查（独立子检查）。
//
// 目标：Go 实际可发的顶层键与前端声明的传输键做集合差，历史误拼（tl2356 的
// msgId/messageId 错配形态）在检查层被拦截，而不是只靠消费侧测试。
//
// 与 scripts/check-bridge-json-tags.mjs 的分工（该脚本保持单独可用、不扩大）：
//   - 旧桥检查只读普通接口、行首属性及直接标签，不展开本组类型（WireEvent
//     经 wails 事件总线内联传输，没有命名 Go 绑定可对；且 types.ts:555 的
//     `runtimeEpoch?: string; sessionGeneration?: number;` 同行双字段会被行首
//     正则漏掉）。本子检查专为这一组类型服务。
//
// 做法：
//   - 前端用 frontend 已安装的 typescript 编译器语法树读取
//     src/lib/types.ts 的 WireEvent 与 src/lib/recoveryStatus.ts 的
//     RecoveryEventFields，验证继承确实存在，逐 PropertySignature 取传输键
//     （AST 不依赖行首，天然覆盖制表符与同行多字段）。
//   - 后端仅取 eventwire.Event → WireEventTab → CorrelatedWireEventTab 三层
//     显式 JSON 标签（internal/eventwire/event.go + desktop/internal/desktop/
//     tabcore/types.go），核验嵌入关系，剥离 omitempty。只认已明确支持的
//     声明：源不存在、解析为空、未知嵌入、属性无法识别均非零退出并打印定位。
//   - 红线：TS 传输键 − Go 可发键 必须 ≡ ∅（前端独有键=声明了 Go 发不出的
//     键）；messageId 双侧必须存在；继承必须存在。Go 独有键（如
//     runtimeState / sessionCurrent）允许存在，仅信息性输出——后端新增可选
//     字段不卡前端（消费侧忽略未知字段）。
//   - `--selftest`：同一检查函数的突变对照（内存副本，不写盘）。当前源通过；
//     TS 改名退回 msgId 红；删继承红；丢外层红；两侧删 messageId 红；Go 新增
//     可选字段通过；git 可达时另用 `git show 26f844998a^:desktop/frontend/src/
//     lib/types.ts` 回放 tl2356 修复前形态红（缺旧历史时跳过——突变对照本身
//     就是独立确定性对照，日常检查不依赖 Git 历史）。
//
// 用法（cwd 无关，路径从本文件推导）：
//   node scripts/check-wire-contract.mjs            # 当前源检查（被
//     check-all-parallel.mjs 以 check:wire-contract 调用）
//   node scripts/check-wire-contract.mjs --selftest # 突变对照

import { execFileSync } from "node:child_process";
import { createRequire } from "node:module";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url)); // frontend/scripts
const frontendRoot = resolve(here, "..");              // desktop/frontend
const repoRoot = resolve(frontendRoot, "..", "..");    // 仓根（worktree 根）

const TS_TYPES = resolve(frontendRoot, "src/lib/types.ts");
const TS_RECOVERY = resolve(frontendRoot, "src/lib/recoveryStatus.ts");
const GO_EVENT = resolve(repoRoot, "internal/eventwire/event.go");
const GO_TABCORE = resolve(repoRoot, "desktop/internal/desktop/tabcore/types.go");

// tl2356 修复提交：其父提交的 types.ts 还在用误拼键 msgId（回放对照用）。
const TL2356_COMMIT = "26f844998a";

// ── 检查函数（纯函数，selftest 用内存副本复用同一实现）────────────────────
/**
 * @param {{types: string, recovery: string, goEvent: string, goTabcore: string, sources?: Record<string,string>}} src
 * 源文本集合。sources 用于错误定位（键=虚拟文件名）。
 * @returns {{ok: boolean, problems: string[], tsKeys: Set<string>, goKeys: Set<string>, goOnlyKeys: string[]>}}
 */
export function checkWireContract(src) {
  const problems = [];
  const at = (file, msg) => `[${file}] ${msg}`;

  // ── 前端：TypeScript AST ────────────────────────────────────────────────
  let ts;
  try {
    ts = createRequire(import.meta.url)("typescript");
  } catch (err) {
    return { ok: false, problems: [at("typescript", `frontend 已安装的 typescript 解析失败（需在 frontend 环境执行）: ${String(err)}`)], tsKeys: new Set(), goKeys: new Set(), goOnlyKeys: [], tsOnly: [] };
  }

  function parseInterface(fileName, source, wanted) {
    const sf = ts.createSourceFile(fileName, source, ts.ScriptTarget.Latest, true);
    let found = null;
    for (const stmt of sf.statements) {
      if (ts.isInterfaceDeclaration(stmt) && stmt.name.text === wanted) { found = stmt; break; }
    }
    if (!found) return { error: at(fileName, `interface ${wanted} 不存在或解析为空`) };
    const keys = new Set();
    for (const member of found.members) {
      if (!ts.isPropertySignature(member) || !member.name) {
        problems.push(at(fileName, `${wanted} 存在无法识别的成员形态（index signature / method？）:${member.getText(sf).slice(0, 60)}`));
        continue;
      }
      keys.add(member.name.getText(sf));
    }
    return { keys, node: found, sf };
  }

  const wire = parseInterface("types.ts", src.types, "WireEvent");
  if (wire.error) problems.push(wire.error);
  const rec = parseInterface("recoveryStatus.ts", src.recovery, "RecoveryEventFields");
  if (rec.error) problems.push(rec.error);

  const tsKeys = new Set();
  if (wire.keys) for (const k of wire.keys) tsKeys.add(k);
  if (rec.keys) for (const k of rec.keys) tsKeys.add(k);

  // 继承必须确实存在：WireEvent extends RecoveryEventFields（删继承=tl2256 的
  // recovery/retryAttempt/retryMax 三键静默失联，K9 之外的重试恢复面断供）。
  if (wire.node && rec.node) {
    const heritage = (wire.node.heritageClauses ?? []).some((c) =>
      c.token === ts.SyntaxKind.ExtendsKeyword &&
      c.types.some((t) => t.expression.getText(wire.sf) === "RecoveryEventFields"));
    if (!heritage) problems.push(at("types.ts", "WireEvent 未继承 RecoveryEventFields（extends 缺失——恢复字段面将从传输键集静默消失）"));
  }

  // 同行双字段哨兵（旧行首正则会漏掉 types.ts:555 的
  // `runtimeEpoch?: string; sessionGeneration?: number;`）：这两个键必须在
  // AST 解析结果里，缺任何一个=解析器漏读，检查自身失效。
  for (const k of ["runtimeEpoch", "sessionGeneration"]) {
    if (wire.keys && !wire.keys.has(k)) {
      problems.push(at("types.ts", `WireEvent 未解析到 ${k}（同行双字段哨兵——AST 解析漏读即红）`));
    }
  }

  // ── 后端：三层显式 JSON 标签 + 嵌入核验 ─────────────────────────────────
  /** 解析一个 Go struct body：返回 {jsonName, tag} 字段与匿名嵌入列表。
   *  只认两种声明形态：`Name type \`json:"..."\`` 与整行匿名嵌入；其余行
   *  （剥注释后）视为无法识别并产出问题。 */
  function parseGoStruct(fileName, typeName, wanted) {
    const source = fileName === "event.go" ? src.goEvent : src.goTabcore;
    const declRe = new RegExp(`type ${wanted} struct \\{`);
    const decl = declRe.exec(source);
    if (!decl) return { error: at(fileName, `type ${wanted} struct 不存在或解析为空`) };
    let depth = 1;
    let i = decl.index + decl[0].length;
    while (i < source.length && depth > 0) {
      if (source[i] === "{") depth += 1;
      else if (source[i] === "}") depth -= 1;
      i += 1;
    }
    if (depth !== 0) return { error: at(fileName, `type ${wanted} struct 花括号不平衡`) };
    const body = source
      .slice(decl.index + decl[0].length, i - 1)
      .replace(/\/\/[^\n]*/g, "")
      .replace(/\/\*[\s\S]*?\*\//g, "");
    const fields = [];
    const embeds = [];
    for (let line of body.split("\n")) {
      line = line.trim();
      if (line === "") continue;
      if (line === wanted) continue; // 嵌入自身名的自引用形态（不可能，防御）
      const tagged = /^([A-Z]\w*)\s+\S.*\s+`([^`]*)`$/.exec(line);
      if (tagged) {
        const jsonTag = /json:"([^"]*)"/.exec(tagged[2]);
        if (!jsonTag) {
          problems.push(at(fileName, `${wanted}.${tagged[1]} 无 json 标签（只认显式标签声明）: ${line.slice(0, 70)}`));
          continue;
        }
        const name = jsonTag[1].split(",")[0];
        if (name === "-") continue; // 显式不序列化：不进可发键集
        fields.push({ goName: tagged[1], jsonName: name });
        continue;
      }
      // 匿名嵌入：整行就是类型名。
      if (/^[A-Za-z_][\w.]*$/.test(line)) {
        embeds.push(line);
        continue;
      }
      problems.push(at(fileName, `${wanted} 存在无法识别的属性行: ${line.slice(0, 80)}`));
    }
    return { fields, embeds };
  }

  const goEvent = parseGoStruct("event.go", "Event", "Event");
  if (goEvent.error) problems.push(goEvent.error);
  const goTab = parseGoStruct("types.go", "WireEventTab", "WireEventTab");
  if (goTab.error) problems.push(goTab.error);
  const goCorr = parseGoStruct("types.go", "CorrelatedWireEventTab", "CorrelatedWireEventTab");
  if (goCorr.error) problems.push(goCorr.error);

  const goKeys = new Set();
  // 嵌入核验：嵌入链 WireEventTab ⊃ eventwire.Event、CorrelatedWireEventTab ⊃
  // WireEventTab；Event 是链头自身无嵌入（嵌入数必须恰为 0）。未知嵌入=键来源
  // 不明，键集不再可信。
  const embedRules = [
    { struct: "Event", layer: goEvent, want: [], file: "event.go" },
    { struct: "WireEventTab", layer: goTab, want: ["eventwire.Event"], file: "types.go" },
    { struct: "CorrelatedWireEventTab", layer: goCorr, want: ["WireEventTab"], file: "types.go" },
  ];
  for (const rule of embedRules) {
    if (!rule.layer || rule.layer.error) continue;
    if (rule.layer.embeds.length !== rule.want.length) {
      problems.push(at(rule.file, `${rule.struct} 匿名嵌入数=${rule.layer.embeds.length}（${rule.layer.embeds.join(", ") || "无"}），期望恰为 ${rule.want.join(" + ")}`));
      continue;
    }
    for (const want of rule.want) {
      if (!rule.layer.embeds.includes(want)) {
        problems.push(at(rule.file, `${rule.struct} 缺匿名嵌入 ${want}（实际 ${rule.layer.embeds.join(", ")}）`));
      }
    }
    for (const f of rule.layer.fields) goKeys.add(f.jsonName);
  }

  // ── 红线：集合差与双侧断言 ─────────────────────────────────────────────
  const tsOnly = [...tsKeys].filter((k) => !goKeys.has(k));
  if (tsOnly.length > 0) {
    problems.push(at("集合差", `前端独有键（TS 声明但 Go 发不出）${tsOnly.length} 个：${tsOnly.sort().join(", ")}`));
  }
  if (!tsKeys.has("messageId")) problems.push(at("types.ts", "WireEvent 缺 messageId 声明（tl2256 durable id 消费面断供）"));
  if (!goKeys.has("messageId")) problems.push(at("event.go", "eventwire.Event 缺 messageId JSON 标签（tl2256 durable id 发送面断供）"));

  const goOnlyKeys = [...goKeys].filter((k) => !tsKeys.has(k)).sort();
  const tsOnlyKeys = tsOnly.sort();
  return { ok: problems.length === 0, problems, tsKeys, goKeys, goOnlyKeys, tsOnly: tsOnlyKeys };
}

// ── selftest：同一检查函数的突变对照 ───────────────────────────────────────
function runSelftest(realSrcArg) {
  const real = checkWireContract(realSrcArg);
  const results = [];
  const expect = (label, cond) => {
    results.push({ label, ok: cond });
  };

  expect("当前源通过", real.ok);

  // ① TS 改名退回 msgId（tl2356 错配回潜形态）→ 红。
  const renamed = checkWireContract({
    ...realSrc,
    types: realSrc.types.replace("messageId?: string;", "msgId?: string;"),
  });
  expect("TS messageId 改名 msgId → 红", !renamed.ok && renamed.tsOnly.includes("msgId") && renamed.problems.some((p) => p.includes("messageId")));
  expect("改名对照点名 msgId", renamed.problems.some((p) => p.includes("msgId")));

  // ② 删继承 → 红。
  const noExtends = checkWireContract({
    ...realSrc,
    types: realSrc.types.replace("export interface WireEvent extends RecoveryEventFields {", "export interface WireEvent {"),
  });
  expect("删 extends RecoveryEventFields → 红", !noExtends.ok && noExtends.problems.some((p) => p.includes("RecoveryEventFields")));

  // ③ 丢外层（CorrelatedWireEventTab 不再包 WireEventTab）→ submissionId 失源 → 红。
  const noOuter = checkWireContract({
    ...realSrc,
    goTabcore: realSrc.goTabcore
      .replace("type CorrelatedWireEventTab struct {\n\tWireEventTab\n\tSubmissionID string `json:\"submissionId,omitempty\"`\n}", "type CorrelatedWireEventTab struct {\n\tSubmissionID string `json:\"submissionId,omitempty\"`\n}"),
  });
  expect("丢外层嵌入 → 红", !noOuter.ok && noOuter.tsOnly.includes("submissionId"));

  // ④a 两侧都删 messageId → 双侧断言红（独立于集合差路径）。
  const noIdBoth = checkWireContract({
    ...realSrc,
    types: realSrc.types.replace("messageId?: string;", ""), // types.ts 首个出现=WireEvent 的声明（554 行）
    goEvent: realSrc.goEvent.replace('json:"messageId,omitempty"', 'json:"messageIdOld,omitempty"'),
  });
  expect("两侧删 messageId → 红（双侧断言，非集合差）",
    !noIdBoth.ok && noIdBoth.tsOnly.length === 0 && noIdBoth.problems.some((p) => p.includes("messageId")));

  // ④b 仅 Go 侧 messageId 键漂移 → 集合差红。
  const goRename = checkWireContract({
    ...realSrc,
    goEvent: realSrc.goEvent.replace('json:"messageId,omitempty"', 'json:"messageIdOld,omitempty"'),
  });
  expect("Go messageId 键漂移 → 红", !goRename.ok && goRename.tsOnly.includes("messageId"));

  // ⑤ Go 新增可选字段 → 通过（Go 独有键信息性，不卡演进）。
  const extra = checkWireContract({
    ...realSrc,
    goEvent: realSrc.goEvent.replace("type Event struct {", "type Event struct {\n\tExtraProbe string `json:\"extraProbe2359,omitempty\"`"),
  });
  expect("Go 新增可选字段 → 通过", extra.ok && extra.goOnlyKeys.includes("extraProbe2359"));

  // ⑥ Go 侧无标签字段 / 未知嵌入 → 非零退出（解析只认明确声明）。
  const untagged = checkWireContract({
    ...realSrc,
    goEvent: realSrc.goEvent.replace("type Event struct {", "type Event struct {\n\tExtraProbe string"),
  });
  expect("Go 无标签字段 → 红", !untagged.ok && untagged.problems.some((p) => p.includes("无 json 标签") || p.includes("无法识别的属性行")));
  const unknownEmbed = checkWireContract({
    ...realSrc,
    goTabcore: realSrc.goTabcore.replace("type CorrelatedWireEventTab struct {\n\tWireEventTab", "type CorrelatedWireEventTab struct {\n\tSomeOtherTab"),
  });
  expect("未知嵌入 → 红", !unknownEmbed.ok && unknownEmbed.problems.some((p) => p.includes("缺匿名嵌入 WireEventTab")));

  // ⑦ 源为空/不存在形态 → 红（确定性对照，不依赖 Git）。
  const emptySrc = checkWireContract({ ...realSrc, types: "export interface Other { x?: string }" });
  expect("types.ts 解析为空 → 红", !emptySrc.ok && emptySrc.problems.some((p) => p.includes("不存在或解析为空")));

  // ⑧ git 可达时回放 tl2356 修复前 types.ts（旧键 msgId）→ 红。
  let gitReplayed = null;
  try {
    const old = execFileSync("git", ["-C", repoRoot, "show", `${TL2356_COMMIT}^:desktop/frontend/src/lib/types.ts`], { encoding: "utf8" });
    const replay = checkWireContract({ ...realSrc, types: old });
    gitReplayed = !replay.ok && replay.tsOnly.includes("msgId");
    expect("git 回放 26f844998a^ types.ts（msgId 形态）→ 红", gitReplayed);
  } catch {
    process.stdout.write(`  SKIP  git 回放（${TL2356_COMMIT}^ 不可达）——突变对照①-⑦已是不依赖 Git 的独立确定性对照\n`);
    gitReplayed = "skipped";
  }

  const failedCases = results.filter((r) => !r.ok);
  for (const r of results) process.stdout.write(`  ${r.ok ? "PASS" : "FAIL"}  selftest: ${r.label}\n`);
  if (failedCases.length > 0) {
    process.stdout.write(`\nselftest ${failedCases.length}/${results.length} 项失败\n`);
    return false;
  }
  process.stdout.write(`  selftest ${results.length} 项对照全部通过${gitReplayed === "skipped" ? "（git 回放项跳过）" : ""}\n`);
  return true;
}

// ── CLI ────────────────────────────────────────────────────────────────────
const realSrc = {
  types: readFileSync(TS_TYPES, "utf8"),
  recovery: readFileSync(TS_RECOVERY, "utf8"),
  goEvent: readFileSync(GO_EVENT, "utf8"),
  goTabcore: readFileSync(GO_TABCORE, "utf8"),
};

const mode = process.argv[2] ?? "";
if (mode === "--selftest") {
  process.exitCode = runSelftest(realSrc) ? 0 : 1;
} else if (mode === "") {
  const real = checkWireContract(realSrc);
  process.stdout.write(`  wire-contract: TS 传输键 ${real.tsKeys.size} 个 / Go 可发键 ${real.goKeys.size} 个（Event+WireEventTab+CorrelatedWireEventTab）\n`);
  if (real.goOnlyKeys.length > 0) {
    process.stdout.write(`  wire-contract: Go 独有键（允许存在，消费侧忽略未知字段）：${real.goOnlyKeys.join(", ")}\n`);
  }
  if (!real.ok) {
    for (const p of real.problems) process.stdout.write(`  FAIL  ${p}\n`);
    process.stdout.write(`  wire-contract 检查失败：${real.problems.length} 个问题\n`);
    process.exitCode = 1;
  } else {
    process.stdout.write(`  wire-contract 检查通过（TS−Go 集合差=∅，messageId 双侧在场，继承与嵌入链完整）\n`);
  }
} else {
  process.stdout.write(`用法: node scripts/check-wire-contract.mjs [--selftest]\n`);
  process.exitCode = 2;
}
