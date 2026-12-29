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

async function openCachePane(page, guard, timeout = 1800) {
  if (await guard() !== true) throw Error("wrong window, version or context");
  const lab = page.locator(".experimental-lab");
  await unique(lab,"lab");
  const rail = lab.locator("nav.experimental-rail");
  const group = rail.getByTestId("lab-group-efficiency");
  const expanded = async () => await group.getAttribute("aria-expanded", {timeout}) === "true";
  await unique(group, "group");
  const state = await group.getAttribute("aria-expanded", {timeout});
  if (!["true","false"].includes(state)) throw Error("unknown group state");
  if (!await expanded()) {
    await objectAction({scope:rail, target:{testId:"lab-group-efficiency"},guard,changed:expanded,timeout});
  }
  const card = rail.getByTestId("lab-entry-contextGovernance");
  const field = lab.locator(".experimental-pane").getByTestId("lab-toggle-cacheTuning");
  const active = async () => await card.count()===1 && await card.getAttribute("aria-current",{timeout})==="true";
  await unique(card,"entry");
  if (!await active()) {
    await objectAction({scope:rail,target:{testId:"lab-entry-contextGovernance"},guard,changed:active,timeout});
  }
  await field.waitFor({state:"visible",timeout});
  await unique(field,"cache tuning");
  if (!await active() || await guard() !== true) throw Error("context changed");
  const cardBody = lab.locator(".experimental-pane .set-coldcache-card").filter({
    has: page.getByTestId("lab-toggle-cacheTuning")
  });
  await unique(cardBody, "cache card");
  const readings = {};
  for (const title of ["驻留会话状态上限","正文缓存上限","渲染缓存上限"]) {
    const row = cardBody.locator(".settings-field").filter({
      has: page.locator(".settings-field__label").filter({hasText:title})
    });
    await unique(row, title);
    const number = row.getByRole("spinbutton");
    await unique(number, title+" number");
    const value = await number.inputValue({timeout});
    if (!value || !Number.isFinite(Number(value))) throw Error("missing value "+title);
    if (title !== "驻留会话状态上限") {
      const slider=row.getByRole("slider");
      await unique(slider,title+" slider");
      if (await slider.inputValue({timeout})!==value) throw Error("controls disagree "+title);
    }
    readings[title]=value;
  }
  if (await guard() !== true || !await active()) throw Error("context changed");
  return Object.freeze({level:"UI readings only",readings:Object.freeze(readings)});
}
module.exports = {objectAction,openCachePane};
