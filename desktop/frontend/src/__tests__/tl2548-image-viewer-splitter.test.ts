// Run from desktop/frontend: pnpm exec tsx src/__tests__/tl2548-image-viewer-splitter.test.ts
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
const styles = readFileSync(resolve(testDir, "../styles.css"), "utf8");

assert.match(
  styles,
  /\.layout:has\(\.image-viewer-backdrop\) \.sidebar-resizer,[\s\r\n]*\.layout:has\(\.image-viewer-backdrop\) \.workspace-panel-resizer\s*\{\s*visibility:\s*hidden;\s*pointer-events:\s*none;/,
  "both sidebar splitters are hidden and inert while the image viewer is open",
);
assert.match(
  styles,
  /\.image-viewer-backdrop\s*\{[^}]*position:\s*fixed;[^}]*z-index:\s*var\(--z-onboarding\);/s,
  "the viewer remains a viewport overlay at the existing top overlay layer",
);

process.stdout.write("tl2548 image viewer splitter: PASS\n");
