// Run: node scripts/tsx-test.mjs src/__tests__/tl2440-write-access-approval.test.tsx
// tl2440 写入审批讲清目录、期限和后果 — 验收矩阵（审批半边）：
//   ③ 对照普通子目录 vs 整个主目录：仅整个主目录显示额外风险警告；警告紧邻
//      确认按钮（同容器、先于确认按钮），不在可折叠详情里；缩窄窗口结构不变
//      （警告与确认条同容器=布局随窗口收缩仍相邻）；拒绝选项始终在 DOM。
//   ⑤ 依次仅选择、取消（不确认）、确认四种选项，核对 allow/session/persist：
//      选择阶段零请求；确认后依次 真/假/假、真/真/假、真/真/真、假/假/假；
//      仅第三种写入项目长期权限。
//   ⑥ 键盘与鼠标、长目录：确认前能说出允许哪里（目录全文可查全）、允许多久
//      （期限同时写在选项与确认按钮上）、会执行什么（subject 同屏）。
//   反例钉：期限对调（逐项钉死三元组+确认按钮文案）、主目录风险藏入详情
//   （警告必须出详情、进确认容器）都让对应断言失败。

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { JSDOM } from "jsdom";

import { ApprovalModal } from "../components/ApprovalModal";
import { writeAccessDecisionActions } from "../components/WriteAccessApproval";
import { LocaleProvider } from "../lib/i18n";
import type { Translator } from "../lib/i18n";
import type { WireApproval } from "../lib/types";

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

const here = dirname(fileURLToPath(import.meta.url));
const frontendRoot = resolve(here, "..", "..");

function flushTimers(ms = 0): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id='root'></div></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.Element = dom.window.Element;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.Event = dom.window.Event;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  globalThis.getComputedStyle = dom.window.getComputedStyle.bind(dom.window);
  // React's change-event polyfill probes IE-style attach/detachEvent (same
  // stubs as approval-animation.test.tsx).
  Object.defineProperty(dom.window.HTMLElement.prototype, "attachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(dom.window.HTMLElement.prototype, "detachEvent", { configurable: true, value: () => {} });
  return dom;
}

type Answer = [allow: boolean, session: boolean, persist: boolean];

async function mountWriteAccess(dom: JSDOM, opts: { broad?: boolean; dirs?: string[] }) {
  const answers: Answer[] = [];
  const approval: WireApproval = {
    id: "tl2440-write-access",
    tool: "write_file",
    subject: "write src/config.toml",
    kind: "write_access",
    write_access: {
      directories: opts.dirs ?? ["D:/proj/src"],
      display_directories: opts.dirs ?? ["D:/proj/src"],
      justification: "save the edited config",
      broad_home_access: opts.broad ?? false,
    },
  };
  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <ApprovalModal approval={approval} onAnswer={(...a: unknown[]) => answers.push(a.slice(0, 3) as Answer)} onStop={() => undefined} />
      </LocaleProvider>,
    );
    await flushTimers();
  });
  const options = () => Array.from(document.querySelectorAll("[role='option']")) as HTMLElement[];
  const confirm = () => document.querySelector(".decision-confirm-bar__confirm") as HTMLButtonElement;
  const selectOption = async (index: number) => {
    await act(async () => {
      options()[index]?.click();
      await flushTimers();
    });
  };
  const confirmSelected = async () => {
    await act(async () => {
      confirm().click();
      await flushTimers();
    });
  };
  return {
    dom,
    root,
    answers,
    options,
    confirm,
    confirmText: () => confirm()?.textContent ?? "",
    details: () => document.querySelector(".approval-details"),
    warning: () => document.querySelector(".approval-home-warning"),
    footer: () => document.querySelector(".prompt-shelf__footer"),
    selectOption,
    confirmSelected,
    cleanup: async () => {
      await act(async () => {
        root.unmount();
      });
      dom.window.close();
    },
  };
}

console.log("\ntl2440 write-access approval");

// ── 三语键集合互等（期限上确认按钮的新键三语齐）────────────────────
{
  const locales = ["en.ts", "zh.ts", "zh-TW.ts"].map((name) =>
    readFileSync(resolve(frontendRoot, "src", "locales", name), "utf8"),
  );
  for (const key of [
    "approval.writeAccessConfirmOnce",
    "approval.writeAccessConfirmSession",
    "approval.writeAccessConfirmProject",
    "approval.writeAccessConfirmDeny",
    "approval.writeAccessHomeWarning",
    "approval.writeAccessPending",
  ]) {
    for (const [index, source] of locales.entries()) {
      ok(source.includes(`"${key}"`), `locale[${index}] has ${key}`);
    }
  }
  // 确认键三语文案各自提及期限/保存/拒绝，且四种互不相同（对调即撞车变红）。
  for (const source of locales) {
    const grab = (key: string) =>
      source.split("\n").find((l) => l.includes(`"${key}"`))?.split('": "')[1] ?? "";
    const four = ["approval.writeAccessConfirmOnce", "approval.writeAccessConfirmSession", "approval.writeAccessConfirmProject", "approval.writeAccessConfirmDeny"].map(grab);
    ok(four.every((s) => s.length > 0), "all four confirm labels present");
    ok(new Set(four).size === 4, "four confirm labels are distinct (swap would collide)");
  }
}

// ── writeAccessDecisionActions 单元：四种结果三元组逐项钉死 ──────────
{
  const recorded: Answer[] = [];
  const onAnswer = (...a: unknown[]) => recorded.push(a.slice(0, 3) as Answer);
  const t = ((key: string) => key) as unknown as Translator;
  const actions = writeAccessDecisionActions(t, onAnswer);
  ok(actions.length === 4, "exactly four choices");
  ok(actions.every((a) => a.kind === "submit"), "all four are select-then-confirm submits");
  ok(actions.every((a) => typeof a.confirmLabel === "string" && a.confirmLabel.length > 0), "each choice carries its own confirm label");
  ok(actions[3].tone === "danger", "deny is danger-toned and last");
  for (const [index, expected] of [
    [0, [true, false, false]],
    [1, [true, true, false]],
    [2, [true, true, true]],
    [3, [false, false, false]],
  ] as const) {
    actions[index].run?.();
    const got = recorded[recorded.length - 1];
    ok(
      got[0] === expected[0] && got[1] === expected[1] && got[2] === expected[2],
      `choice ${index + 1} answers allow/session/persist = ${expected.join("/")}`,
    );
  }
  ok(recorded.length === 4, "no extra requests from action wiring");
  // 仅第三种持久化：persist 位只有第三项为真。
  ok(recorded.filter((r) => r[2]).length === 1 && recorded[2][2] === true, "only the third choice persists to project");
}

// ── ③+⑤ 普通子目录：无主目录警告；选择阶段零请求；逐项确认三元组 ──
{
  const h = await mountWriteAccess(installDom(), { dirs: ["D:/proj/src"], broad: false });
  ok(h.warning() === null, "normal subdirectory shows no home warning");
  ok(h.details() !== null, "directories/subject visible on the same screen");
  ok(h.options().length === 4, "four options rendered");
  // 选择阶段：点选项不产生请求。
  await h.selectOption(2);
  await h.selectOption(0);
  ok(h.answers.length === 0, "selection phase sends no request");
  // 默认选中第一项=仅本次，确认按钮带对应期限。
  ok(h.confirmText().includes("this call only"), "confirm label matches option 1 validity (once)");
  for (const [index, expected, labelPart] of [
    [0, [true, false, false], "this call only"],
    [1, [true, true, false], "until this session ends"],
    [2, [true, true, true], "save to project"],
    [3, [false, false, false], "deny"],
  ] as const) {
    const h2 = await mountWriteAccess(installDom(), { dirs: ["D:/proj/src"], broad: false });
    await h2.selectOption(index);
    ok(h2.answers.length === 0, `option ${index + 1}: selection alone sends nothing`);
    ok(h2.confirmText().includes(labelPart), `option ${index + 1}: confirm label carries its validity (${labelPart})`);
    await h2.confirmSelected();
    const got = h2.answers[0];
    ok(
      got && got[0] === expected[0] && got[1] === expected[1] && got[2] === expected[2],
      `option ${index + 1} confirm answers ${expected.join("/")}`,
    );
    ok(h2.answers.length === 1, `option ${index + 1}: exactly one request after confirm`);
    await h2.cleanup();
  }
  await h.cleanup();
}

// ── ③ 整个主目录：额外警告紧邻确认按钮、不在详情层、拒绝不被隐藏 ──
{
  const h = await mountWriteAccess(installDom(), { dirs: ["C:/Users/yinji"], broad: true });
  const warning = h.warning() as HTMLElement;
  const confirmBar = document.querySelector(".decision-confirm-bar") as HTMLElement;
  ok(warning !== null, "home warning shown for whole-home scope");
  ok(warning.textContent?.includes("entire home directory") === true, "warning names the whole-home risk");
  // 不折叠进详情：警告不在 approval-details 里。
  ok(h.details() !== null, "details block still present");
  ok(h.details()!.querySelector(".approval-home-warning") === null, "warning is NOT folded into the collapsible details");
  // 紧邻确认按钮：与确认条同容器，且先于确认条出现。
  ok(warning.parentElement === confirmBar.parentElement, "warning shares the confirm container (adjacent at any width)");
  ok(!!(confirmBar.compareDocumentPosition(warning) & Node.DOCUMENT_POSITION_PRECEDING), "warning sits right before the confirm bar");
  // 拒绝入口一直可见：第四项仍在 DOM 且可用。
  const options = h.options();
  ok(options.length === 4, "all four options still rendered");
  ok(options[3].textContent?.includes("Deny") === true, "deny option visible and last");
  ok((options[3] as HTMLButtonElement).disabled === false, "deny option not disabled");
  // 警告不吞焦点、不挡确认：确认仍可点击并按所选三元组应答。
  await h.selectOption(1);
  await h.confirmSelected();
  const got = h.answers[0];
  ok(got && got[0] === true && got[1] === true && got[2] === false, "confirm still works with warning present (session tuple)");
  await h.cleanup();
}

// ── ⑥ 长目录全文可查全 ─────────────────────────────────────────────
{
  const longDir = "D:/very/deep/path/" + "segment-".repeat(20) + "target-dir-with-a-very-long-name/config";
  const h = await mountWriteAccess(installDom(), { dirs: [longDir, "D:/proj/src"], broad: false });
  const html = document.getElementById("root")!.innerHTML;
  ok(html.includes(longDir), "full long directory path present (nothing truncated)");
  const dirsBlock = h.details()!.textContent ?? "";
  ok(dirsBlock.includes(longDir) && dirsBlock.includes("D:/proj/src"), "both directories readable in details");
  await h.cleanup();
}

// ── 会执行什么：subject 同屏可见（确认前能说出会执行什么）────────────
{
  const h = await mountWriteAccess(installDom(), { dirs: ["D:/proj/src"], broad: false });
  const text = h.details()!.textContent ?? "";
  ok(text.includes("write src/config.toml"), "what will run (subject) visible before confirm");
  ok(text.includes("save the edited config"), "why (justification) visible before confirm");
  await h.cleanup();
}

process.stdout.write(`\ntl2440 write-access: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
