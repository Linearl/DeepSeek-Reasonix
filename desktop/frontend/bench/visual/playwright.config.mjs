// Playwright test-runner config for the style screenshot-diff gate (tl1865).
//
// What this is: the "操作卡形态" MVP of the visual-diff defense line approved
// from 样式截图diff防线-调研-20261129 (§7 拍板项 1-A / 2-A / 3-A). It reuses the
// existing `playwright` devDependency (1.65.1, zero new deps) and its bundled
// pixelmatch via `expect(page).toHaveScreenshot()`.
//
// What it is NOT wired into: CI and the build-local-installer chain. This is a
// manually re-runnable operation card (see bench/visual/README.md); promotion
// to a packaging hard gate is a separate decision gated on 2-4 weeks of false
// positive rate.
//
// Determinism contract (all measured, not aspirational):
//   - prod `dist` build served by vite preview (no dev-mode overlay noise);
//   - fixed viewport 1600x1000, deviceScaleFactor 1, headless chromium from
//     the repo-local .pw-browsers (bypasses WebView2/DPI/window-size wails
//     dependencies — 调研报告 §3.5);
//   - `colorScheme: "dark"` pins the default (auto) theme to dark — MVP scope
//     is dark theme only (拍板项 3-A);
//   - workers 1, retries 0: two identical runs must produce identical diffs;
//   - the stale-frame governance from bench/screenshot-settings.mjs (two
//     isolated passes, viewport double-switch frame forcing, settings zoom
//     ban) is ported verbatim into visual-baseline.spec.mjs.
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const frontendRoot = path.resolve(here, "..", "..");

// Same convention as bench/screenshot-settings.mjs: repo-local browsers so a
// checkout does not depend on the machine-wide ms-playwright cache version.
process.env.PLAYWRIGHT_BROWSERS_PATH = path.join(frontendRoot, ".pw-browsers");

const port = Number(process.env.REASONIX_VISUAL_PORT ?? 4693);

export default {
  testDir: here,
  // Every test walks a real boot -> shell flow; give the empirical settle
  // windows (12s settings idling + per-tab waits) room to breathe.
  timeout: 180_000,
  expect: { timeout: 20_000 },
  workers: 1,
  fullyParallel: false,
  retries: 0,
  forbidOnly: true,
  snapshotPathTemplate: "{testDir}/snapshots/{arg}{ext}",
  outputDir: path.join(frontendRoot, "test-results", "visual"),
  reporter: [
    ["list"],
    ["html", { outputFolder: path.join(frontendRoot, "playwright-report-visual"), open: "never" }],
  ],
  use: {
    headless: true,
    locale: "en-US",
    colorScheme: "dark",
    viewport: { width: 1600, height: 1000 },
    deviceScaleFactor: 1,
    actionTimeout: 20_000,
    trace: "off",
  },
  webServer: {
    command: `node "${path.join(here, "preview-server.mjs")}" "${frontendRoot}" ${port}`,
    url: `http://127.0.0.1:${port}/`,
    reuseExistingServer: false,
    timeout: 90_000,
  },
};
