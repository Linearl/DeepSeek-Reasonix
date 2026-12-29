// Development-only narrowing of the canonical CI plan. Never invent commands or
// infer a pass for commands outside the selection.
import { execFileSync } from "node:child_process";
import { readFileSync, readdirSync } from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";

const prefix = "desktop/frontend/";
const testFile = /(?:\.test\.tsx?|\/history-performance-benchmark\.tsx)$/;
const shared = /^src\/(?:App\.|main\.|lib\/(?:useController|i18n)\.|locales\/|styles(?:\/|\.)|vite-env\.|.*\.d\.ts$)/;
const code = /^src\/.*\.(?:tsx?|jsx?|css|yaml|json)$/;
const require = createRequire(import.meta.url);

function result(plan, mode, reasons, details = {}) {
  if (!plan.length) throw new Error("No matching frontend tests; refusing an empty run");
  return { selectedPlan: plan, scope: { mode, reasons, ...details } };
}

function reviewRequired(changes, reasons) {
  return { selectedPlan: [], scope: { mode: "review-required", reasons, changes } };
}

function gitChanges(root, ref) {
  const git = (...args) => execFileSync("git", args, {
    cwd: root, encoding: "utf8", maxBuffer: 16 * 1024 * 1024,
  });
  const base = git("rev-parse", "--verify", "--end-of-options", ref + "^{commit}").trim();
  const repo = git("rev-parse", "--show-toplevel").trim();
  if (path.relative(repo, root).split(path.sep).join("/") !== "desktop/frontend") {
    throw new Error("Expected the RX repository's desktop/frontend directory");
  }
  // Compare the actual working copy including staged and untracked paths.
  // Treat a rename as deletion plus addition and retain both paths for review.
  const fields = git("-C", repo, "diff", "--no-ext-diff", "--no-renames", "--name-status", "-z", base, "--").split("\0");
  const changes = new Set();
  const reasons = [];
  for (let i = 0; i < fields.length - 1; i += 2) {
    if (!["A", "M"].includes(fields[i])) reasons.push("Cannot infer prior imports: " + fields[i] + " " + fields[i + 1]);
    changes.add(fields[i + 1]);
  }
  for (const file of git("-C", repo, "ls-files", "-o", "--exclude-standard", "-z").split("\0")) {
    if (file) changes.add(file);
  }
  return { base, reasons, changes: [...changes].sort() };
}

function sourcesUnder(root) {
  const files = new Map();
  function visit(dir) {
    for (const entry of readdirSync(path.join(root, dir), { withFileTypes: true })) {
      const key = dir + "/" + entry.name;
      if (entry.isSymbolicLink()) throw new Error("Cannot infer dependencies across symlink " + key);
      if (entry.isDirectory()) visit(key);
      else if (entry.isFile() && code.test(key)) files.set(key, readFileSync(path.join(root, key), "utf8"));
    }
  }
  visit("src");
  return files;
}

function reverseImports(sources) {
  const ts = require("typescript");
  const edges = new Map();
  function add(key, file) {
    if (!edges.has(key)) edges.set(key, new Set());
    edges.get(key).add(file);
  }
  for (const [file, text] of sources) {
    if (!/\.[jt]sx?$/.test(file)) continue;
    const imports = ts.preProcessFile(text, true, true).importedFiles;
    for (const { fileName } of imports) {
      if (!fileName.startsWith(".")) continue;
      const target = path.posix.join(path.posix.dirname(file), fileName.split(/[?#]/)[0]);
      const bare = target.replace(/\.jsx?$/, "");
      for (const key of [target, ...[".ts", ".tsx", ".js", ".jsx"].flatMap(ext => [bare + ext, bare + "/index" + ext])]) {
        if (sources.has(key)) add(key, file);
      }
    }
  }
  return edges;
}

// A number of contract tests inspect source text instead of importing it.
// Follow imports transitively, then include tests naming any affected file.
function affectedBy(key, sources, edges, tests) {
  const seen = new Set([key]);
  for (const dep of seen) {
    for (const parent of edges.get(dep) ?? []) seen.add(parent);
  }
  const names = [...seen].map(file => path.posix.basename(file));
  const hits = [];
  for (const test of tests) {
    const text = sources.get(test) ?? "";
    if (seen.has(test) || names.some(name => text.includes(name))) hits.push(test);
  }
  return hits;
}

export function selectChanges(plan, changes, loadSources) {
  const picked = mapChanges(plan, changes, loadSources);
  // Non-suite commands (e.g. tsc) do not make an all-suite run targeted.
  const suiteCount = plan.filter(entry => testFile.test(entry.key)).length;
  if (picked.scope.mode === "affected" && picked.selectedPlan.length === suiteCount) {
    return reviewRequired(changes, [`Changes affect all ${picked.selectedPlan.length} test suites.`]);
  }
  return picked;
}

function mapChanges(plan, changes, loadSources) {
  const tests = new Set(plan.map(entry => entry.key).filter(key => testFile.test(key)));
  const selected = new Set();
  const impact = {};
  const review = reason => reviewRequired(changes, [reason]);
  const scan = [];
  for (const change of changes) {
    if (/^docs\/.*\.md$/.test(change)) continue;
    const key = change.slice(prefix.length);
    if (!change.startsWith(prefix) || !code.test(key) || shared.test(key)) {
      return review("Shared or unknown input: " + change);
    }
    if (testFile.test(key) && !tests.has(key)) {
      return review("Changed test outside the plan: " + key);
    }
    // A .test.ts may only export checks executed by another suite
    // (project-tree-sort-runtime.test.ts). Include its callers as well.
    scan.push(key);
  }
  if (scan.length) {
    const sources = loadSources();
    const edges = reverseImports(sources);
    for (const key of scan) {
      if (!sources.has(key)) return review("Missing source: " + key);
      const hits = affectedBy(key, sources, edges, tests);
      if (!hits.length) return review("No mapped test for " + key);
      impact[key] = hits;
      for (const test of hits) selected.add(test);
    }
  }
  return result(plan.filter(entry => selected.has(entry.key)), "affected",
    ["Changed suites, reverse imports and source references. Development check only."], { changes, impact });
}

// A test can export assertions called only by a second suite. This applies
// to substring filters as well as explicit selections. Preserve non-file
// commands (such as tsc) if the original filter matched them.
function namedPlan(plan, entries, mode, reasons, root) {
  const helpers = root && entries.filter(({ key }) => testFile.test(key) &&
    /\bexport\b/.test(readFileSync(path.join(root, key), "utf8")));
  if (!helpers?.length) return result(entries, mode, reasons);
  const expanded = mapChanges(plan, helpers.map(({ key }) => prefix + key), () => sourcesUnder(root));
  if (expanded.scope.mode === "review-required") throw new Error(expanded.scope.reasons.join("; "));
  const include = new Set([...entries, ...expanded.selectedPlan]);
  if (include.size > entries.length && plan.every(entry => include.has(entry) || !testFile.test(entry.key))) {
    return reviewRequired(entries.map(entry => entry.key), ["Including callers would select all test suites."]);
  }
  return result(plan.filter(entry => include.has(entry)), mode,
    [...reasons, "Included callers of exported checks."], { impact: expanded.scope.impact });
}

export function selectTestPlan(plan, argv, root) {
  if (argv.some(arg => arg === "--list" || arg === "--explain") && argv.some(arg => arg.startsWith("--report-json="))) {
    throw new Error("Cannot produce an execution report in preview mode");
  }
  for (const arg of argv) {
    if (!/^--(?:list|explain|keep-going|no-baseline)$/.test(arg) &&
        !/^--(?:suite|filter|changed-from|baseline|report-json)=.+$/.test(arg)) {
      throw new Error("Unknown or incomplete run-ci-tests option: " + arg);
    }
  }
  const opts = argv.filter(arg => /^--(?:suite|filter|changed-from)(?:=|$)/.test(arg));
  if (!opts.length) return result(plan, "all", []);
  if (opts.some(arg => !arg.includes("=") || !arg.slice(arg.indexOf("=") + 1).trim())) {
    throw new Error("Expected --suite=PATH, --filter=TEXT or --changed-from=REF");
  }
  if (opts.every(arg => arg.startsWith("--suite="))) {
    const keys = new Set();
    for (const arg of opts) {
      const name = arg.slice(8).replaceAll("\\", "/");
      const matches = plan.filter(({ key }) => testFile.test(key) && (key === name || path.posix.basename(key) === name));
      if (matches.length !== 1) throw new Error("Unknown or ambiguous suite: " + name);
      keys.add(matches[0].key);
    }
    return namedPlan(plan, plan.filter(({ key }) => keys.has(key)), "exact", [...keys], root);
  }
  if (opts.length !== 1) throw new Error("Selection modes cannot be combined");
  const arg = opts[0], value = arg.slice(arg.indexOf("=") + 1);
  if (arg.startsWith("--filter=")) return namedPlan(plan, plan.filter(x => x.key.includes(value)), "filter", [value], root);
  const { base, reasons, changes } = gitChanges(root, value);
  const picked = reasons.length ? reviewRequired(changes, reasons) : selectChanges(plan, changes, () => sourcesUnder(root));
  picked.scope.base = base;
  return picked;
}
