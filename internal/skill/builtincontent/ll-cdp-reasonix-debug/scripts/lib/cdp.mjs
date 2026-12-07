// lib/cdp.mjs — CDP 连接层：playwright 按 cwd 解析 + 有界连接 + 页面选取 + 健康自检
// 依赖：在含 node_modules 的目录下运行（desktop/frontend/），playwright 从 cwd 解析——
// 脚本自身放哪都行（不再受「脚本必须在 frontend 下」的位置约束，只要 cwd 对）。
import { createRequire } from "module";
import { withTimeout, log } from "./bound.mjs";

const require = createRequire(process.cwd() + "/package.json");
const { chromium } = require("playwright");

export async function connect(port) {
  log(`connect ${port}`);
  const browser = await withTimeout(
    chromium.connectOverCDP(`http://127.0.0.1:${port}`, { timeout: 8000 }),
    9000, "connectOverCDP");
  const page = browser.contexts()[0].pages().find(p => p.url().includes("localhost")) ||
               browser.contexts()[0].pages()[0];
  return { browser, page };
}

export async function health(page) {
  return await withTimeout(page.evaluate(() => ({
    drawer: !!document.querySelector(".layout--terminal-drawer-open"),
    dialogs: document.querySelectorAll("[role=dialog]").length,
  })), 5000, "health.evaluate");
}
