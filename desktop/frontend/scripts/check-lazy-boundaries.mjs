#!/usr/bin/env node
// Lazy-boundary static import guard (tl2117).
// Prevents accidental static value imports from pulling lazy-only panels,
// browser dev mocks, or locale dictionaries back into the initial JS bundle.
import { existsSync, readFileSync } from "node:fs";
import { dirname, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

export const FRONTEND_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..");

export const INITIAL_ENTRIES = [
  "src/main.tsx",
];

export const FORBIDDEN_STATIC_TARGETS = [
  "src/components/CapabilitiesPanel.tsx",
  "src/components/McpFailureAdvicePopover.tsx",
  "src/components/SettingsPanel.tsx",
  "src/components/ExperimentalLabSection.tsx",
  "src/components/CollabHubPanel.tsx",
  "src/components/ChannelWorkspacePanel.tsx",
  "src/components/ChannelChatPanel.tsx",
  "src/components/CollabInboxPanel.tsx",
  "src/components/CollabGroupPanel.tsx",
  "src/components/TasklistPanel.tsx",
  "src/components/ResourcePanel.tsx",
  "src/components/CommandPalette.tsx",
  "src/components/ScreenshotOverlay.tsx",
  "src/components/ImageViewer.tsx",
  "src/components/TerminalPanel.tsx",
  // tl2115 扩面（第二批懒拆面——宿主必须走 store 门控 + React.lazy/Suspense）：
  "src/components/FeedbackPanel.tsx",
  "src/components/SessionMonitorPanel.tsx",
  "src/components/RemoteHostKeyDialog.tsx",
  "src/components/RemoteSecretDialog.tsx",
  "src/components/RemoteConnectionErrorDialog.tsx",
  "src/components/UnfiledInputsBanner.tsx",
  "src/components/PromptHistoryPicker.tsx",
  "src/components/DraftRewriteBudgetDialog.tsx",
  "src/app-shell/NoticePreviewPanel.tsx",
  "src/lib/generative-music.ts",
  "src/lib/bridgeBrowserMock.ts",
  "src/lib/sound.ts",
  "src/locales/en.ts",
  "src/locales/zh.ts",
  "src/locales/zh-TW.ts",
];

const EXTENSIONS = ["", ".ts", ".tsx", ".js", ".jsx", ".mjs", "/index.ts", "/index.tsx"];

function normalizeRel(root, absPath) {
  return relative(root, absPath).replace(/\\/g, "/");
}

function resolveImport(root, fromRel, spec, existsFn) {
  if (!spec.startsWith(".")) return null;
  const baseDir = dirname(resolve(root, fromRel));
  const cleanSpec = spec.split("?")[0];
  for (const ext of EXTENSIONS) {
    const candidate = resolve(baseDir, cleanSpec + ext);
    if (existsFn(candidate)) {
      return normalizeRel(root, candidate);
    }
  }
  return null;
}

/**
 * Extract static value import/re-export specifiers from TS/TSX source.
 * Ignores `import type ...`, `export type ...`, and dynamic `import(...)`.
 */
export function extractStaticValueImports(source) {
  const specs = [];
  // Strip block comments and line comments to avoid matching commented-out imports
  const stripped = source
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .replace(/^\s*\/\/.*$/gm, "");
  // Match `import ... from "spec"` and `export ... from "spec"`
  const re = /\b(?:import|export)\s+([\s\S]*?)\s+from\s+["']([^"']+)["']/g;
  let m;
  while ((m = re.exec(stripped)) !== null) {
    const clause = m[1].trim();
    const spec = m[2];
    // Pure `import type ...` or `export type ...`
    if (/^type\b/.test(clause)) continue;
    // Named-only `{ type A, type B }` where every specifier is type-only
    if (clause.startsWith("{") && clause.endsWith("}")) {
      const inner = clause.slice(1, -1).split(",").map((s) => s.trim()).filter(Boolean);
      if (inner.length > 0 && inner.every((s) => /^type\s+/.test(s))) continue;
    }
    specs.push(spec);
  }
  // Side-effect imports: `import "./foo"`
  const sideRe = /^\s*import\s+["']([^"']+)["']/gm;
  while ((m = sideRe.exec(stripped)) !== null) {
    specs.push(m[1]);
  }
  return specs;
}

export function checkLazyBoundaries({
  root = FRONTEND_ROOT,
  entries = INITIAL_ENTRIES,
  forbidden = FORBIDDEN_STATIC_TARGETS,
  readFile = (absPath) => readFileSync(absPath, "utf8"),
  fileExists = (absPath) => existsSync(absPath),
} = {}) {
  const forbiddenSet = new Set(forbidden);
  const visited = new Set();
  const violations = [];

  function walk(relPath, chain) {
    if (visited.has(relPath)) return;
    visited.add(relPath);
    const absPath = resolve(root, relPath);
    if (!fileExists(absPath)) return;
    const source = readFile(absPath);
    for (const spec of extractStaticValueImports(source)) {
      const targetRel = resolveImport(root, relPath, spec, fileExists);
      if (!targetRel) continue;
      if (forbiddenSet.has(targetRel)) {
        violations.push({ target: targetRel, chain: [...chain, targetRel] });
        continue;
      }
      if (targetRel.startsWith("src/")) {
        walk(targetRel, [...chain, targetRel]);
      }
    }
  }

  for (const entry of entries) {
    walk(entry, [entry]);
  }
  return violations;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const violations = checkLazyBoundaries();
  if (violations.length > 0) {
    console.error("FAIL  lazy-boundary guard detected static import breach(es):");
    for (const v of violations) {
      console.error(`  - ${v.target}: ${v.chain.join(" -> ")}`);
    }
    process.exit(1);
  }
  console.log(`  PASS  lazy-boundary guard (${FORBIDDEN_STATIC_TARGETS.length} protected lazy targets clean from ${INITIAL_ENTRIES.join(", ")})`);
}
