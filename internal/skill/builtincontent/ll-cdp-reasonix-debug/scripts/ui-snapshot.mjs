#!/usr/bin/env node
// ui-snapshot.mjs v4（模块化版，收编自 desktop/frontend/ui-snapshot.mjs v3）
// agent 页面结构工具：状态检查 + 单连接多步 + 关键词定位
//
// 用法（cwd 必须在含 node_modules 的目录，即 desktop/frontend/）:
//   node <本技能>/scripts/ui-snapshot.mjs <port> --snapshot [--scope <css>]
//   node <本技能>/scripts/ui-snapshot.mjs <port> --do "esc; click:设置; find:局部压缩" [--scope main] [--exclude 词1,词2] [--timeout 30]
//   node <本技能>/scripts/ui-snapshot.mjs <port> --eval "document.title"
// 指令: click:<role名或文本> | find:<关键词> | snap[:css] | eval:<js> | wait:<ms> | esc | shot:<路径>
// 全局参数（改参数不改代码）:
//   --scope main|all|<css>   find/snap 搜索范围；main(默认)=主内容区(排除侧栏/导航)；all=全页
//   --exclude a,b,c          额外排除词（叠加在内置转录/侧栏过滤之上）
//   --timeout <秒>           全局硬顶（默认 30，exit 124）
import { log, armGlobalTimeout, withTimeout } from "./lib/bound.mjs";
import { connect, health } from "./lib/cdp.mjs";
import { runStep, splitChain } from "./lib/commands.mjs";

const port = process.argv[2] || "54116";
// ===== 全局参数解析（任意位置） =====
const ARGS = process.argv.slice(3);
let mode = "--snapshot", doChain = null, evalJs = null, SCOPE = "main", EXCLUDE = [], GLOBAL_MS = 30000;
for (let i = 0; i < ARGS.length; i++) {
  const a = ARGS[i];
  if (a === "--scope") SCOPE = ARGS[++i] || "main";
  else if (a === "--exclude") EXCLUDE = (ARGS[++i] || "").split(",").map(s => s.trim()).filter(Boolean);
  else if (a === "--timeout") GLOBAL_MS = Math.max(5, Number(ARGS[++i]) || 30) * 1000;
  else if (a === "--do") { mode = "--do"; doChain = ARGS[++i] || ""; }
  else if (a === "--eval") { mode = "--eval"; evalJs = ARGS[++i] || ""; }
  else if (a.startsWith("--")) mode = a;
}

log(`params scope=${SCOPE} exclude=[${EXCLUDE.join("/")}] timeout=${GLOBAL_MS / 1000}s`);
armGlobalTimeout(GLOBAL_MS); // 全局硬顶：一切等待有界

const { browser, page } = await connect(port);
const h = await health(page);
log(`health drawer=${h.drawer} dialogs=${h.dialogs}${h.drawer ? " ⚠抽屉开着→先esc" : ""}`);

const ctx = { scope: SCOPE, exclude: EXCLUDE };

if (mode === "--snapshot") {
  const sel = SCOPE === "all" ? "body" : SCOPE === "main" ? "main" : SCOPE;
  console.log(await page.locator(sel).first().ariaSnapshot({ timeout: 5000 }));
} else if (mode === "--do") {
  const t0 = Date.now();
  const steps = splitChain(doChain);
  for (const s of steps) {
    const i = s.indexOf(":");
    const cmd = i < 0 ? s : s.slice(0, i);
    const arg = i < 0 ? "" : s.slice(i + 1);
    log(`> ${s}`); // 分步起点：挂起时最后一行=卡点
    let r;
    try {
      r = await runStep(page, cmd, arg, ctx);
    } catch (e) {
      r = `ERROR: ${e.message}`;
    }
    log(`✓ ${s} → ${String(r).split("\n")[0].slice(0, 100)}`);
    console.log(`\n> ${s}\n${r}`);
  }
  log(`[done] ${steps.length} steps in ${Date.now() - t0}ms`);
} else if (mode === "--eval") {
  // 独立 eval：免 do 链分割，JS 原样直传（含分号/引号均安全）
  const r = await withTimeout(page.evaluate(evalJs), 5000, "eval");
  console.log(JSON.stringify(r));
  log(`eval → ${String(r).slice(0, 200)}`);
}
log("closing");
await withTimeout(browser.close(), 3000, "browser.close").catch(e => log(`close: ${e.message}`));
process.exit(0);
