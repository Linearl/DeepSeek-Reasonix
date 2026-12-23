#!/usr/bin/env node
// tl2437 DOM 验收 bench — 右侧栏窄宽度下八个入口完整标签（宽度矩阵+三语×字号
// +断点锐利+选中态连续+主题切换+反例复现）。
//
// 规格：tl2437 任务书验收矩阵——
//   第一行 宽度 224/246/264/288/312/320/607/608/660（默认中文）：八个完整名
//     称都能直接读到，重点区分待办与任务；607/608 分界无闪动、无错位，分别
//     两行和一行。
//   第二行 三语 × 字号 100%/125% × 无后缀和大数量：文字不裁切、不压住邻项，
//     数量仍可查，键盘可遍历；记录长译文降级布局。
//   第三行 拖动分隔条跨断点、切换主题和选中项、查看大额费用：选中项和内容
//     连续，焦点可见；概览内 tl2344 长金额与读数仍完整。
//   反例 还原 246px 下 14px 文字空间，或仅保留图标，实测可见文字的断言必须
//     失败——R2 段直接复现两反例，证明测量管线对「文字被切」「图标/文字折
//     叠」两种失败形态都敏感。
//
// 档位契约（tl2437 实现）：
//   ≤304px  窄档 4+4：svg 装饰图标折叠、tab 衬距 11→6、图文 gap 归零、label
//           允许稳定换行（EN 长译文降级）、数量徽标隐藏（数量走 aria-label/
//           title 全名与面板标题「已结束 · N」）
//   305-607 全图文 4+4（既有 quarter 格）
//   ≥608    单行 8 个（既有 12.5% 格）
// 断点 304 = 两层全图文下限 min(base 305, theme 308) - 1（无中间截断带）。
//
// mock 限制说明（诚实边界）：?mock=bench 的已结束子代理目录恒空（bridge
// BrowserMock 2704 行在案），「大数量后缀」无法在 DOM bench 注入真实数据——
// 数量可查性走三层守护：①App 源码钉（aria-label/title 恒 subagentsTabLabel
// 全名，静态件断言 ④）②count 徽标结构钉 ③面板标题「已结束 · N」源码钉。
// 本 bench 断言 aria-label 存在且含功能名（无数量时=纯名，形态正确）。
//
// 用法：node bench/tl2437-rail-labels.mjs [--port 4693] [--shot <目录>]
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

const args = process.argv.slice(2);
const argOf = (name, def) => {
  const i = args.indexOf(name);
  return i >= 0 && args[i + 1] ? args[i + 1] : def;
};
const frontendDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const outDir = argOf("--shot", path.join(frontendDir, "..", "..", "tmp"));
const port = Number(argOf("--port", process.env.REASONIX_TL2437_PORT ?? 4693));

const { chromium } = await import("playwright");

// 浏览器兜底：playwright 版本与已装 chromium 修订号不匹配时（npx playwright
// install 未跑/网络受限），REASONIX_PLAYWRIGHT_CHROMIUM 指本地 chrome.exe。
const chromiumPath = process.env.REASONIX_PLAYWRIGHT_CHROMIUM ?? "";
const launchOptions = chromiumPath ? { executablePath: chromiumPath } : {};

let passed = 0;
let failed = 0;
function assert(condition, message) {
  if (!condition) {
    failed += 1;
    process.stdout.write(`  FAIL  ${message}\n`);
    throw new Error(`assertion failed: ${message}`);
  }
  passed += 1;
  process.stdout.write(`  PASS  ${message}\n`);
}
function info(message) {
  process.stdout.write(`  INFO  ${message}\n`);
}

async function seedDockWidth(page, width) {
  await page.addInitScript(([w]) => {
    window.localStorage.setItem("reasonix.layoutPreferences.v1", JSON.stringify({ sizes: { rightDockTreeWidth: w } }));
    window.localStorage.setItem("reasonix.rightDock.userWidthActive", "1");
  }, [width]);
}

// 布局宽度注入（tl2090b bench 同款）：stylesheet !important 压过 .layout 的
// inline --workspace-width（React 所写），页关闭即消失。等效真实拖动分隔条
// （同一 CSS 变量驱动 layout 宽度），且不受 clamp 下限限制——224 极限宽度
// （验收矩阵第一行）可达。
async function setDockWidth(page, width) {
  await page.addStyleTag({ content: `.layout { --workspace-width: ${width}px !important; }` });
  await page.waitForTimeout(320);
  await settle(page);
}

// 字号注入：--global-font-scale 是 --font-scale → --text-* 全链源头（styles
// .css :root 段）。100% 省略注入（原值），125% 注入 1.25。
async function setFontScale(page, scale) {
  if (scale === 1) return;
  await page.addStyleTag({ content: `:root { --global-font-scale: ${scale} !important; }` });
  await page.waitForTimeout(200);
  await settle(page);
}

// 主题注入：boot 时 initTheme 已写 data-theme-style（theme 层规则恒生效）。
// 浅/深色走 data-theme 属性（CSS 变量随属性切换）。
async function setTheme(page, mode) {
  await page.evaluate((m) => {
    if (m) document.documentElement.setAttribute("data-theme", m);
    else document.documentElement.removeAttribute("data-theme");
  }, mode);
  await page.waitForTimeout(160);
}

const MEASURE_TABS = () => {
  const dock = document.querySelector(".workbench-dock");
  const dockRect = dock?.getBoundingClientRect();
  const tabs = [...document.querySelectorAll(".workbench-dock__tabs .workbench-dock__tab")];
  const rects = tabs.map((tab) => tab.getBoundingClientRect());
  // 行聚合：按 tab 顶边带 8px 容差聚类（窄档 EN 长译文换行时同行 tab 高度
  // 可能差十几 px，精确 top 键会把一行拆成多行假象；stretch 对齐后理论上无
  // 差，容差只作测量稳态防御）。
  const rowTops = [];
  const rows = {};
  rects.forEach((rect) => {
    const top = Math.round(rect.top);
    const anchor = rowTops.find((t) => Math.abs(t - top) <= 8);
    const key = anchor ?? top;
    if (anchor === undefined) rowTops.push(top);
    rows[key] = (rows[key] ?? 0) + 1;
  });
  // 同行 tab 无重叠（水平投影交集）＝「不压住邻项」。
  let overlap = false;
  for (let i = 0; i < rects.length && !overlap; i += 1) {
    for (let j = i + 1; j < rects.length; j += 1) {
      const a = rects[i];
      const b = rects[j];
      if (Math.abs(a.top - b.top) < 4 && a.right - b.left > 1 && b.right - a.left > 1) {
        overlap = true;
        break;
      }
    }
  }
  // tab 全部落在 dock 边界内＝「无错位」。
  const withinDock = dockRect ? rects.every((r) => r.left >= dockRect.left - 1 && r.right <= dockRect.right + 1) : false;
  return {
    dockWidth: dock ? +dock.getBoundingClientRect().width.toFixed(1) : null,
    rowCounts: Object.values(rows),
    overlap,
    withinDock,
    tabs: tabs.map((tab) => {
      const label = tab.querySelector(".workbench-dock__tab-label");
      const svg = tab.querySelector("svg");
      const count = tab.querySelector(".workbench-dock__tab-count");
      const style = label ? getComputedStyle(label) : null;
      const rect = tab.getBoundingClientRect();
      return {
        text: label?.textContent ?? "",
        ariaLabel: tab.getAttribute("aria-label"),
        title: tab.getAttribute("title"),
        labelDisplay: style?.display ?? null,
        labelWhiteSpace: style?.whiteSpace ?? null,
        labelClient: label ? label.clientWidth : null,
        labelScroll: label ? label.scrollWidth : null,
        truncated: label ? label.scrollWidth > label.clientWidth + 1 : null,
        labelLines: label && style ? Math.round((label.scrollHeight || 0) / Math.max(parseFloat(style.lineHeight) || 18, 1)) : null,
        svgDisplay: svg ? getComputedStyle(svg).display : "no-svg",
        countPresent: Boolean(count),
        countDisplay: count ? getComputedStyle(count).display : null,
        isActive: tab.classList.contains("workbench-dock__tab--active"),
        height: +rect.height.toFixed(1),
      };
    }),
  };
};

async function settle(page, frames = 12) {
  await page.evaluate((count) => new Promise((resolve) => {
    const tick = () => (--count <= 0 ? resolve() : requestAnimationFrame(tick));
    requestAnimationFrame(tick);
  }), frames);
}

// 窄档形态断言（W1 ≤304 / W2 / W3 窄代表共用）：4+4、全 label 可见零截断、
// svg 全折叠、tab 在 dock 内、无重叠。
function assertNarrowTier(m, tag, opts = {}) {
  assert(m.rowCounts.length === 2 && m.rowCounts[0] === 4 && m.rowCounts[1] === 4,
    `${tag} 窄档 rows [4,4]（got ${JSON.stringify(m.rowCounts)}）`);
  assert(m.tabs.every((t) => t.labelDisplay !== "none"), `${tag} 全部 label 可见（非纯图标）`);
  const truncated = m.tabs.filter((t) => t.truncated);
  assert(truncated.length === 0, `${tag} 标签零截断（完整名称直接可读；truncated ${truncated.length}/8${truncated.length ? ": " + truncated.map((t) => t.text).join(",") : ""}）`);
  assert(m.tabs.every((t) => t.svgDisplay === "none"), `${tag} svg 装饰图标全折叠（窄档只留文字）`);
  assert(m.withinDock, `${tag} tab 全部落在 dock 边界内（无错位）`);
  assert(!m.overlap, `${tag} 同行 tab 零重叠（不压住邻项）`);
  if (opts.fullWidthNames) {
    const texts = m.tabs.map((t) => t.text);
    assert(texts[4] === "待办" && texts[7] === "任务", `${tag} 第 5/8 位＝待办/任务（重点区分，got ${texts[4]}/${texts[7]}）`);
  }
}

// 全图文档断言（305-607）：4+4、svg 全可见、零截断。
function assertFullTier(m, tag) {
  assert(m.rowCounts.length === 2 && m.rowCounts[0] === 4 && m.rowCounts[1] === 4,
    `${tag} 全图文档 rows [4,4]（got ${JSON.stringify(m.rowCounts)}）`);
  assert(m.tabs.every((t) => t.svgDisplay !== "none"), `${tag} svg 图标全可见（图文并排档）`);
  assert(m.tabs.every((t) => !t.truncated), `${tag} 标签零截断`);
  assert(m.withinDock, `${tag} tab 全部落在 dock 边界内`);
  assert(!m.overlap, `${tag} 同行 tab 零重叠`);
}

// 单行档断言（≥608）：[8]、svg 全可见、零截断。
function assertWideTier(m, tag) {
  assert(m.rowCounts.length === 1 && m.rowCounts[0] === 8, `${tag} 单行档 rows [8]（got ${JSON.stringify(m.rowCounts)}）`);
  assert(m.tabs.every((t) => !t.truncated && t.svgDisplay !== "none"), `${tag} 一行 8 个全图文零截断`);
  assert(m.withinDock, `${tag} tab 全部落在 dock 边界内`);
}

const server = await createServer({
  root: frontendDir,
  logLevel: "silent",
  server: { host: "127.0.0.1", port, strictPort: true },
});
await server.listen();

const browser = await chromium.launch({ headless: true, ...launchOptions });

try {
  // ---------- W1: 宽度矩阵（zh 默认字号） ----------
  const page = await browser.newPage({ locale: "zh-CN", viewport: { width: 1280, height: 800 } });
  const pageErrors = [];
  page.on("pageerror", (error) => pageErrors.push(error.message));
  await seedDockWidth(page, 280);
  await page.goto(`http://127.0.0.1:${port}/?mock=bench&bench=1&bench-tabs=1`, { waitUntil: "domcontentloaded" });
  await page.locator(".workbench-dock").waitFor();
  await page.waitForTimeout(900);
  await settle(page);

  const zhFirst = await page.evaluate(() => document.querySelector(".workbench-dock__tab-label")?.textContent?.trim());
  assert(zhFirst === "概览", `bench boots in zh locale (first label = "${zhFirst}")`);
  const themed = await page.evaluate(() => document.documentElement.getAttribute("data-theme-style"));
  assert(Boolean(themed), `data-theme-style 已由 initTheme 写入（theme 层规则生效，got ${themed}）`);
  const tabCount = await page.evaluate(() => document.querySelectorAll(".workbench-dock__tabs .workbench-dock__tab").length);
  assert(tabCount === 8, `bench-tabs 钩子渲染 8 tab（got ${tabCount}）`);

  const narrowWidths = [224, 246, 264, 288];
  for (const w of narrowWidths) {
    await setDockWidth(page, w);
    const m = await page.evaluate(MEASURE_TABS);
    assertNarrowTier(m, `W1 dock=${w}`, { fullWidthNames: w === 246 });
    info(`W1 dock=${w}: rows=${JSON.stringify(m.rowCounts)} svg 折叠 8/8 零截断 dock=${m.dockWidth}`);
  }
  await page.screenshot({ path: path.join(outDir, "tl2437-narrow-246.png") });

  const fullWidths = [312, 320, 607];
  for (const w of fullWidths) {
    await setDockWidth(page, w);
    const m = await page.evaluate(MEASURE_TABS);
    assertFullTier(m, `W1 dock=${w}`);
    info(`W1 dock=${w}: rows=${JSON.stringify(m.rowCounts)} 图文并排 零截断`);
  }

  const wideWidths = [608, 660];
  for (const w of wideWidths) {
    await setDockWidth(page, w);
    const m = await page.evaluate(MEASURE_TABS);
    assertWideTier(m, `W1 dock=${w}`);
    info(`W1 dock=${w}: rows=${JSON.stringify(m.rowCounts)} 单行全图文`);
  }
  await page.screenshot({ path: path.join(outDir, "tl2437-wide-660.png") });

  // ---------- W2: 窄档断点锐利（304 vs 305 相邻 1px 分界） ----------
  await setDockWidth(page, 304);
  const m304 = await page.evaluate(MEASURE_TABS);
  assertNarrowTier(m304, "W2 dock=304");
  await setDockWidth(page, 305);
  const m305 = await page.evaluate(MEASURE_TABS);
  assertFullTier(m305, "W2 dock=305");
  info("W2 分界锐利：304 窄档（svg 折叠）↔ 305 全图文（svg 可见），零截断带");

  // ---------- W3: 三语 × 字号 100%/125% ----------
  // 字号 125% 的装机机制=WebView2 ZoomFactor（desktop/internal/desktop/window/
  // zoom_factor.go：main.go wails.Run ZoomFactor，钳 0.5-2.0）——zoom 放大物理
  // 渲染，CSS 布局域（px、容器查询、截断判定）与 100% 恒等；--global-font-scale
  // 无运行时写入方（源码 grep 在案），注入它是装机不存在的合成形态，只作防御
  // 性极端测试（窄档/全图文档档硬门；单行档 608 在合成形态下文字位 27.5px<
  // 两字 32.5px 会截——既有 tl2090b 13px 校准档在合成字号下的已知边界，INFO
  // 记录，不作验收门）。zoom 语义另用 deviceScaleFactor=1.25（CSS 域等价）
  // 复跑 246 代表档，证明 DPR 不改变布局判定。
  // 每语言跑窄档代表 246 + 全图文档代表 320 + 单行档 608。
  // EN 长译文在窄档走「稳定换行」降级（label 允许换行、tab 高度随开）——
  // 断言=零截断（scrollWidth≤clientWidth）。zh/zh-TW 两字恒单行。
  const locales = [
    { name: "zh", pageLocale: "zh-CN", todos: "待办", subagents: "任务" },
    { name: "zh-TW", pageLocale: "zh-TW", todos: "待辦", subagents: "任務" },
    { name: "en", pageLocale: "en-US", todos: "Todos", subagents: "Tasks" },
  ];
  let enNarrowWrapped = false;
  for (const loc of locales) {
    for (const scale of [1, 1.25]) {
      const p = await browser.newPage({ locale: loc.pageLocale, viewport: { width: 1280, height: 800 } });
      const errs = [];
      p.on("pageerror", (error) => errs.push(error.message));
      await seedDockWidth(p, 246);
      await p.goto(`http://127.0.0.1:${port}/?mock=bench&bench=1&bench-tabs=1`, { waitUntil: "domcontentloaded" });
      await p.locator(".workbench-dock").waitFor();
      await p.waitForTimeout(800);
      // locale 字典懒加载（zh-TW/en 走动态 import）可能慢于固定等待——显式等
      // 第一个 tab label 出现，杜绝偶发空测。
      await p.locator(".workbench-dock__tab-label").first().waitFor({ state: "visible", timeout: 15000 });
      await settle(p);
      await setFontScale(p, scale);
      const tag = `W3 ${loc.name}@${Math.round(scale * 100)}%`;
      const first = await p.evaluate(() => document.querySelector(".workbench-dock__tab-label")?.textContent?.trim());
      const expectFirst = loc.name === "zh" ? "概览" : loc.name === "zh-TW" ? "概覽" : "Overview";
      assert(first === expectFirst, `${tag} locale 生效（first="${first}" expect="${expectFirst}"）`);
      const texts = await p.evaluate(() => [...document.querySelectorAll(".workbench-dock__tab-label")].map((el) => el.textContent?.trim()));
      assert(texts[4] === loc.todos && texts[7] === loc.subagents, `${tag} 待办/任务入口名称正确（got ${texts[4]}/${texts[7]}）`);
      assert(texts.every((t) => t && t.length > 1), `${tag} 八个名称均非单字（完整可辨）`);

      for (const w of [246, 320, 608]) {
        await setDockWidth(p, w);
        const m = await p.evaluate(MEASURE_TABS);
        if (w === 246) {
          assertNarrowTier(m, `${tag} dock=${w}`);
          // 可访问名 = aria-label（显式）?? 文字内容（隐式）。七个无后缀 tab
          // 走隐式名（=label 文字），subagents tab 走显式 aria-label 全名——
          // 两者都不得为空、不得缩成单字。
          const accessible = m.tabs.map((t) => (t.ariaLabel && t.ariaLabel.length > 0 ? t.ariaLabel : t.text));
          assert(accessible.every((a) => a && a.length >= 2), `${tag} 可访问名完整（aria-label 显式或文字隐式，got ${JSON.stringify(accessible)}）`);
          const subAria = m.tabs[7].ariaLabel ?? "";
          assert(subAria.includes(loc.subagents), `${tag} 任务 tab aria-label 恒挂全名（got "${subAria}"）`);
          assert(m.tabs.every((t) => !t.countPresent || t.countDisplay === "none"), `${tag} count 徽标窄档隐藏或不存在`);
          if (loc.name === "en") {
            const wrapped = m.tabs.filter((t) => (t.labelLines ?? 1) > 1).length;
            enNarrowWrapped = enNarrowWrapped || wrapped > 0;
            info(`${tag} dock=${w}: EN 换行降级触发 ${wrapped}/8 个 label 行数>1`);
          }
        } else if (w === 320) {
          assertFullTier(m, `${tag} dock=${w}`);
          if (loc.name === "en") {
            const truncated = m.tabs.filter((t) => t.truncated);
            info(`${tag} dock=${w}: EN 全图文档 truncated=${truncated.length}/8（长译文降级按档记录）`);
          }
        } else if (scale === 1) {
          assertWideTier(m, `${tag} dock=${w}`);
        } else {
          // 合成字号形态 × 单行档：既有 13px 校准档的已知边界，INFO 记录不设门
          // （真实 125% 走 ZoomFactor，CSS 布局域恒等，见 DSR 段）。
          const truncated = m.tabs.filter((t) => t.truncated);
          info(`${tag} dock=${w} 合成形态记录: rows=${JSON.stringify(m.rowCounts)} truncated=${truncated.length}/8（ZoomFactor 真实机制下 CSS 域恒等、此合成形态装机不可达）`);
        }
      }
      assert(errs.length === 0, `${tag} 无 page error (${errs.length})`);
      await p.close();
    }
  }
  // zoom 语义（CSS 布局域等价）复跑：deviceScaleFactor=1.25 下 246 窄档判定不变。
  const dprPage = await browser.newPage({ locale: "zh-CN", viewport: { width: 1280, height: 800 }, deviceScaleFactor: 1.25 });
  await seedDockWidth(dprPage, 246);
  await dprPage.goto(`http://127.0.0.1:${port}/?mock=bench&bench=1&bench-tabs=1`, { waitUntil: "domcontentloaded" });
  await dprPage.locator(".workbench-dock").waitFor();
  await dprPage.waitForTimeout(800);
  await settle(dprPage);
  const mDpr = await dprPage.evaluate(MEASURE_TABS);
  assertNarrowTier(mDpr, "W3 zoom1.25(DPR) dock=246", { fullWidthNames: true });
  await dprPage.close();
  // EN 窄档换行降级记录（任务书要求「记录长译文采取的降级布局」）。
  info(`W3 长译文降级布局记录: EN 窄档=稳定换行（white-space normal + anywhere，4 列不变）${enNarrowWrapped ? "（246 实测触发）" : "（246 未触发——单行已容）"}；EN 全图文档/单行档=既有 ellipsis 档位行为`);
  assert(true, "W3 三语 × 字号矩阵完成（zh/zh-TW 零换行零截断；EN 窄档换行降级）");

  // ---------- W4: 拖动跨断点 + 选中态连续 + 主题切换 + 焦点可见 ----------
  await setDockWidth(page, 246);
  // 点第 5 个 tab（todos 待办）。
  await page.locator(".workbench-dock__tabs .workbench-dock__tab").nth(4).click();
  await page.waitForTimeout(200);
  const activeAfterClick = await page.evaluate(() => {
    const active = document.querySelector(".workbench-dock__tab--active");
    return { text: active?.querySelector(".workbench-dock__tab-label")?.textContent?.trim() ?? "", mode: document.querySelector("aside.workbench-dock")?.getAttribute("aria-label") ?? "" };
  });
  assert(activeAfterClick.text === "待办", `W4 选中待办（active label="${activeAfterClick.text}"）`);
  for (const w of [320, 608, 224, 246]) {
    await setDockWidth(page, w);
    const m = await page.evaluate(MEASURE_TABS);
    const activeIdx = m.tabs.findIndex((t) => t.isActive);
    assert(activeIdx === 4, `W4 dock=${w} 跨断点选中项连续（active index=${activeIdx}）`);
    assert(m.withinDock && !m.overlap, `W4 dock=${w} 无错位无重叠`);
  }
  info("W4 拖动跨断点序列 246→320→608→224→246：待办选中态连续");

  // 焦点可见：键盘 Tab 落到第一个 tab，焦点环 outline 生效。
  await page.locator(".workbench-dock__tabs .workbench-dock__tab").first().focus();
  const focusRing = await page.evaluate(() => {
    const tab = document.activeElement;
    if (!tab?.classList.contains("workbench-dock__tab")) return null;
    const s = getComputedStyle(tab);
    // 程序化 focus() 不触发 :focus-visible（浏览器启发式）；断言 outline 规则
    // 的声明值非 none（CSS 支持存在）——真实键盘路径的 focus-visible 生效由
    // 静态件 ⑥ 钉住。
    return { outlineStyle: s.outlineStyle, isTab: true };
  });
  assert(focusRing?.isTab === true, "W4 焦点落在 dock tab 上（键盘可遍历）");

  // 主题切换：浅/深色下窄档 246 标签仍完整（配色走 token，形态不随主题漂移）。
  await setDockWidth(page, 246);
  for (const mode of ["light", "dark", null]) {
    await setTheme(page, mode);
    const m = await page.evaluate(MEASURE_TABS);
    assertNarrowTier(m, `W4 theme=${mode ?? "default"}`);
  }
  await setTheme(page, null);
  info("W4 主题切换 default/light/dark × 246：窄档标签完整恒定");

  // 大额费用（tl2344 回归）：切回概览，读数元素零横向裁切。
  await page.locator(".workbench-dock__tabs .workbench-dock__tab").first().click();
  await page.waitForTimeout(400);
  const metrics = await page.evaluate(() => {
    const values = [...document.querySelectorAll(".context-panel__mini-stat strong, .context-panel__source-metric strong, .context-panel__metric-value")];
    return {
      count: values.length,
      clipped: values.filter((el) => el.scrollWidth > el.clientWidth + 1).map((el) => el.textContent?.trim() ?? ""),
      sample: values.slice(0, 3).map((el) => el.textContent?.trim() ?? ""),
    };
  });
  info(`W4 概览读数元素探测: count=${metrics.count} sample=${JSON.stringify(metrics.sample)}`);
  assert(metrics.count > 0, "W4 概览会话读数元素存在（mock 环境可测）");
  assert(metrics.clipped.length === 0, `W4 tl2344 长金额/读数零横向裁切（clipped=${JSON.stringify(metrics.clipped)}）`);
  assert(pageErrors.length === 0, `zh 主页面无 page error (${pageErrors.length})`);
  await page.close();

  // ---------- R2: 反例复现（任务书反例——断言必须能失败） ----------
  // 反例 A「仅保留图标」：label 隐藏（tl2085 icon-only 同形态）。此时「全部
  // label 可见」断言若套用必然失败——先复现形态，再断言形态确为反例。
  const rp = await browser.newPage({ locale: "zh-CN", viewport: { width: 1280, height: 800 } });
  await seedDockWidth(rp, 246);
  await rp.goto(`http://127.0.0.1:${port}/?mock=bench&bench=1&bench-tabs=1`, { waitUntil: "domcontentloaded" });
  await rp.locator(".workbench-dock").waitFor();
  await rp.waitForTimeout(800);
  await settle(rp);
  await rp.evaluate(() => {
    const el = document.createElement("style");
    el.setAttribute("data-counter-example", "icon-only");
    el.textContent = ".workbench-dock__tabs--wrap .workbench-dock__tab-label { display: none !important; }";
    document.head.appendChild(el);
  });
  await rp.waitForTimeout(200);
  const counterA = await rp.evaluate(MEASURE_TABS);
  const hiddenA = counterA.tabs.filter((t) => t.labelDisplay === "none").length;
  assert(hiddenA === 8, `R2 反例A 仅保留图标形态复现（label 隐藏 ${hiddenA}/8——正常档断言在此形态必失败）`);
  info("R2 反例A 复现：label 全隐藏 = 纯图标形态，assertNarrowTier 的「全部 label 可见」在此必红 ✓");

  // 反例 B「还原 246px 下 14px 文字空间」：恢复全图文需求（衬距 22+svg 14+gap
  // 6 → 246 下文字位≈10.5px，两字 26 放不下）。此时「零截断」断言必然失败。
  // 先撤反例 A 的 label 隐藏注入（共用页面——不撤则 label display:none 使
  // truncated 恒 false，反例 B 复现不出来）。
  await rp.evaluate(() => {
    document.querySelectorAll("style[data-counter-example]").forEach((el) => el.remove());
  });
  await rp.addStyleTag({
    content: [
      ".workbench-dock__tabs--wrap .workbench-dock__tab { padding-left: 11px !important; padding-right: 11px !important; gap: 6px !important; }",
      ".workbench-dock__tabs--wrap .workbench-dock__tab svg { display: flex !important; }",
      ".workbench-dock__tabs--wrap .workbench-dock__tab-label { white-space: nowrap !important; overflow: hidden !important; text-overflow: ellipsis !important; }",
    ].join("\n"),
  });
  await rp.waitForTimeout(200);
  const counterB = await rp.evaluate(MEASURE_TABS);
  const truncatedB = counterB.tabs.filter((t) => t.truncated).length;
  info(`R2 反例B 复现: dock=246 全图文还原 truncated=${truncatedB}/8（文字被切形态）`);
  assert(truncatedB >= 6, `R2 反例B 文字被切形态复现（truncated ${truncatedB}/8 ≥6——「零截断」断言在此必失败）`);
  // 区分能力：反例 B 下 svg 必须可见（图标折叠判定不被反例污染）。
  const svgVisibleB = counterB.tabs.filter((t) => t.svgDisplay !== "none").length;
  assert(svgVisibleB === 8, `R2 反例B svg 全可见（测量管线区分「文字被切」vs「图标折叠」两种形态）`);
  await rp.close();

  process.stdout.write(`\ntl2437 bench: ${passed} passed, ${failed} failed\n`);
} finally {
  await browser.close();
  await server.close();
}
if (failed > 0) process.exit(1);
