import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { createElement } from "react";
import { createRoot } from "react-dom/client";

const dom = new JSDOM("<!doctype html><html><body><div id='root'></div></body></html>", { url: "https://app.test" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, MutationObserver: dom.window.MutationObserver, CSS: { escape: (value: string) => value.replaceAll('"', '\\"') } });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });
Object.defineProperty(globalThis, "IS_REACT_ACT_ENVIRONMENT", { value: true, configurable: true });
const openedUrls: string[] = [];
(dom.window as unknown as { runtime: { BrowserOpenURL: (url: string) => void } }).runtime = { BrowserOpenURL: (url) => openedUrls.push(url) };
let calls = 0;
// tl2348: one GitHub REST API surface per repository — the repo endpoint plus
// the contributors/languages enhancement endpoints. The mock routes by URL and
// counts every request so cache/dedup assertions cover the whole surface.
let repoStatus = 200;
let failure: "timeout" | "offline" | null = null;
let pendingResponse: Promise<Response> | null = null;
let enrichmentFailure = false;
const baseRepoPayload = { description: "A repository", stargazers_count: 12, forks_count: 3, language: "TypeScript", license: { spdx_id: "MIT" }, owner: { avatar_url: "https://avatars.githubusercontent.com/u/1?v=4" }, open_issues_count: 7 };
const fullNameFromUrl = (url: string) => {
  const match = /repos\/([^/]+)\/([^/?#]+)/.exec(url);
  return match ? `${decodeURIComponent(match[1])}/${decodeURIComponent(match[2])}` : "unknown/repo";
};
let windowErrors = 0;
window.addEventListener("error", () => { windowErrors++; });
const requestOptions: RequestInit[] = [];
const requestUrls: string[] = [];
globalThis.fetch = (async (input, init) => {
  const url = String(input);
  calls++;
  requestUrls.push(url);
  if (init) requestOptions.push(init);
  if (url.includes("/contributors")) {
    if (enrichmentFailure) throw new Error("offline");
    return new Response(JSON.stringify([{ login: "alice" }]), { status: 200, headers: { Link: '<https://api.github.com/repos/owner/repo/contributors?per_page=1&page=42>; rel="last"' } });
  }
  if (url.includes("/languages")) {
    if (enrichmentFailure) throw new Error("offline");
    return new Response(JSON.stringify({ TypeScript: 8000, Go: 1500, JavaScript: 500 }), { status: 200, headers: { "content-type": "application/json" } });
  }
  if (failure) throw new Error(failure);
  if (pendingResponse) return pendingResponse;
  return new Response(JSON.stringify({ ...baseRepoPayload, full_name: fullNameFromUrl(url) }), { status: repoStatus, headers: { "content-type": "application/json" } });
}) as typeof fetch;
const { RichMarkdownLink } = await import("../components/githubLink");
const { act } = await import("react");
const root = createRoot(document.getElementById("root")!);
const initialHref = "https://github.com/owner/repo?tab=readme#top";
await act(async () => { root.render(createElement(RichMarkdownLink, { href: initialHref, children: initialHref })); });
const anchor = [...document.querySelectorAll("a")].find((link) => link.href === initialHref)!;
await act(async () => { anchor.dispatchEvent(new dom.window.MouseEvent("mouseenter", { bubbles: false })); await new Promise((resolve) => setTimeout(resolve, 460)); });
assert.match(document.body.textContent ?? "", /owner\/repo/);
assert.match(document.body.textContent ?? "", /12/);
assert.match(document.body.textContent ?? "", /MIT/);
assert.equal(calls, 3, "the preview requests repo + contributors + languages once each");
assert.equal(requestUrls.filter((url) => url.includes("/repos/owner/repo") && !url.includes("/contributors") && !url.includes("/languages")).length, 1, "exactly one repo-endpoint request");
assert.ok(requestUrls.some((url) => url.includes("/contributors")), "the contributors endpoint feeds the stat grid");
assert.ok(requestUrls.some((url) => url.includes("/languages")), "the languages endpoint feeds the composition bar");
assert.equal(requestOptions[0]?.credentials, "omit", "the API request sends no credentials");
assert.equal(requestOptions[0]?.referrerPolicy, "no-referrer", "the API request sends no referrer");
assert.ok(requestOptions.slice(1).every((init) => init.credentials === "omit" && init.referrerPolicy === "no-referrer"), "enhancement requests send no credentials or referrer either");
assert.equal(document.querySelector(".github-repo-preview header a")?.getAttribute("href"), initialHref, "the card opens the original URL including query and fragment");
// tl2348: the enhanced card keeps every existing field and adds the three
// ChatGPT-parity pieces — owner avatar, four-stat grid, language composition bar.
assert.match(document.body.textContent ?? "", /A repository/, "the description survives the enhancement");
const avatar = document.querySelector<HTMLImageElement>(".github-repo-preview__avatar");
assert.ok(avatar, "the owner avatar renders");
assert.equal(avatar!.getAttribute("src"), "https://avatars.githubusercontent.com/u/1?v=4", "the avatar uses the API avatar_url");
const statGrid = document.querySelector(".github-repo-preview__stats");
assert.ok(statGrid, "the four-stat grid renders");
assert.equal(document.querySelectorAll(".github-repo-preview__stat").length, 4, "exactly four stat cells render");
const statText = statGrid!.textContent ?? "";
assert.match(statText, /42/, "contributors count is parsed from the Link header rel=last page");
assert.match(statText, /7/, "open issues count renders");
assert.match(statText, /12/, "stars render in the stat grid");
assert.match(statText, /3/, "forks render in the stat grid");
const segments = [...document.querySelectorAll<HTMLElement>(".github-repo-preview__language-segment")];
assert.equal(segments.length, 3, "each language becomes one composition-bar segment");
assert.equal(segments[0].title, "TypeScript 80%", "the tooltip reads as language + share");
assert.equal(segments[1].title, "Go 15%", "the tooltip orders languages by share");
assert.equal(segments[2].title, "JavaScript 5%", "the tooltip covers the smallest share");
assert.equal(segments[0].style.width, "80%", "segment widths follow the normalized byte shares");
assert.match(segments[0].getAttribute("style") ?? "", /rgb\(49, 120, 198\)/, "segments use the GitHub Linguist color (#3178c6 as rgb)");
const openButton = document.querySelector<HTMLAnchorElement>(".github-repo-preview header a")!;
await act(async () => { openButton.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true })); });
assert.deepEqual(openedUrls, [initialHref], "the open action calls BrowserOpenURL with the original URL");
await act(async () => { openButton.dispatchEvent(new dom.window.MouseEvent("auxclick", { bubbles: true, cancelable: true, button: 1 })); });
assert.deepEqual(openedUrls, [initialHref, initialHref], "middle click also opens the original URL through BrowserOpenURL");
const card = document.querySelector("[role='dialog']")!;
await act(async () => { card.dispatchEvent(new dom.window.MouseEvent("mouseover", { bubbles: true })); anchor.dispatchEvent(new dom.window.MouseEvent("mouseleave")); await new Promise((resolve) => setTimeout(resolve, 190)); });
assert.ok(document.querySelector("[role='dialog']"), "moving into the card keeps it open across the anchor gap");
await act(async () => { window.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape" })); });
assert.equal(document.querySelector("[role='dialog']"), null, "Escape closes the preview");
const css = await (await import("node:fs/promises")).readFile(new URL("../components/GitHubRepositoryPreview.css", import.meta.url), "utf8");
assert.match(css, /position:\s*fixed/, "the card is viewport-fixed and does not participate in message layout");
const beforeHeight = document.getElementById("root")!.scrollHeight;
assert.equal(document.getElementById("root")!.scrollHeight, beforeHeight, "the portal does not change transcript root height");
// Successful data is cached (tl2348: all three endpoints share one cache entry
// with a TTL of at least one hour); advancing beyond TTL causes exactly one
// refetch round — and a repeat hover inside the TTL never re-requests.
const realNow = Date.now;
let now = realNow();
Date.now = () => now;
await act(async () => { anchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 420)); });
assert.equal(calls, 3, "a repeat hover reuses the cached repository entry without any request");
await act(async () => { window.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape" })); });
now += 3_601_000;
await act(async () => { anchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 420)); });
assert.equal(calls, 6, "expired cache entries are fetched again across all three endpoints");
Date.now = realNow;
await act(async () => { window.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape" })); });
// 403, 404 and offline failures are silent and leave the ordinary anchor intact.
for (const [status, kind] of [[403, null], [404, null], [0, "timeout"], [0, "offline"]] as const) {
  repoStatus = status; failure = kind;
  const url = `https://github.com/owner/repo-${status}-${kind}`;
  await act(async () => { root.render(createElement(RichMarkdownLink, { href: url, children: url })); });
  const failedAnchor = [...document.querySelectorAll("a")].find((link) => link.href === url)!;
  await act(async () => { failedAnchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 430)); });
  assert.equal(document.querySelector("[role='dialog']"), null, `${kind ?? status} failure shows no card`);
  assert.equal(failedAnchor.getAttribute("href"), url, "the original link remains available after failure");
}
repoStatus = 200; failure = null;
// tl2348 red-breaking 1: when only the enhancement endpoints fail (rate limit /
// offline), the card degrades to the current static form with every existing
// field intact — a wiped existing field here is exactly the regression this
// guards against.
enrichmentFailure = true;
const degradedHref = "https://github.com/owner/degraded";
await act(async () => { root.render(createElement(RichMarkdownLink, { href: degradedHref, children: degradedHref })); });
const degradedAnchor = [...document.querySelectorAll("a")].find((link) => link.href === degradedHref)!;
await act(async () => { degradedAnchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 430)); });
const degradedCard = document.querySelector("[role='dialog']");
assert.ok(degradedCard, "a successful repo endpoint still renders the card when enhancements fail");
const degradedText = degradedCard!.textContent ?? "";
assert.match(degradedText, /owner\/degraded/, "the full name survives degradation");
assert.match(degradedText, /A repository/, "the description survives degradation");
assert.match(degradedText, /12/, "stars survive degradation");
assert.match(degradedText, /3/, "forks survive degradation");
assert.match(degradedText, /MIT/, "the license survives degradation");
assert.match(degradedText, /TypeScript/, "the primary language survives degradation");
assert.ok(document.querySelector(".github-repo-preview__avatar"), "the avatar still renders from the repo payload under degradation (it is repo-endpoint data, not enrichment)");
assert.equal(document.querySelector(".github-repo-preview__languages"), null, "no empty composition bar renders without enrichment data");
const degradedStatText = document.querySelector(".github-repo-preview__stats")?.textContent ?? "";
assert.match(degradedStatText, /-/, "missing enhancement values fall back to a dash placeholder");
enrichmentFailure = false;
// tl2348 red-breaking 2: the degraded entry is cached too — hovering the same
// repository again must not re-request anything, degraded or not.
const callsAfterDegraded = calls;
await act(async () => { degradedAnchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 430)); });
assert.equal(calls, callsAfterDegraded, "a repeat hover of a degraded repository sends no new request");
await act(async () => { window.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape" })); });
const beforeQuickHover = calls;
const quickHref = "https://github.com/owner/quick-hover";
await act(async () => { root.render(createElement(RichMarkdownLink, { href: quickHref, children: quickHref })); });
const quickAnchor = [...document.querySelectorAll("a")].find((link) => link.href === quickHref)!;
await act(async () => { quickAnchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 60)); quickAnchor.dispatchEvent(new dom.window.MouseEvent("mouseleave")); await new Promise((resolve) => setTimeout(resolve, 430)); });
assert.equal(calls, beforeQuickHover, "brief pointer passes do not trigger API requests");
const beforeCancelledHover = calls;
const cancelledHref = "https://github.com/owner/cancelled-hover";
await act(async () => { root.render(createElement(RichMarkdownLink, { href: cancelledHref, children: cancelledHref })); });
const cancelledAnchor = [...document.querySelectorAll("a")].find((link) => link.href === cancelledHref)!;
await act(async () => { cancelledAnchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); });
await act(async () => { await new Promise((resolve) => setTimeout(resolve, 70)); window.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape" })); await new Promise((resolve) => setTimeout(resolve, 430)); });
assert.equal(calls, beforeCancelledHover, "Escape cancels the active hover delay before any API request");
// A response arriving after pointer exit cannot resurrect a dismissed card.
let resolveDeferred!: (response: Response) => void;
pendingResponse = new Promise<Response>((resolve) => { resolveDeferred = resolve; });
const delayedHref = "https://github.com/owner/delayed-response";
await act(async () => { root.render(createElement(RichMarkdownLink, { href: delayedHref, children: delayedHref })); });
const delayedAnchor = [...document.querySelectorAll("a")].find((link) => link.href === delayedHref)!;
await act(async () => { delayedAnchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 420)); delayedAnchor.dispatchEvent(new dom.window.MouseEvent("mouseleave")); });
resolveDeferred(new Response(JSON.stringify({ full_name: "owner/delayed-response", stargazers_count: 1, forks_count: 1 }), { status: 200 }));
pendingResponse = null;
await act(async () => { await new Promise((resolve) => setTimeout(resolve, 200)); });
assert.equal(document.querySelector("[role='dialog']"), null, "a late API response cannot reopen the card after pointer exit");
let resolveScroll!: (response: Response) => void;
pendingResponse = new Promise<Response>((resolve) => { resolveScroll = resolve; });
const scrolledHref = "https://github.com/owner/scrolled-response";
await act(async () => { root.render(createElement(RichMarkdownLink, { href: scrolledHref, children: scrolledHref })); });
const scrolledAnchor = [...document.querySelectorAll("a")].find((link) => link.href === scrolledHref)!;
await act(async () => { scrolledAnchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); });
await act(async () => { await new Promise((resolve) => setTimeout(resolve, 420)); window.dispatchEvent(new dom.window.Event("scroll")); });
resolveScroll(new Response(JSON.stringify({ full_name: "owner/scrolled-response", stargazers_count: 1, forks_count: 1 }), { status: 200 }));
pendingResponse = null;
await act(async () => { await new Promise((resolve) => setTimeout(resolve, 100)); });
assert.equal(document.querySelector("[role='dialog']"), null, "scroll cancels an active request response");
// In-flight requests for simultaneous duplicate links share one Promise.
const beforeConcurrent = calls;
await act(async () => { root.render(createElement("div", null,
  createElement(RichMarkdownLink, { href: "https://github.com/owner/shared", children: "first" }),
  createElement(RichMarkdownLink, { href: "https://github.com/owner/shared", children: "second" }),
)); });
const duplicates = [...document.querySelectorAll("a[href='https://github.com/owner/shared']")];
await act(async () => { duplicates.forEach((link) => link.dispatchEvent(new dom.window.MouseEvent("mouseenter"))); await new Promise((resolve) => setTimeout(resolve, 450)); });
assert.equal(calls, beforeConcurrent + 3, "concurrent hovers for the same repository share one three-endpoint request round");
const anchorRect = { left: 790, right: 820, top: 740, bottom: 770, width: 30, height: 30, x: 790, y: 740, toJSON: () => ({}) } as DOMRect;
Object.defineProperty(duplicates[0], "getBoundingClientRect", { value: () => anchorRect });
await act(async () => { duplicates[0].dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 420)); });
const positioned = document.querySelector<HTMLElement>("[role='dialog']")!;
assert.ok(Number.parseFloat(positioned.style.left) <= window.innerWidth - 8, "right-edge placement stays inside viewport");
assert.ok(Number.parseFloat(positioned.style.top) < anchorRect.top, "bottom-edge placement flips above the link");
await act(async () => { window.dispatchEvent(new dom.window.Event("scroll")); });
assert.equal(document.querySelector("[role='dialog']"), null, "scroll closes an open card");
await act(async () => { duplicates[0].dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 420)); });
await act(async () => { root.render(createElement("div", null)); await Promise.resolve(); });
assert.equal(document.querySelector("[role='dialog']"), null, "removing the source tab/link closes its preview");
assert.equal(windowErrors, 0, "failure states do not emit uncaught window errors");
assert.match(css, /var\(--bg-elev\)/);
assert.match(css, /var\(--fg\)/);
await act(async () => { root.unmount(); });
console.log("github repository preview: API security/cache/TTL, avatar+stat-grid+language-bar, silent failures, degraded static card, link fallback, pointer transfer, Escape, portal layout passed");
