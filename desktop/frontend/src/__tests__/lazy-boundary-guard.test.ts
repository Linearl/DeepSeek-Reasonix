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

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
