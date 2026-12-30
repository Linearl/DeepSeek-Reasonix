// tl2585: check the actual token choices even in themes where two colors coincide.
// bench/run-status-contrast.mjs checks the cascade, inheritance and composited colors.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const css = readFileSync(new URL("../styles.css", import.meta.url), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
const rules = new Map<string, Map<string, string>>();
for (const [, selectors, body] of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
  for (const selector of selectors.split(",").map((s) => s.trim())) {
    const declarations = rules.get(selector) ?? new Map<string, string>();
    for (const [, property, value] of body.matchAll(/(?:^|;)\s*([\w-]+)\s*:\s*([^;]+)/g)) {
      declarations.set(property, value.trim());
    }
    rules.set(selector, declarations);
  }
}
function check(selector: string, expected: string, property = "color") {
  assert.equal(rules.get(selector)?.get(property), expected, selector + " " + property);
}

check(".composer-run-strip", "var(--fg)");
assert.equal(rules.get(".composer-run-strip__text")?.has("color"), false, "status text inherits the strip's state");
check(".composer-run-strip__dot", "var(--accent)", "background");
assert.match(rules.get(".composer-run-strip__dot")?.get("animation") ?? "", /^pulse\b/);
check(".composer-run-strip--waiting .composer-run-strip__dot", "none", "animation");
check(".composer-run-strip--waiting .composer-run-strip__dot", "color-mix(in srgb, var(--warn) 74%, var(--fg))", "background");
check(".composer-run-strip__more:focus-visible", "var(--focus-ring)", "box-shadow");
// The App hides Composer under Ask/approval. Recovery is a separate visible
// wait, painted on a warning-tinted panel rather than on the composer card.
check(".recovery-wait-banner", "color-mix(in srgb, var(--warn) 10%, var(--bg-elev))", "background");
for (const label of ["title", "countdown"]) {
  check(".recovery-wait-banner__" + label, "color-mix(in srgb, var(--warn) 50%, var(--fg))");
}
check(".recovery-wait-banner__stop:not(:disabled):focus-visible", "var(--err)");
for (const selector of [".composer-run-strip--waiting", ".composer-run-strip[data-warning]",
  ".composer-guidance-item__unconfirmed", ".tool__unverified-badge"]) {
  assert.match(rules.get(selector)?.get("color") ?? "", /^color-mix\(in srgb, var\(--warn\) \d+%, var\(--fg\)\)$/, selector);
}
for (const selector of [".reasoning__head", ".reasoning__meta", ".turn-collapse__reasoning-head", ".turn-collapse__live-status",
  ".reasoning-summary", ".tool__head", ".composer-run-strip__metrics", ".composer-run-strip__tally"]) {
  check(selector, "var(--fg-dim)");
}
check(".tool__head[data-running] .tool__duration", "var(--fg-dim)");
check(".reasoning__head[data-running] .reasoning__meta", "var(--fg-dim)");
for (const selector of [".tool__head", ".reasoning__head", ".turn-collapse__reasoning-head"]) {
  const active = rules.get(selector + "[data-running]");
  assert.equal(active?.get("color"), "transparent", selector + " keeps the moving text highlight");
  assert.equal(active?.get("background-clip"), "text", selector);
  assert.match(active?.get("animation") ?? "", /^shimmer-sweep\b/, selector);
  const stops = (active?.get("background") ?? "").match(/var\(--[\w-]+\)/g);
  assert.deepEqual(stops, ["var(--fg-dim)", "var(--fg-dim)", "var(--fg)", "var(--fg)", "var(--fg-dim)", "var(--fg-dim)"],
    selector + " every running gradient stop must remain readable");
}
check(".tool__status-icon--ok", "var(--ok)");
check(".tool__status-icon--err", "var(--err)");
check(".tool__status-icon--stopped", "var(--fg-faint)");
check(".composer__btn--stop-stopping", "var(--warn)");
check(".composer__btn--stop-force", "var(--err)", "--stop-tier-color");
check(".process-card__status--failed", "var(--err)");
const composer = readFileSync(new URL("../components/Composer.tsx", import.meta.url), "utf8");
assert.match(composer, /className="composer-guidance-item__unconfirmed">\{t\("runtime\.unconfirmed"\)\}/);
console.log("tl2585 run status color contracts passed");
