import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

// tl2038 Global 视图右键「一键压缩冷对话」：入口挂 Global 行右键（与项目
// 右键同款、同文案），范围=全库；后端分批派发（每批≤5、批间间隔），未配
// 压缩模型回退对话模型（tl2036 R4 口径），结果走同一 coldBatchCompact:done
// 事件。本文件钉三层：
// ①新词条三语齐全非空（回退模型显示位）②Global 菜单接线真实存在且与项目
// 入口互不串线（破坏即红：入口断链/串线即红）③bridge 与 wailsjs 绑定三方
// 一致（bridge.ts / App.d.ts / App.js）。

const here = dirname(fileURLToPath(import.meta.url));

test("tl2038: the conversation-model fallback label is present and non-empty in all three locales", () => {
  const dicts: Array<[string, Record<string, string>]> = [["en", en], ["zh", zh], ["zh-TW", zhTW]];
  for (const [name, dict] of dicts) {
    const value = dict["projectTree.coldBatchCompactConversationModel"];
    assert.ok(typeof value === "string" && value.trim().length > 0, `${name} missing empty copy for coldBatchCompactConversationModel`);
  }
  assert.equal(zh["projectTree.coldBatchCompactConversationModel"], "对话模型");
  assert.equal(zhTW["projectTree.coldBatchCompactConversationModel"], "對話模型");
  assert.equal(en["projectTree.coldBatchCompactConversationModel"], "conversation model");
});

test("tl2038: the Global context menu wires the whole-library batch entry without crossing the project entry", () => {
  const source = readFileSync(resolve(here, "../components/ProjectTree.tsx"), "utf8");
  // Global scope 的菜单项真实存在，沿用项目右键同款文案。
  assert.match(source, /scope === "global"[\s\S]{0,600}?key: "cold-batch-compact-global"/, "global-scope menu item missing");
  assert.match(source, /key: "cold-batch-compact-global"[\s\S]{0,300}?label: t\("projectTree\.coldBatchCompact"\)/, "global menu label key missing");
  // Global 处理器调全库入口（破坏即红：串到项目入口/断链即红）。
  assert.match(source, /app\.CompactColdSessionsGlobal\(\)/, "global backend call missing");
  // 项目入口原样保留（两个入口互不串线）。
  assert.match(source, /app\.CompactColdSessionsForProject\(projectRoot \?\? node\.root\)/, "project entry must stay untouched");
  // Global 处理器没有「未配压缩模型」错误映射——该路径不拒绝，回退对话模型。
  const globalHandler = source.slice(source.indexOf("handleColdBatchCompactGlobal"), source.indexOf("isolatedWorkspaceItems"));
  assert.ok(globalHandler.includes("CompactColdSessionsGlobal"), "global handler body not found");
  assert.ok(!globalHandler.includes("no compact model"), "global handler must not map a no-compact-model refusal (tl2036 R4: fallback, not refusal)");
  // 完成通知：模型位为空时回退显示「对话模型」词条（回退不再静默成空串）。
  assert.match(source, /model: payload\.model \|\| t\("projectTree\.coldBatchCompactConversationModel"\)/, "conversation-model fallback interpolation missing");
  assert.match(source, /onColdBatchCompactDone\(/, "done-event listener missing");
});

test("tl2038: the bridge contract covers the global binding with a dev-mock stub", () => {
  const source = readFileSync(resolve(here, "../lib/bridge.ts"), "utf8");
  assert.match(source, /CompactColdSessionsGlobal\(\): Promise<void>;/, "AppBindings declaration missing");
  assert.match(readFileSync(resolve(here, "../lib/bridgeBrowserMock.ts"), "utf8"), /* tl2116 mock 拆分（rot154 批4） */ /async CompactColdSessionsGlobal\(\) \{\}/, "dev-mock stub missing");
});

test("tl2038: the generated wails bindings carry the global entry (three-way signature agreement)", () => {
  const dts = readFileSync(resolve(here, "../../wailsjs/go/main/App.d.ts"), "utf8");
  assert.match(dts, /export function CompactColdSessionsGlobal\(\):Promise<void>;/, "App.d.ts signature missing");
  const js = readFileSync(resolve(here, "../../wailsjs/go/main/App.js"), "utf8");
  assert.match(js, /export function CompactColdSessionsGlobal\(\) \{/, "App.js wrapper missing");
  assert.match(js, /window\['go'\]\['main'\]\['App'\]\['CompactColdSessionsGlobal'\]\(\)/, "App.js runtime binding missing");
});
