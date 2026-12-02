#!/usr/bin/env node
// tl1925 Option C regression gate: guards all four display-consistency families
// (bytes units, percentage calibers, 3-tier model ref labels, effort levels &
// dead-code retirement) against silent drift back to ad-hoc implementations.
//
// Usage: node scripts/check-display-consistency.mjs [--src=<dir>]
//   exit 0 = clean; exit 1 = violations found.

import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const DEFAULT_SRC_ROOT = fileURLToPath(new URL("../src", import.meta.url));

/** Strip // and /* *\/ comments while keeping line numbers aligned. */
export function stripComments(source) {
  let out = "";
  let i = 0;
  let inSingle = false;
  let inDouble = false;
  let inTemplate = false;
  let inLineComment = false;
  let inBlockComment = false;

  while (i < source.length) {
    const ch = source[i];
    const next = source[i + 1];

    if (inLineComment) {
      if (ch === "\n") {
        inLineComment = false;
        out += "\n";
      } else {
        out += " ";
      }
      i += 1;
      continue;
    }

    if (inBlockComment) {
      if (ch === "*" && next === "/") {
        inBlockComment = false;
        out += "  ";
        i += 2;
      } else {
        out += ch === "\n" ? "\n" : " ";
        i += 1;
      }
      continue;
    }

    if (inSingle) {
      out += ch;
      if (ch === "\\" && i + 1 < source.length) {
        out += next;
        i += 2;
        continue;
      }
      if (ch === "'") inSingle = false;
      i += 1;
      continue;
    }

    if (inDouble) {
      out += ch;
      if (ch === "\\" && i + 1 < source.length) {
        out += next;
        i += 2;
        continue;
      }
      if (ch === '"') inDouble = false;
      i += 1;
      continue;
    }

    if (inTemplate) {
      out += ch;
      if (ch === "\\" && i + 1 < source.length) {
        out += next;
        i += 2;
        continue;
      }
      if (ch === "`") inTemplate = false;
      i += 1;
      continue;
    }

    if (ch === "/" && next === "/") {
      inLineComment = true;
      out += "  ";
      i += 2;
      continue;
    }
    if (ch === "/" && next === "*") {
      inBlockComment = true;
      out += "  ";
      i += 2;
      continue;
    }
    if (ch === "'") inSingle = true;
    else if (ch === '"') inDouble = true;
    else if (ch === "`") inTemplate = true;
    out += ch;
    i += 1;
  }
  return out;
}

function collectFiles(dir, srcRoot, out = []) {
  if (!existsSync(dir)) return out;
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) {
      if (entry.name === "__tests__" || entry.name === "node_modules" || entry.name === "wailsjs") continue;
      collectFiles(full, srcRoot, out);
    } else if (/\.(?:ts|tsx)$/.test(entry.name) && !/\.test\.(?:ts|tsx)$/.test(entry.name)) {
      out.push({
        full,
        rel: full.slice(srcRoot.length + 1).replaceAll("\\", "/"),
      });
    }
  }
  return out;
}

function readSafe(path) {
  return existsSync(path) ? readFileSync(path, "utf8") : null;
}

export function auditDisplayConsistency(srcRoot = DEFAULT_SRC_ROOT) {
  const violations = [];
  const add = (rule, file, line, message, snippet = "") => {
    violations.push({ rule, file, line, message, snippet: snippet.trim() });
  };

  const files = collectFiles(srcRoot, srcRoot);

  // ── B-1: No IEC KiB/MiB/GiB units in locales, components, or crash.ts ──
  const IEC_UNIT_RE = /\b(?:KiB|MiB|GiB)\b/;
  // ── B-2: No ad-hoc MB division + toFixed formatting outside lib/format.ts ──
  const ADHOC_MB_DIV_RE = /\/\s*\(?\s*(?:1024\s*\*\s*1024|1048576|1_048_576|MB)\s*\)?\s*\)\s*\.toFixed\(/;
  const ADHOC_TOFIXED_MB_RE = /\.toFixed\(\d+\)\s*\}\s*(?:MB|KB|GB|KiB|MiB)\b/;
  // ── M-1: No .split("/").pop() on model refs (breaks multi-slash OpenRouter IDs) ──
  const MODEL_SPLIT_POP_RE = /\b(?:model\w*|ref\w*|modelRef\w*)\.split\(["']\/["']\)\.pop\(/i;
  // ── E-1: No hardcoded English `effort ${...}` template literals in components ──
  const HARDCODED_EFFORT_RE = /`effort \$\{/;

  for (const { full, rel } of files) {
    const raw = readFileSync(full, "utf8");
    const code = stripComments(raw);
    const lines = code.split("\n");

    const checkIec = rel.startsWith("locales/") || rel.startsWith("components/") || rel === "lib/crash.ts";
    const checkAdhocBytes = (rel.startsWith("components/") || rel === "lib/crash.ts") && rel !== "lib/format.ts";
    const checkModelSplit = rel.startsWith("components/") || rel.startsWith("lib/") || rel.startsWith("custom/");
    const checkEffortLiteral = rel.startsWith("components/");

    lines.forEach((line, idx) => {
      const lineNo = idx + 1;
      if (checkIec && IEC_UNIT_RE.test(line)) {
        add(
          "B-1",
          rel,
          lineNo,
          "IEC binary spelling (KiB/MiB/GiB) violates the unified KB/MB/GB ruling; use lib/format.ts:formatBytes or KB/MB/GB copy.",
          line,
        );
      }
      if (checkAdhocBytes && (ADHOC_MB_DIV_RE.test(line) || ADHOC_TOFIXED_MB_RE.test(line))) {
        add(
          "B-2",
          rel,
          lineNo,
          "Ad-hoc byte/MB .toFixed() formatting outside lib/format.ts; route through formatBytes / formatBytesInUnit.",
          line,
        );
      }
      if (checkModelSplit && MODEL_SPLIT_POP_RE.test(line)) {
        add(
          "M-1",
          rel,
          lineNo,
          "Model ref split('/').pop() truncates multi-slash IDs; use parseModelRef / formatModelNameOnly from lib/modelRefLabel.ts.",
          line,
        );
      }
      if (checkEffortLiteral && HARDCODED_EFFORT_RE.test(line)) {
        add(
          "E-1",
          rel,
          lineNo,
          "Hardcoded English `effort ${...}` bypasses i18n; route through t('tabBar.hoverCard.effortValue', ...).",
          line,
        );
      }
    });
  }

  // ── P-1: Context occupancy must share resolveContextDisplayMetrics and not hard-cap 100% ──
  const contextSurfaces = [
    "components/ContextPanel.tsx",
    "components/ContextWindowRing.tsx",
    "components/StatusBar.tsx",
    "lib/tabHoverCard.ts",
  ];
  for (const rel of contextSurfaces) {
    const raw = readSafe(join(srcRoot, rel));
    if (!raw) continue;
    const code = stripComments(raw);
    if (!code.includes("resolveContextDisplayMetrics")) {
      add(
        "P-1",
        rel,
        1,
        "Context occupancy surface must consume resolveContextDisplayMetrics from lib/contextPanelUtils.ts.",
      );
    }
    const lines = code.split("\n");
    lines.forEach((line, idx) => {
      if (/Math\.min\(\s*100\b.*Math\.round\(.*\/.*window/i.test(line)) {
        add(
          "P-1",
          rel,
          idx + 1,
          "Context occupancy must not hard-cap at 100% (over-limit sessions show 101%+ via contextWindowPercentages).",
          line,
        );
      }
    });
  }

  // ── P-2: Quota cards stay used-% direction and never mask null as 0% ──
  const quotaSurfaces = [
    "components/ContextWindowRing.tsx",
    "components/OpenCodeGoUsageSidebarCard.tsx",
    "components/PlanUsageCard.tsx",
  ];
  for (const rel of quotaSurfaces) {
    const raw = readSafe(join(srcRoot, rel));
    if (!raw) continue;
    const lines = stripComments(raw).split("\n");
    lines.forEach((line, idx) => {
      if (/Math\.round\(\s*(?:tier|w)\.percent\s*\?\?\s*0\s*\)/.test(line)) {
        add(
          "P-2",
          rel,
          idx + 1,
          "Quota percent must not coerce null/undefined to 0%; render honest '—' when percent is absent.",
          line,
        );
      }
      if (rel === "components/ContextWindowRing.tsx" && /100\s*-\s*(?:tier\.percent|used)\b/.test(line)) {
        add(
          "P-2",
          rel,
          idx + 1,
          "OpenCode Go quota in ContextWindowRing must report used % (matching sidebar/status bar), never inverted remaining %.",
          line,
        );
      }
    });
  }

  // ── P-3: Cache hit rate stays unified at 1 decimal + 80/60 tone thresholds ──
  const utilsRaw = readSafe(join(srcRoot, "lib/contextPanelUtils.ts"));
  if (utilsRaw) {
    const utilsCode = stripComments(utilsRaw);
    if (/formatCacheHitRate[\s\S]{0,400}\.toFixed\(2\)/.test(utilsCode)) {
      add("P-3", "lib/contextPanelUtils.ts", 1, "formatCacheHitRate must use 1 decimal place (.toFixed(1)), not .toFixed(2).");
    }
    if (/cacheHitPercentTone[\s\S]{0,300}>=\s*50\b/.test(utilsCode)) {
      add("P-3", "lib/contextPanelUtils.ts", 1, "cacheHitPercentTone must use 80/60 thresholds, not 80/50.");
    }
  }
  const statusBarRaw = readSafe(join(srcRoot, "components/StatusBar.tsx"));
  if (statusBarRaw) {
    const lines = stripComments(statusBarRaw).split("\n");
    lines.forEach((line, idx) => {
      if (/formatRate\([\s\S]*\.toFixed\(2\)|\(hit\s*\/\s*denom\)\s*\*\s*100\)\.toFixed\(2\)/.test(line)) {
        add("P-3", "components/StatusBar.tsx", idx + 1, "StatusBar cache hit rate must use 1 decimal place via contextPanelUtils.", line);
      }
      if (/\bmodelLabel\b/.test(line)) {
        add("M-3", "components/StatusBar.tsx", idx + 1, "Dead StatusBar.modelLabel prop was retired by tl1925 and must not be reintroduced.", line);
      }
    });
  }

  // ── P-4: No bytes-divided-by-windowTokens dimensional bug in ContextWindowRing ──
  const ringRaw = readSafe(join(srcRoot, "components/ContextWindowRing.tsx"));
  if (ringRaw) {
    const lines = stripComments(ringRaw).split("\n");
    lines.forEach((line, idx) => {
      if (/DIRECTORY_WARN_BYTES\s*\/\s*windowTokens/.test(line)) {
        add(
          "P-4",
          "components/ContextWindowRing.tsx",
          idx + 1,
          "Do not divide DIRECTORY_WARN_BYTES by windowTokens (bytes/tokens mismatch); use directoryWarnPercent().",
          line,
        );
      }
    });
  }

  // ── M-2: No hardcoded English "default" provider fallback in UsageStatsPanel ──
  const statsRaw = readSafe(join(srcRoot, "components/UsageStatsPanel.tsx"));
  if (statsRaw) {
    const lines = stripComments(statsRaw).split("\n");
    lines.forEach((line, idx) => {
      if (/split\(["']\/["']\)\[0\]\s*:\s*["']default["']/.test(line)) {
        add(
          "M-2",
          "components/UsageStatsPanel.tsx",
          idx + 1,
          "UsageStatsPanel must use parseModelRef + providerConnectionLabel + t('common.default'), not raw split('/')[0] : 'default'.",
          line,
        );
      }
    });
  }

  // ── E-2: Dead EffortSwitcher.tsx stays deleted ──
  if (existsSync(join(srcRoot, "components/EffortSwitcher.tsx"))) {
    add("E-2", "components/EffortSwitcher.tsx", 1, "Dead EffortSwitcher.tsx component was retired by tl1925 and must not be reintroduced.");
  }

  // ── E-3: Effort editors must sort via sortEffortLevels ──
  for (const rel of ["components/SettingsPanel.tsx", "components/ProviderModelDialog.tsx", "lib/providerModelDraft.ts"]) {
    const raw = readSafe(join(srcRoot, rel));
    if (!raw) continue;
    const code = stripComments(raw);
    if (!code.includes("sortEffortLevels")) {
      add("E-3", rel, 1, `${rel} must use sortEffortLevels from lib/effortTiers.ts so effort lists stay canonically ordered.`);
    }
  }

  return violations;
}

function main(argv) {
  const srcArg = argv.find((arg) => arg.startsWith("--src="));
  const srcRoot = srcArg ? resolve(srcArg.slice("--src=".length)) : DEFAULT_SRC_ROOT;
  const violations = auditDisplayConsistency(srcRoot);
  if (violations.length > 0) {
    console.error(`check-display-consistency: FAIL (${violations.length} violation(s))`);
    for (const v of violations) {
      console.error(`  [${v.rule}] ${v.file}:${v.line} — ${v.message}`);
      if (v.snippet) console.error(`      ${v.snippet}`);
    }
    process.exit(1);
  }
  console.log("check-display-consistency: OK (12 rules / 4 families clean)");
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2));
}
