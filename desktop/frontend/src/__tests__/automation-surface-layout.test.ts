import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");
const isolation = read("../lib/useManagementWorkspace.ts");
const shell = read("../components/ManagementPageShell.tsx");
const css = read("../components/ManagementPageShell.css");
const heartbeat = read("../custom/features/heartbeat/HeartbeatPanel.tsx");
const warmth = read("../lib/useWarmTerminalPanel.ts");

// The shared full-window shell replaces the old chat-pane projection. Background
// geometry and component identity survive while all workspace input is inert.
assert.match(isolation, /workspace\.inert = true/);
assert.match(isolation, /workspace\.inert = false/);
assert.match(css, /\.management-screen \{[^}]*position: fixed;[^}]*inset: 0;/);
assert.match(shell, /hidden=\{!active\} inert=\{!active\}/);
assert.match(heartbeat, /<ManagementPageShell active=\{active\}/);
assert.match(css, /management-titlebar-height: 48px/);
assert.match(warmth, /if \(open\) setMounted\(true\)/);
assert.match(warmth, /if \(!open \|\| !visible\) \{\s*setFitEnabled\(false\)/s);

console.log("PASS shared management geometry, input isolation, terminal retention and native titlebar dispatch");
