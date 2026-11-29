// Standalone vite preview wrapper for the visual-baseline gate
// (bench/visual/playwright.config.mjs `webServer.command`).
//
// Why a wrapper: `startPreviewServer` (bench/vite-preview-server.mjs) returns
// the vite preview server handle and screenshot-settings.mjs closes it in a
// `finally`. The Playwright test runner instead spawns `webServer.command` as
// a detached process and kills the process tree when tests end, so this
// wrapper starts the same server against the BUILT dist and simply stays
// alive until the runner reaps it (or Ctrl-C for manual runs).
//
// Usage: node bench/visual/preview-server.mjs <frontendRoot> <port>
import { startPreviewServer } from "../vite-preview-server.mjs";

const [rootArg, portArg] = process.argv.slice(2);
if (!rootArg) {
  console.error("preview-server: missing <frontendRoot> argument. " +
    "Run via bench/visual/playwright.config.mjs (webServer) instead of by hand.");
  process.exit(2);
}
const port = Number(portArg ?? 4693);
if (!Number.isFinite(port) || port <= 0) {
  console.error(`preview-server: invalid port ${JSON.stringify(portArg)}`);
  process.exit(2);
}

const server = await startPreviewServer(rootArg, port);
console.log(`[visual-preview] serving ${rootArg}/dist at http://127.0.0.1:${port}`);
for (const sig of ["SIGINT", "SIGTERM"]) {
  process.on(sig, () => { void server.close().finally(() => process.exit(0)); });
}
// The vite preview promise alone does not guarantee the process stays referenced.
setInterval(() => {}, 1 << 30);
