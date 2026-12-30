// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/refcard-inline-overlap.test.ts
//
// tl2429 R1：气泡内引用卡与内联图片附件重叠。根因：.msg-refcard 的
// display:flex 与更靠后的 .msg-attachment 基础规则（display:grid，2 列 +
// height:64px）同特异性被覆盖，4 个子元素（slot/icon/main/copy）摆成 2x2：
// 标题区（main）折到第 2 行第 1 列（38px 宽，截断）并溢出固定高度卡外，
// 与下方图片附件行重叠。修复 = 覆盖规则选择器提为 .msg-attachment.msg-refcard。
//
// jsdom 无真实布局——按任务书口径用 playwright 真实浏览器 + 真实 styles.css
// 渲染 Message.tsx 的实际 DOM 结构（正文 → msg-refcards → msg-attachments，
// 图片带 tooltip-trigger--block wrapper），getBoundingClientRect 做重叠检测。
// 三组合回归（纯引用 / 纯图片 / 引用+多图）+ 破坏即红（注入回退样式必须测出重叠）。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
const stylesCss = readFileSync(resolve(testDir, "../styles.css"), "utf8");

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

// playwright 在 PLAYWRIGHT_BROWSERS_PATH 环境变量求值时读取，先归一再 import。
const frontendDir = resolve(testDir, "../..");
process.env.PLAYWRIGHT_BROWSERS_PATH = !process.env.PLAYWRIGHT_BROWSERS_PATH || process.env.PLAYWRIGHT_BROWSERS_PATH === ".pw-browsers"
  ? resolve(frontendDir, ".pw-browsers")
  : process.env.PLAYWRIGHT_BROWSERS_PATH;
const { chromium } = await import("playwright");

// 启动链：显式可执行 > 系统 Edge > 系统 Chrome > playwright 自带 chromium。
// 工作机/CI 都不必额外下载浏览器即可跑。
async function launchBrowser() {
  if (process.env.PLAYWRIGHT_EXECUTABLE_PATH) {
    return chromium.launch({ headless: true, executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH });
  }
  for (const channel of ["msedge", "chrome"]) {
    try {
      return await chromium.launch({ headless: true, channel });
    } catch {
      // 本机无该 channel，继续尝试下一个。
    }
  }
  return chromium.launch({ headless: true });
}

// refCardHtml 复刻 RefBubbleCards.tsx 的 DOM（含 copy 按钮 = 4 子元素形态，
// 正是 grid 折行触发条件）；imageCardHtml 复刻 MessageAttachments.tsx 图片卡
// （Tooltip block wrapper + msg-attachment--image）。
const REF_CARD = (slot: string, title: string, meta: string, withCopy: boolean) => `
  <div class="msg-attachment msg-refcard msg-refcard--session" title="t">
    <span class="msg-refcard__slot" aria-hidden="true">${slot}</span>
    <span class="msg-attachment__icon msg-refcard__icon msg-refcard__icon--session" aria-hidden="true">i</span>
    <span class="msg-attachment__main">
      <span class="msg-attachment__name">${title}</span>
      <span class="msg-attachment__meta">${meta}</span>
    </span>
    ${withCopy ? `<button class="msg-refcard__copy" type="button"><svg width="13" height="13"></svg></button>` : ""}
  </div>`;
const IMAGE_CARD = (tag: string) => `
  <div class="tooltip-trigger tooltip-trigger--block">
    <div class="msg-attachment msg-attachment--image" role="button" tabindex="0">
      <span class="msg-attachment__icon msg-attachment__icon--image" aria-hidden="true">${tag}</span>
      <span class="msg-attachment__main"><span class="msg-attachment__name">x.png</span><span class="msg-attachment__meta">PNG</span></span>
    </div>
  </div>`;
const FILE_CARD = `<div class="msg-attachment msg-attachment--file" role="button" tabindex="0">
  <span class="msg-attachment__icon" aria-hidden="true">f</span>
  <span class="msg-attachment__main"><span class="msg-attachment__name">doc.md</span><span class="msg-attachment__meta">MD · 文件引用</span></span>
</div>`;

const pageHtml = (bodyChildren: string, extraStyle = "") => `<!doctype html><html><head><style>${stylesCss}${extraStyle}</style></head>
<body><div style="width:760px; padding:12px"><div class="msg__body">${bodyChildren}</div></div>
<script>
// 采样器以页面内联脚本形式进浏览器，避免 tsx/esbuild 转换 evaluate 回调。
window.__sampleRects = function () {
  function rect(el) { return el ? el.getBoundingClientRect() : null; }
  function q(sel) { return document.querySelector(sel); }
  var imgs = document.querySelectorAll(".msg-attachments:not(.msg-refcards) .msg-attachment--image");
  var imgRects = [];
  for (var i = 0; i < imgs.length; i++) imgRects.push(imgs[i].getBoundingClientRect());
  return {
    display: getComputedStyle(q(".msg-refcard")).display,
    card: rect(q(".msg-refcard")),
    main: rect(q(".msg-refcard .msg-attachment__main")),
    name: rect(q(".msg-refcard .msg-attachment__name")),
    refArea: rect(q(".msg-refcards")),
    imgArea: rect(q(".msg-attachments:not(.msg-refcards)")),
    images: imgRects,
    file: rect(q(".msg-attachments:not(.msg-refcards) .msg-attachment--file"))
  };
};
</script></body></html>`;

// rects 采样：引用卡、卡内标题区（main）、标题文字行（name）、引用区容器、
// 图片区容器、图片卡各实例、文件卡——全部真实 getBoundingClientRect。
type Rects = {
  card: DOMRect; main: DOMRect; name: DOMRect;
  refArea: DOMRect; imgArea: DOMRect | null;
  images: DOMRect[]; file: DOMRect | null; display: string;
};
async function sampleRects(page: import("playwright").Page): Promise<Rects> {
  return await page.evaluate("window.__sampleRects()") as Rects;
}

// overlap：严格面积交叠（边缘贴合不算）。
function overlap(a: DOMRect | null, b: DOMRect | null): boolean {
  if (!a || !b) return false;
  return Math.min(a.bottom, b.bottom) > Math.max(a.top, b.top)
    && Math.min(a.right, b.right) > Math.max(a.left, b.left);
}

const browser = await launchBrowser();
try {
  const page = await browser.newPage({ viewport: { width: 900, height: 800 } });

  console.log("\n组合 A：引用卡 + 2 图片（tl2429 复现路径）");
  await page.setContent(pageHtml(`
    <div class="msg__text">正文</div>
    <div class="msg-attachments msg-refcards">${REF_CARD("{1}", "人员分析会话标题很长会被窄栏截断", "已附带 12 条对话消息", true)}</div>
    <div class="msg-attachments">${IMAGE_CARD("A")}${IMAGE_CARD("B")}</div>
  `), { waitUntil: "load" });
  let r = await sampleRects(page);
  ok(r.display === "flex", `引用卡 display 应为 flex（实际 ${r.display}）`);
  ok(!overlap(r.main, r.imgArea), "标题区与图片附件容器不重叠");
  ok(!overlap(r.card, r.imgArea), "引用卡与图片附件容器不重叠");
  for (const [i, img] of r.images.entries()) {
    ok(!overlap(r.card, img) && !overlap(r.main, img) && !overlap(r.name, img), `图片 ${i + 1} 与卡/标题/文字均不重叠`);
  }
  ok(r.main.bottom <= r.card.bottom + 0.5, `标题区不溢出卡底（main ${r.main.bottom.toFixed(1)} <= 卡 ${r.card.bottom.toFixed(1)}）`);
  ok(r.name.top >= r.card.top && r.name.bottom <= r.card.bottom + 0.5, "标题文字完整落在卡内");

  console.log("\n组合 B：纯引用（无图片）");
  await page.setContent(pageHtml(`
    <div class="msg__text">正文</div>
    <div class="msg-attachments msg-refcards">${REF_CARD("{2}", "另一个会话标题", "无可用对话内容", false)}</div>
  `), { waitUntil: "load" });
  r = await sampleRects(page);
  ok(r.display === "flex", `引用卡 display 应为 flex（实际 ${r.display}）`);
  ok(r.main.bottom <= r.card.bottom + 0.5, "标题区不溢出卡底");
  ok(r.name.top >= r.card.top && r.name.bottom <= r.card.bottom + 0.5, "标题文字完整落在卡内");
  ok(r.imgArea === null, "无图片区渲染");

  console.log("\n组合 C：纯图片（无引用卡）");
  await page.setContent(pageHtml(`
    <div class="msg__text">正文</div>
    <div class="msg-attachments">${IMAGE_CARD("A")}${IMAGE_CARD("B")}</div>
  `), { waitUntil: "load" });
  const noCard = await page.evaluate<boolean>("document.querySelector('.msg-refcard') === null");
  ok(noCard, "无引用卡渲染");
  const imgsB = await page.evaluate(
    "Array.prototype.map.call(document.querySelectorAll('.msg-attachment--image'), function (el) { return el.getBoundingClientRect(); })",
  ) as DOMRect[];
  ok(imgsB.length === 2 && !overlap(imgsB[0], imgsB[1]), "两张图片卡并排不重叠");

  console.log("\n组合 D：引用 + 多图 + 文件卡（混合附件）");
  await page.setContent(pageHtml(`
    <div class="msg__text">正文</div>
    <div class="msg-attachments msg-refcards">${REF_CARD("{1}", "会话标题", "已附带 3 条对话消息", true)}</div>
    <div class="msg-attachments">${IMAGE_CARD("A")}${IMAGE_CARD("B")}${IMAGE_CARD("C")}${FILE_CARD}</div>
  `), { waitUntil: "load" });
  r = await sampleRects(page);
  ok(r.display === "flex", `引用卡 display 应为 flex（实际 ${r.display}）`);
  ok(!overlap(r.card, r.imgArea) && !overlap(r.main, r.imgArea) && !overlap(r.name, r.imgArea), "引用卡各部与附件区不重叠");
  ok(r.file !== null && !overlap(r.card, r.file) && !overlap(r.main, r.file), "文件卡与引用卡不重叠");
  ok(r.main.bottom <= r.card.bottom + 0.5, "标题区不溢出卡底");

  console.log("\n破坏即红：注入更高特异性回退样式（.msg-attachments .msg-refcard → grid），检测器必须抓到重叠");
  await page.setContent(pageHtml(`
    <div class="msg__text">正文</div>
    <div class="msg-attachments msg-refcards">${REF_CARD("{1}", "人员分析会话标题很长会被窄栏截断", "已附带 12 条对话消息", true)}</div>
    <div class="msg-attachments">${IMAGE_CARD("A")}${IMAGE_CARD("B")}</div>
  `, "\n.msg-attachments .msg-refcard { display: grid; }"), { waitUntil: "load" });
  const broken = await sampleRects(page);
  ok(broken.display === "grid", `回退样式下 display 变 grid（实际 ${broken.display}）`);
  ok(overlap(broken.main, broken.imgArea), "回退形态下标题区与图片区重叠——重叠检测器有效");
} finally {
  await browser.close();
}

console.log(`\n${passed} passed, ${failed} failed`);
process.exit(failed > 0 ? 1 : 0);
