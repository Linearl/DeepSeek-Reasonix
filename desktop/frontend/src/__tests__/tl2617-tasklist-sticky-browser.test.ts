// Run: node scripts/tsx-test.mjs src/__tests__/tl2617-tasklist-sticky-browser.test.ts
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";

const css = readFileSync(resolve(dirname(fileURLToPath(import.meta.url)), "../styles.css"), "utf8");
const browser = await (async () => {
  const executablePath = process.env.PLAYWRIGHT_EXECUTABLE_PATH;
  if (executablePath) return chromium.launch({ headless: true, executablePath });
  for (const channel of ["msedge", "chrome"]) {
    try {
      return await chromium.launch({ headless: true, channel });
    } catch { /* try the next local browser */ }
  }
  return chromium.launch({ headless: true });
})();

try {
  const rows = Array.from({ length: 80 }, (_, i) =>
    `<tr><td>${2600 + i}</td><td>检查首行文字是否穿过表头 ${i}</td></tr>`).join("");
  for (const theme of ["light", "dark"] as const) {
    const page = await browser.newPage({ viewport: { width: 640, height: 320 }, colorScheme: theme });
    await page.setContent(`<!doctype html><html data-theme="${theme}"><style>${css}</style>
      <div class="tlpanel__table-wrap" style="height:220px;width:480px">
        <table class="tlpanel__table"><thead><tr>
          <th><button class="tlpanel__sort">编号</button></th>
          <th><button class="tlpanel__sort">任务</button></th>
        </tr></thead>
        <tbody>${rows}</tbody></table></div></html>`);
    const wrap = page.locator(".tlpanel__table-wrap");
    const header = page.locator("th").last();
    // 从同一滚动位置分别截取“有正文”和“隐藏正文”。表头内部像素应完全一致。
    await wrap.evaluate((el) => { el.scrollTop = 201; });
    const pos = await header.evaluate((th) => {
      const box = th.getBoundingClientRect();
      const region = th.closest(".tlpanel__table-wrap")!;
      const style = getComputedStyle(th);
      return {
        clip: { x: Math.ceil(box.x) + 2, y: Math.ceil(box.y) + 2,
          width: Math.floor(box.width) - 5, height: Math.floor(box.height) - 5 },
        top: box.top - region.getBoundingClientRect().top, z: Number(style.zIndex),
        scrolled: region.scrollTop, position: style.position,
      };
    });
    assert(pos.scrolled > 100 && Math.abs(pos.top) < 3 && pos.position === "sticky", theme);
    const shot = () => page.screenshot({ clip: pos.clip });
    const mask = async () => {
      const visible = await shot();
      const hide = await page.addStyleTag({ content: ".tlpanel__table tbody { visibility:hidden }" });
      const clear = await shot();
      await hide.evaluate((el) => el.parentNode?.removeChild(el));
      return visible.equals(clear);
    };
    assert(await mask(), theme + " header leaks body text");
    assert(pos.z > 0, theme + " header has no stacking level");
    await page.addStyleTag({ content: ".tlpanel__table th { background: transparent !important }" });
    assert(!(await mask()), theme + " detector must catch a transparent header");
    await page.close();
    console.log(theme + " sticky header and transparent control: PASS");
  }
} finally {
  await browser.close();
}
