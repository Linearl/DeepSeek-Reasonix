// Run: node scripts/tsx-test.mjs src/__tests__/tl2573-local-link-probe.test.ts
//
// tl2573 纯函数层：①链接目标分类器（三种输入：Markdown 标题链接 / 裸路径 /
// 裸地址；网页、锚点、邮件、被拦截协议不得误判为本地文件）②探测客户端
// （按标签+规范路径去重、并发上限、缓存寿命、超时、远程路径不自动探测、
// 新桥缺失时回退旧探针且空返回 ≠ 不存在）③选区→唯一链接目标的范围判定。

import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://reasonix.local/" });
const { window } = dom;
(globalThis as Record<string, unknown>).window = window;
(globalThis as Record<string, unknown>).document = window.document;
(globalThis as Record<string, unknown>).HTMLElement = window.HTMLElement;
(globalThis as Record<string, unknown>).Node = window.Node;
(globalThis as Record<string, unknown>).Element = window.Element;

let passed = 0;
let failed = 0;
function ok(value: unknown, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

const { classifyLocalLinkTarget, isExplicitLocalPathHref } = await import("../lib/localFileUrl");
const {
  probeLocalLinkTarget,
  isRemoteLocalPath,
  LOCAL_LINK_PROBE_TTL_MS,
  LOCAL_LINK_PROBE_CONCURRENCY,
  LOCAL_LINK_PROBE_TIMEOUT_MS,
  __resetLocalLinkProbeForTests,
} = await import("../lib/localLinkProbe");
const { uniqueLocalLinkTargetFromRange } = await import("../lib/localLinkSelection");

console.log("\ntl2573 ① 链接目标分类器");

// 显式本地文件 URL（含任务书示例的尖括号 + 空格 + 中文形态）
for (const href of [
  "file:///D:/项目/实验 报告/index.html",
  "file:///D:/%E9%A1%B9%E7%9B%AE/index.html",
]) {
  const target = classifyLocalLinkTarget(href);
  eq(target.kind, "absolute", `file URL is absolute: ${href}`);
}
// file URL percent-escapes are decoded
eq((classifyLocalLinkTarget("file:///D:/a%20b/c.md") as { path?: string }).path, "D:/a b/c.md", "file URL percent-escapes are decoded");
// 反例：文件名字面含 "%20"（模型写成 %2520）——只能解码一次，不得解成空格指向另一个文件。
eq((classifyLocalLinkTarget("file:///D:/a%2520b.md") as { path?: string }).path, "D:/a%20b.md", "a file URL is decoded exactly once (a literal %20 in the name survives)");
eq((classifyLocalLinkTarget("file:///D:/100%25.md") as { path?: string }).path, "D:/100%.md", "a literal percent sign in a file URL name survives one decode");

// Windows 盘符、带前导斜线的盘符
eq((classifyLocalLinkTarget("D:/项目/index.html") as { path?: string }).path, "D:/项目/index.html", "drive path is absolute");
eq(classifyLocalLinkTarget("d:\\docs\\report.md").kind, "absolute", "backslash drive path is absolute");
const slashed = classifyLocalLinkTarget("/D:/docs/report.md");
eq(slashed.kind, "absolute", "leading-slash drive path is absolute");
eq(slashed.kind === "absolute" ? slashed.path : "", "D:/docs/report.md", "leading slash before the drive letter is dropped");
eq(classifyLocalLinkTarget("\\\\nas\\share\\docs\\report.md").kind, "absolute", "UNC backslash form is absolute");

// 可判定为文件的项目相对路径
for (const href of ["docs/report.md", "./docs/GUIDE.md", "../out/结果.html", "设计/首页.png", "attachments/", "D:/x".replace("D:/x", "src/lib/a.ts")]) {
  eq(classifyLocalLinkTarget(href).kind, "relative", `file-shaped relative path is relative: ${href}`);
}
eq((classifyLocalLinkTarget("docs/my%20report.md") as { path?: string }).path, "docs/my report.md", "relative percent-escapes are decoded");
eq((classifyLocalLinkTarget("docs/100%.md") as { path?: string }).path, "docs/100%.md", "a literal percent sign is kept when decoding fails");

// 不得误判为本地文件：网页、协议相对、邮件、锚点、协议 URI、非文件相对地址、被拦截协议
for (const href of [
  "https://example.com/a/b.md",
  "http://example.com",
  "//example.com/page",
  "mailto:a@b.c",
  "#section",
  "obsidian://open?vault=x&file=a.md",
  "javascript:alert(1)",
  "README",
  "api/v2",
  "index.html",
  "C:",
  "D:/x/y.md:stream",
  "D:/CON.md",
  "",
  "   ",
  undefined,
]) {
  eq(classifyLocalLinkTarget(href).kind, "other", `not a local file: ${String(href)}`);
}

// urlTransform 放行面：盘符形态必须被放行（否则被清洗为空串后才猜目标），
// 网页/协议/邮件照旧交给默认清洗。
eq(isExplicitLocalPathHref("D:/docs/report.md"), true, "drive path is passed through url sanitisation");
eq(isExplicitLocalPathHref("docs/report.md"), true, "file-shaped relative path is passed through");
eq(isExplicitLocalPathHref("https://example.com/a.md"), false, "web URLs are not treated as explicit local paths");
eq(isExplicitLocalPathHref("javascript:alert(1)"), false, "blocked protocols stay on the default sanitiser");
eq(isExplicitLocalPathHref("README"), false, "bare non-file relative addresses stay on the default sanitiser");

console.log("\ntl2573 ② 探测客户端");

type View = { status: string; path: string; isDir: boolean; openable: boolean };
const calls: Array<{ tabID: string; path: string }> = [];
let resolveNext: Array<(view: View) => void> = [];
let legacyCalls = 0;
let withNewBridge = true;
function installBridge(view: (tabID: string, path: string) => Promise<View>) {
  const app: Record<string, unknown> = {
    ResolveOpenablePathForTab: async () => { legacyCalls += 1; return ""; },
  };
  if (withNewBridge) {
    app.ResolveLocalLinkTargetForTab = (tabID: string, path: string) => {
      calls.push({ tabID, path });
      return view(tabID, path);
    };
  }
  (window as unknown as Record<string, unknown>).go = { main: { App: app } };
  (globalThis as Record<string, unknown>).window = window;
}
const deferred = () => new Promise<View>((resolve) => { resolveNext.push(resolve); });
const immediate = (status: string, extra: Partial<View> = {}): ((tabID: string, path: string) => Promise<View>) =>
  async (_tabID: string, p: string) => ({ status, path: p, isDir: false, openable: true, ...extra });

// 去重：同一标签 + 同一目标的并发探测只发一次 IPC，结果共享。
{
  __resetLocalLinkProbeForTests();
  calls.length = 0;
  resolveNext = [];
  installBridge(deferred);
  const a = probeLocalLinkTarget("tab-1", { kind: "absolute", path: "D:/a.md" });
  const b = probeLocalLinkTarget("tab-1", { kind: "absolute", path: "D:/a.md" });
  eq(calls.length, 1, "same tab + same target shares one in-flight probe");
  resolveNext[0]({ status: "exists", path: "D:\\a.md", isDir: false, openable: true });
  const [va, vb] = await Promise.all([a, b]);
  eq(va?.status, "exists", "first caller receives the shared result");
  eq(vb?.status, "exists", "second caller receives the shared result");
  await probeLocalLinkTarget("tab-1", { kind: "absolute", path: "D:/a.md" });
  eq(calls.length, 1, "a settled result inside the TTL is reused (no second IPC)");
  await probeLocalLinkTarget("tab-1", { kind: "absolute", path: "D:/a.md" }, { force: true });
  eq(calls.length, 2, "force bypasses the TTL cache (explicit action re-verifies)");
  resolveNext[1]({ status: "missing", path: "D:\\a.md", isDir: false, openable: false });
}

// 目标键区分标签（会话路径上下文）：同名相对路径在不同标签下各探各的。
{
  __resetLocalLinkProbeForTests();
  calls.length = 0;
  resolveNext = [];
  installBridge(deferred);
  void probeLocalLinkTarget("tab-A", { kind: "relative", path: "docs/x.md" });
  void probeLocalLinkTarget("tab-B", { kind: "relative", path: "docs/x.md" });
  eq(calls.length, 2, "the same relative target under two tabs is probed per tab");
  for (const r of resolveNext.splice(0)) r({ status: "exists", path: "D:\\x.md", isDir: false, openable: true });
  await new Promise((r) => setTimeout(r, 0));
}

// 缓存寿命：过期后重新探测。
{
  __resetLocalLinkProbeForTests();
  calls.length = 0;
  installBridge(immediate("exists"));
  await probeLocalLinkTarget("tab-1", { kind: "absolute", path: "D:/c.md" });
  const realNow = Date.now.bind(Date);
  Date.now = () => realNow() + LOCAL_LINK_PROBE_TTL_MS + 1;
  await probeLocalLinkTarget("tab-1", { kind: "absolute", path: "D:/c.md" });
  Date.now = realNow;
  eq(calls.length, 2, "an expired cache entry is re-probed");
}

// 并发上限：排队的探测不得同时在途数超过上限。
{
  __resetLocalLinkProbeForTests();
  calls.length = 0;
  resolveNext = [];
  installBridge(deferred);
  const total = LOCAL_LINK_PROBE_CONCURRENCY + 5;
  const pending = Array.from({ length: total }, (_, i) =>
    probeLocalLinkTarget("tab-1", { kind: "absolute", path: `D:/q${i}.md` }));
  eq(calls.length, LOCAL_LINK_PROBE_CONCURRENCY, `at most ${LOCAL_LINK_PROBE_CONCURRENCY} probes run concurrently`);
  let guard = 0;
  let peakInFlight = 0;
  while (resolveNext.length > 0 && guard < 10) {
    for (const r of resolveNext.splice(0)) r({ status: "exists", path: "x", isDir: false, openable: true });
    await new Promise((r) => setTimeout(r, 0));
    peakInFlight = Math.max(peakInFlight, resolveNext.length);
    guard += 1;
  }
  eq(calls.length, total, "queued probes run as slots free up");
  ok(peakInFlight <= LOCAL_LINK_PROBE_CONCURRENCY, `after each release at most ${LOCAL_LINK_PROBE_CONCURRENCY} probes are in flight (peak ${peakInFlight})`);
  await Promise.all(pending);
}

// 超时：卡住的探测返回 null（不可用），迟到结果被丢弃且不污染缓存。
{
  __resetLocalLinkProbeForTests();
  calls.length = 0;
  resolveNext = [];
  installBridge(deferred);
  const realTimeout = globalThis.setTimeout;
  const started = Date.now();
  const outcome = probeLocalLinkTarget("tab-1", { kind: "absolute", path: "D:/slow.md" });
  eq(await Promise.race([outcome.then(() => "settled"), new Promise((r) => realTimeout(r, LOCAL_LINK_PROBE_TIMEOUT_MS + 500, "hung"))]) === "settled", true,
    `a probe that never answers settles within the timeout (${LOCAL_LINK_PROBE_TIMEOUT_MS}ms)`);
  eq(await outcome, null, "a timed-out probe reports unavailable (null), never a guessed state");
  ok(Date.now() - started < LOCAL_LINK_PROBE_TIMEOUT_MS + 500, "timeout fires close to the configured bound");
  resolveNext[0]({ status: "missing", path: "D:\\slow.md", isDir: false, openable: false });
}

// 远程共享路径不因显示/悬停发起网络访问。
{
  __resetLocalLinkProbeForTests();
  calls.length = 0;
  installBridge(immediate("exists"));
  eq(isRemoteLocalPath("\\\\nas\\share\\a.md"), true, "backslash UNC is remote");
  eq(isRemoteLocalPath("//nas/share/a.md"), true, "slash UNC is remote");
  eq(isRemoteLocalPath("D:/local/a.md"), false, "a drive path is not remote");
  eq(await probeLocalLinkTarget("tab-1", { kind: "absolute", path: "\\\\nas\\share\\a.md" }), null, "remote targets are not probed automatically");
  eq(calls.length, 0, "remote targets fire zero IPC");
  eq((await probeLocalLinkTarget("tab-1", { kind: "absolute", path: "\\\\nas\\share\\a.md" }, { force: true }))?.status, "exists",
    "an explicit action may probe a remote target");
}

// 相对路径无标签上下文：不猜目录、不发 IPC，直接报告无根。
{
  __resetLocalLinkProbeForTests();
  calls.length = 0;
  installBridge(immediate("exists"));
  const view = await probeLocalLinkTarget("", { kind: "relative", path: "docs/x.md" });
  eq(view?.status, "no-root", "a relative target without a tab is no-root (never the process cwd)");
  eq(calls.length, 0, "no IPC is spent on a rootless relative target");
}

// 新桥缺失 → 回退旧探针；旧探针的空返回不可区分，必须报告 unknown 而非 missing。
{
  __resetLocalLinkProbeForTests();
  calls.length = 0;
  legacyCalls = 0;
  withNewBridge = false;
  const app: Record<string, unknown> = {
    ResolveOpenablePathForTab: async () => { legacyCalls += 1; return ""; },
  };
  (window as unknown as Record<string, unknown>).go = { main: { App: app } };
  const view = await probeLocalLinkTarget("tab-1", { kind: "relative", path: "docs/ghost.md" });
  eq(legacyCalls, 1, "without the new bridge the legacy probe is used");
  eq(view?.status, "unknown", "a blank legacy result is unknown — never reported as missing");
  // Absolute targets never go through the legacy probe: its blank answer for
  // an absolute path means "not openable", and reading that as a state would
  // mark every absolute link broken on a backend without the new probe.
  const absolute = await probeLocalLinkTarget("tab-1", { kind: "absolute", path: "D:/a.md" });
  eq(legacyCalls, 1, "an absolute target is not sent to the legacy probe");
  eq(absolute, null, "an absolute target without the new probe stays undecided (null)");
  withNewBridge = true;
}

// 探针抛错 / 无桥 → null（纯优化层：自身失败降级为「没有这层」）。
{
  __resetLocalLinkProbeForTests();
  (window as unknown as Record<string, unknown>).go = { main: { App: {
    ResolveLocalLinkTargetForTab: async () => { throw new Error("ipc exploded"); },
    ResolveOpenablePathForTab: async () => { throw new Error("legacy exploded"); },
  } } };
  eq(await probeLocalLinkTarget("tab-1", { kind: "absolute", path: "D:/a.md" }), null, "a throwing probe degrades to null");
  (window as unknown as Record<string, unknown>).go = { main: { App: {} } };
  eq(await probeLocalLinkTarget("tab-1", { kind: "absolute", path: "D:/a.md" }), null, "a missing bridge degrades to null");
  __resetLocalLinkProbeForTests();
}

console.log("\ntl2573 ③ 选区范围 → 唯一链接目标");

function body(html: string): HTMLElement {
  const host = window.document.createElement("div");
  host.className = "msg__body";
  host.innerHTML = html;
  window.document.body.appendChild(host);
  return host;
}
function rangeOf(start: Node, startOffset: number, end: Node, endOffset: number): Range {
  const range = window.document.createRange();
  range.setStart(start, startOffset);
  range.setEnd(end, endOffset);
  return range;
}
const LINK_A = '<a class="md-rich-link--local" data-local-path="D:\\a\\index.html"><span class="md-rich-link__label">主报告</span></a>';
const LINK_B = '<a class="md-rich-link--local" data-local-path="D:\\b\\index.html"><span class="md-rich-link__label">主报告</span></a>';

{
  const host = body(`<p>${LINK_A} 与 ${LINK_B}</p>`);
  const [a, b] = Array.from(host.querySelectorAll("span.md-rich-link__label"));
  eq(uniqueLocalLinkTargetFromRange(rangeOf(a.firstChild!, 0, a.firstChild!, 3)), "D:\\a\\index.html", "whole label of link A → A's target");
  eq(uniqueLocalLinkTargetFromRange(rangeOf(b.firstChild!, 1, b.firstChild!, 3)), "D:\\b\\index.html", "partial label of link B → B's target");
  eq(uniqueLocalLinkTargetFromRange(rangeOf(b.firstChild!, 3, b.firstChild!, 0)), "D:\\b\\index.html", "backward (reversed) selection → same target");
  eq(uniqueLocalLinkTargetFromRange(rangeOf(a.firstChild!, 0, b.firstChild!, 3)), null, "spanning two links → no target is picked");
  eq(uniqueLocalLinkTargetFromRange(rangeOf(a.firstChild!, 0, host.querySelector("p")!.childNodes[1]!, 3)), null, "label + trailing prose → no target");
  eq(uniqueLocalLinkTargetFromRange(rangeOf(host.querySelector("p")!.firstChild!, 0, a.firstChild!, 3)), "D:\\a\\index.html",
    "leading whitespace before the label still maps to A");
  const whole = rangeOf(host.querySelector("p")!, 0, host.querySelector("p")!, host.querySelector("p")!.childNodes.length);
  eq(uniqueLocalLinkTargetFromRange(whole), null, "both links selected → ambiguous, no target");
}
{
  const host = body('<p><a class="md-rich-link--local" data-local-path="D:\\a\\index.html"><span class="md-rich-link__label"><strong>主</strong>报告</span></a></p>');
  const strong = host.querySelector("strong")!;
  const label = host.querySelector("span.md-rich-link__label")!;
  eq(uniqueLocalLinkTargetFromRange(rangeOf(strong.firstChild!, 0, label.lastChild!, 2)), "D:\\a\\index.html", "selection across inner nodes (bold + text) maps to the link");
}
{
  // 标题是 A 路径、实际指向 B：目标取自链接自身，不按标题文字反查。
  const host = body('<p><a class="md-rich-link--local" data-local-path="D:\\real\\B.md"><span class="md-rich-link__label">C:\\fake\\A.md</span></a></p>');
  const label = host.querySelector("span.md-rich-link__label")!;
  eq(uniqueLocalLinkTargetFromRange(rangeOf(label.firstChild!, 0, label.firstChild!, label.textContent!.length)), "D:\\real\\B.md",
    "title says A but the link points to B → B (never looked up by title)");
}
{
  // 非本地链接（网页）与失效链接（无 data-local-path）不提供目标。
  const host = body('<p><a class="md-rich-link--external" href="https://x.y"><span>site</span></a> <a class="md-rich-link--local md-rich-link--invalid"><span class="md-rich-link__label">gone</span></a></p>');
  const [site, gone] = Array.from(host.querySelectorAll("span"));
  eq(uniqueLocalLinkTargetFromRange(rangeOf(site.firstChild!, 0, site.firstChild!, 4)), null, "web link selection yields no local target");
  eq(uniqueLocalLinkTargetFromRange(rangeOf(gone.firstChild!, 0, gone.firstChild!, 4)), null, "a broken link exposes no target");
}

await new Promise((r) => setTimeout(r, 0));
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
dom.window.close();
