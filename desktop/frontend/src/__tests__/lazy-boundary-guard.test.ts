import { readFileSync } from "node:fs";
import { resolve } from "node:path";
// @ts-expect-error .mjs guard script without declaration file
import { checkLazyBoundaries, FRONTEND_ROOT } from "../../scripts/check-lazy-boundaries.mjs";

let passed = 0;
let failed = 0;
function ok(cond: boolean, msg: string) {
  if (cond) {
    console.log(`  PASS  ${msg}`);
    passed += 1;
  } else {
    console.error(`  FAIL  ${msg}`);
    failed += 1;
  }
}

console.log("\nlazy-boundary guard: GREEN baseline");
{
  const violations = checkLazyBoundaries();
  ok(violations.length === 0, `real src/ tree has 0 lazy-boundary breaches (got ${violations.length})`);
}

console.log("\nlazy-boundary guard: RED dual checks (破坏即红)");
{
  // 1. Simulated breach: StatusBar statically imports CapabilitiesPanel
  const statusBarAbs = resolve(FRONTEND_ROOT, "src/components/StatusBar.tsx");
  const violations = checkLazyBoundaries({
    readFile: (absPath: string) => {
      const content = readFileSync(absPath, "utf8");
      if (absPath === statusBarAbs) {
        return `import { failureKind } from "./CapabilitiesPanel";\n` + content;
      }
      return content;
    },
  });
  ok(
    violations.some((v: { target: string }) => v.target === "src/components/CapabilitiesPanel.tsx"),
    "catches static import of CapabilitiesPanel from StatusBar",
  );
}

{
  // 2. Simulated breach: bridge.ts statically imports bridgeBrowserMock.ts
  const bridgeAbs = resolve(FRONTEND_ROOT, "src/lib/bridge.ts");
  const violations = checkLazyBoundaries({
    readFile: (absPath: string) => {
      const content = readFileSync(absPath, "utf8");
      if (absPath === bridgeAbs) {
        return `import { makeMockApp } from "./bridgeBrowserMock";\n` + content;
      }
      return content;
    },
  });
  ok(
    violations.some((v: { target: string }) => v.target === "src/lib/bridgeBrowserMock.ts"),
    "catches static import of bridgeBrowserMock from bridge.ts",
  );
}

{
  // 3. Simulated breach: i18n.tsx statically imports locales/en.ts
  const i18nAbs = resolve(FRONTEND_ROOT, "src/lib/i18n.tsx");
  const violations = checkLazyBoundaries({
    readFile: (absPath: string) => {
      const content = readFileSync(absPath, "utf8");
      if (absPath === i18nAbs) {
        return `import { en } from "../locales/en";\n` + content;
      }
      return content;
    },
  });
  ok(
    violations.some((v: { target: string }) => v.target === "src/locales/en.ts"),
    "catches static import of locales/en.ts from i18n.tsx",
  );
}

console.log("\nlazy-boundary guard: RED dual checks — tl2115 expanded face (破坏即红扩面)");
{
  // 4 (tl2115). Simulated breach: App.tsx statically imports the FeedbackPanel
  //    component module (the state seam lib/feedbackState.ts is the legal path).
  const appAbs = resolve(FRONTEND_ROOT, "src/App.tsx");
  const violations = checkLazyBoundaries({
    readFile: (absPath: string) => {
      const content = readFileSync(absPath, "utf8");
      if (absPath === appAbs) {
        return `import { FeedbackPanel } from "./components/FeedbackPanel";\n` + content;
      }
      return content;
    },
  });
  ok(
    violations.some((v: { target: string }) => v.target === "src/components/FeedbackPanel.tsx"),
    "catches static import of FeedbackPanel from App (state seam is the legal path)",
  );
}
{
  // 5 (tl2115). Simulated breach: App.tsx statically imports the WebAudio
  //    generative-music engine (the pref seam lib/generativeMusicPref.ts is legal).
  const appAbs = resolve(FRONTEND_ROOT, "src/App.tsx");
  const violations = checkLazyBoundaries({
    readFile: (absPath: string) => {
      const content = readFileSync(absPath, "utf8");
      if (absPath === appAbs) {
        return `import { generativeMusic } from "./lib/generative-music";\n` + content;
      }
      return content;
    },
  });
  ok(
    violations.some((v: { target: string }) => v.target === "src/lib/generative-music.ts"),
    "catches static import of the generative-music engine from App (pref seam is the legal path)",
  );
}
{
  // 6 (tl2115). Simulated breach: Composer.tsx statically imports the
  //    DraftRewriteBudgetDialog (a first-open lazy overlay).
  const composerAbs = resolve(FRONTEND_ROOT, "src/components/Composer.tsx");
  const violations = checkLazyBoundaries({
    readFile: (absPath: string) => {
      const content = readFileSync(absPath, "utf8");
      if (absPath === composerAbs) {
        return `import { DraftRewriteBudgetDialog } from "./DraftRewriteBudgetDialog";\n` + content;
      }
      return content;
    },
  });
  ok(
    violations.some((v: { target: string }) => v.target === "src/components/DraftRewriteBudgetDialog.tsx"),
    "catches static import of DraftRewriteBudgetDialog from Composer",
  );
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
