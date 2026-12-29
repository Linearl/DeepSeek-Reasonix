"use strict";
// Helpers for a trusted Playwright Page already bound to an authorized instance.
// No discovery, transport connection, generic eval, force-click, or coordinate fallback.
async function unique(locator, subject) {
  const count = await locator.count();
  if (count !== 1) throw Error(subject + " matched " + count);
  if (!(await locator.isVisible())) throw Error(subject + " hidden");
}
function byObject(scope, spec) {
  if (spec.testId && !spec.role && !spec.name && typeof spec.testId === "string")
    return scope.getByTestId(spec.testId);
  if (!spec.testId && spec.role && typeof spec.name === "string" && spec.name.trim())
    return scope.getByRole(spec.role, {name: spec.name, exact: true});
  throw Error("expected a test id or exact role/name");
}
async function objectAction({scope, target, guard, changed, action = "click", timeout = 1800}) {
  if (!["click", "right", "hover"].includes(action) || typeof guard !== "function" ||
      typeof changed !== "function" || !Number.isFinite(timeout) || timeout < 100 || timeout > 10000)
    throw Error("invalid operation");
  const check = async () => {
    if (await guard() !== true) throw Error("wrong window, version or context");
    await unique(scope, "scope");
    if (await changed() !== false) throw Error("initial state already changed or ambiguous");
  };
  await check();
  const locator = byObject(scope, target);
  await unique(locator, "target");
  if (!(await locator.isEnabled())) throw Error("target disabled");
  const handle = await locator.elementHandle({timeout});
  const method = action === "hover" ? "hover" : "click";
  const opts = action === "right" ? {button:"right", timeout} : {timeout};
  let attempted = false;
  try {
    await handle[method]({...opts, trial:true});
    await check();
    await unique(locator, "target");
    const same = await locator.evaluate((node, prior) => node === prior, handle, {timeout});
    if (!same) throw Error("target changed");
    attempted = true;
    await handle[method](opts);
    const until = Date.now() + timeout;
    do {
      if (await guard() !== true) throw Error("context changed after action");
      if (await changed() === true) return {observed:true, action};
      await new Promise(resolve=>setTimeout(resolve,40));
    } while (Date.now() < until);
    throw Error("postcondition missing");
  } catch (err) {
    const detail = String(err.message).split("\n")[0];
    throw Error((attempted ? "verify side effects before retry: " : "blocked: ") + detail);
  } finally {
    await handle.dispose();
  }
}

// A native switch can have no aria-checked at all. The HTML checked attribute
// is its default, not its live value. Never coerce an unknown value to false.
async function readChecked(control, timeout = 1800) {
  await unique(control, "switch");
  const {checked, aria, mixed} = await control.evaluate(el => ({
    checked: el.matches('input[type="checkbox"]') ? el.checked : null,
    aria: el.getAttribute("aria-checked"),
    mixed: el.indeterminate === true
  }), undefined, {timeout});
  if (mixed || (aria !== null && !["true","false"].includes(aria)) ||
      (checked === null && aria === null)) throw Error("unknown switch state");
  if (checked !== null && aria !== null && String(checked) !== aria)
    throw Error("switch states disagree");
  return {checked, aria, value: checked ?? (aria === "true")};
}

async function cacheEnabled(field, timeout) {
  const choices = field.locator(".set-seg button");
  if (await choices.count() !== 2) throw Error("expected two cache choices");
  const pressed = [];
  for (const name of ["关","开"]) {
    const button = field.locator(".set-seg").getByRole("button",{name,exact:true});
    await unique(button, "cache choice "+name);
    pressed.push(await button.getAttribute("aria-pressed",{timeout}));
  }
  if (!["true,false","false,true"].includes(pressed.join(","))) throw Error("ambiguous cache switch");
  return pressed[1] === "true";
}

async function openCachePane(page, authorized, timeout = 1800) {
  // ExperimentalLabSection.tsx @ 5d1739d8d7:859-992. Validate BOTH siblings
  // before any action, including when the selected pane is already open.
  const layout = page.locator(".experimental-layout");
  const lab = layout.locator(":scope > .experimental-lab");
  const pane = layout.locator(":scope > .experimental-pane");
  const rail = lab.locator("nav.experimental-rail");
  const guard = async () => {
    if (await authorized() !== true) return false;
    await unique(layout,"layout");
    await unique(lab,"lab");
    await unique(pane,"pane");
    await unique(rail,"rail");
    return true;
  };
  if (await guard() !== true) throw Error("wrong window, version or context");
  const group = rail.getByTestId("lab-group-efficiency");
  const expanded = async () => await group.getAttribute("aria-expanded", {timeout}) === "true";
  await unique(group, "group");
  const state = await group.getAttribute("aria-expanded", {timeout});
  if (!["true","false"].includes(state)) throw Error("unknown group state");
  if (!await expanded()) {
    await objectAction({scope:rail, target:{testId:"lab-group-efficiency"},guard,changed:expanded,timeout});
  }
  const card = rail.getByTestId("lab-entry-contextGovernance");
  const field = pane.getByTestId("lab-toggle-cacheTuning");
  const active = async () => await card.count()===1 && await card.getAttribute("aria-current",{timeout})==="true"
    && await rail.locator('[data-testid^="lab-entry-"][aria-current="true"]').count()===1;
  if (await guard() !== true) throw Error("context changed");
  await unique(card,"entry");
  if (!await active()) {
    if (await field.count() || await card.getAttribute("aria-current",{timeout}) === "true")
      throw Error("stale or ambiguous cache selection");
    await objectAction({scope:rail,target:{testId:"lab-entry-contextGovernance"},guard,changed:active,timeout});
  }
  await field.waitFor({state:"visible",timeout});
  await unique(field,"cache tuning");
  if (!await active() || await guard() !== true) throw Error("context changed");
  const cardBody = pane.locator(".set-coldcache-card").filter({
    has: page.getByTestId("lab-toggle-cacheTuning")
  });
  await unique(cardBody, "cache card");
  const enabled = await cacheEnabled(field, timeout);
  const hint = cardBody.locator(":scope > p.settings-field__hint-line");
  if (!enabled) await unique(hint, "inactive status");
  else if (await hint.count()) throw Error("unexpected inactive status");
  const inactiveHint = enabled ? null : (await hint.innerText({timeout})).trim();
  if (!enabled && !inactiveHint) throw Error("empty inactive status");
  const readings = {}, statuses = {}, sliders = {};
  for (const title of ["驻留会话状态上限","正文缓存上限","渲染缓存上限"]) {
    const row = cardBody.locator(".settings-field").filter({
      has: page.locator(".settings-field__label").filter({hasText:new RegExp("^"+title)})
    });
    await unique(row, title);
    const label = row.locator(".settings-field__label");
    await unique(label,title+" label");
    const badge = label.locator('.tuning-status-badge[role="status"]');
    await unique(badge,title+" status");
    statuses[title] = (await badge.textContent({timeout})).trim();
    if (!statuses[title] || (await label.textContent({timeout})).trim() !== title + statuses[title])
      throw Error("unexpected label or status "+title);
    const number = row.getByRole("spinbutton");
    await unique(number, title+" number");
    const value = await number.inputValue({timeout});
    if (!value || !Number.isFinite(Number(value))) throw Error("missing value "+title);
    if (title !== "驻留会话状态上限") {
      const slider=row.getByRole("slider");
      await unique(slider,title+" slider");
      sliders[title] = await slider.inputValue({timeout});
      if (sliders[title]!==value) throw Error("controls disagree "+title);
    }
    readings[title]=value;
  }
  await unique(field,"cache tuning");
  if (await guard() !== true || !await expanded() || !await active() ||
      enabled !== await cacheEnabled(field, timeout)) throw Error("context changed");
  return Object.freeze({level:"UI readings only",readings:Object.freeze(readings),
    statuses:Object.freeze(statuses),sliders:Object.freeze(sliders),enabled,inactiveHint});
}
module.exports = {objectAction,openCachePane,readChecked};
