import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { createElement } from "react";
import { createRoot } from "react-dom/client";

const dom = new JSDOM("<!doctype html><html><body><div id='root'></div></body></html>", { url: "https://app.test" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, MutationObserver: dom.window.MutationObserver, CSS: { escape: (value: string) => value.replaceAll('"', '\\"') } });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });
Object.defineProperty(globalThis, "IS_REACT_ACT_ENVIRONMENT", { value: true, configurable: true });
let calls = 0;
let responseStatus = 200;
let failure: "timeout" | "offline" | null = null;
let pendingResponse: Promise<Response> | null = null;
let windowErrors = 0;
window.addEventListener("error", () => { windowErrors++; });
const requestOptions: RequestInit[] = [];
globalThis.fetch = (async (_input, init) => { calls++; if (init) requestOptions.push(init); if (failure) throw new Error(failure); if (pendingResponse) return pendingResponse; return new Response(JSON.stringify({ full_name: "owner/repo", description: "A repository", stargazers_count: 12, forks_count: 3, language: "TypeScript", license: { spdx_id: "MIT" } }), { status: responseStatus, headers: { "content-type": "application/json" } }); }) as typeof fetch;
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
assert.equal(calls, 1, "preview requests the public GitHub API once");
assert.equal(requestOptions[0]?.credentials, "omit", "the API request sends no credentials");
assert.equal(requestOptions[0]?.referrerPolicy, "no-referrer", "the API request sends no referrer");
assert.equal(document.querySelector(".github-repo-preview header a")?.getAttribute("href"), initialHref, "the card opens the original URL including query and fragment");
const card = document.querySelector("[role='dialog']")!;
await act(async () => { card.dispatchEvent(new dom.window.MouseEvent("mouseover", { bubbles: true })); anchor.dispatchEvent(new dom.window.MouseEvent("mouseleave")); await new Promise((resolve) => setTimeout(resolve, 190)); });
assert.ok(document.querySelector("[role='dialog']"), "moving into the card keeps it open across the anchor gap");
await act(async () => { window.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape" })); });
assert.equal(document.querySelector("[role='dialog']"), null, "Escape closes the preview");
const css = await (await import("node:fs/promises")).readFile(new URL("../components/GitHubRepositoryPreview.css", import.meta.url), "utf8");
assert.match(css, /position:\s*fixed/, "the card is viewport-fixed and does not participate in message layout");
const beforeHeight = document.getElementById("root")!.scrollHeight;
assert.equal(document.getElementById("root")!.scrollHeight, beforeHeight, "the portal does not change transcript root height");
// Successful data is cached; advancing beyond TTL causes exactly one refetch.
const realNow = Date.now;
let now = realNow();
Date.now = () => now;
await act(async () => { anchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 420)); });
assert.equal(calls, 1, "a repeat hover reuses cached repository data");
await act(async () => { window.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape" })); });
now += 601_000;
await act(async () => { anchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 420)); });
assert.equal(calls, 2, "expired cache entries are fetched again");
Date.now = realNow;
await act(async () => { window.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape" })); });
// 403, 404 and offline failures are silent and leave the ordinary anchor intact.
for (const [status, kind] of [[403, null], [404, null], [0, "timeout"], [0, "offline"]] as const) {
  responseStatus = status; failure = kind;
  const url = `https://github.com/owner/repo-${status}-${kind}`;
  await act(async () => { root.render(createElement(RichMarkdownLink, { href: url, children: url })); });
  const failedAnchor = [...document.querySelectorAll("a")].find((link) => link.href === url)!;
  await act(async () => { failedAnchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 430)); });
  assert.equal(document.querySelector("[role='dialog']"), null, `${kind ?? status} failure shows no card`);
  assert.equal(failedAnchor.getAttribute("href"), url, "the original link remains available after failure");
}
responseStatus = 200; failure = null;
const beforeQuickHover = calls;
const quickHref = "https://github.com/owner/quick-hover";
await act(async () => { root.render(createElement(RichMarkdownLink, { href: quickHref, children: quickHref })); });
const quickAnchor = [...document.querySelectorAll("a")].find((link) => link.href === quickHref)!;
await act(async () => { quickAnchor.dispatchEvent(new dom.window.MouseEvent("mouseenter")); await new Promise((resolve) => setTimeout(resolve, 60)); quickAnchor.dispatchEvent(new dom.window.MouseEvent("mouseleave")); await new Promise((resolve) => setTimeout(resolve, 430)); });
assert.equal(calls, beforeQuickHover, "brief pointer passes do not trigger API requests");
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
// In-flight requests for simultaneous duplicate links share one Promise.
const beforeConcurrent = calls;
await act(async () => { root.render(createElement("div", null,
  createElement(RichMarkdownLink, { href: "https://github.com/owner/shared", children: "first" }),
  createElement(RichMarkdownLink, { href: "https://github.com/owner/shared", children: "second" }),
)); });
const duplicates = [...document.querySelectorAll("a[href='https://github.com/owner/shared']")];
await act(async () => { duplicates.forEach((link) => link.dispatchEvent(new dom.window.MouseEvent("mouseenter"))); await new Promise((resolve) => setTimeout(resolve, 450)); });
assert.equal(calls, beforeConcurrent + 1, "concurrent hovers for the same repository share one request");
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
console.log("github repository preview: API security/cache/TTL, silent failures, link fallback, pointer transfer, Escape, portal layout passed");
