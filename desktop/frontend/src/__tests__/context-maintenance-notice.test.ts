import { readFileSync } from "node:fs";
import {
  formatContextMaintenanceNotice,
  isNewMaintenanceOperation,
  rememberMaintenanceOperation,
} from "../lib/contextMaintenanceTypes";
import type { DictKey, Translator } from "../lib/i18n";

function ok(value: unknown, message: string) {
  if (!value) throw new Error(message);
}

const messages: Partial<Record<DictKey, string>> = {
  "context.maintenanceTitle": "上下文短视图",
  "context.maintenanceAppliedSummary": "已生成短视图",
  // tl1648: 文案与 blocked 的实际行为（本代不重试，下一次上下文检查放行）一致。
  "context.maintenanceBlockedSummary": "摘要未形成短视图 · 将在下一次上下文检查时自动重试",
  "context.maintenanceFailedSummary": "摘要未完成 · 将在下一次上下文检查时自动重试",
  "context.maintenanceRefreshFailedSummary": "短视图已保留 · 摘要更新失败，将在下一次上下文检查时自动重试",
  "context.maintenanceTruncatedSummary": "已裁剪上下文视图",
  "context.tokensValue": "{value} tokens",
  "summary.detail": "摘要",
};

const translate: Translator = (key, vars) => {
  const value = messages[key] ?? key;
  return value.replace(/\{(\w+)\}/g, (_, name: string) => String(vars?.[name] ?? `{${name}}`));
};

const applied = formatContextMaintenanceNotice({
  status: "applied",
  action: "summary",
  inputTokens: 120,
  resultTokens: 80,
  savedTokens: 40,
}, translate);
ok(applied === "已生成短视图", `unexpected applied notice: ${applied}`);

const blocked = formatContextMaintenanceNotice({ status: "blocked" }, translate);
ok(blocked === "摘要未形成短视图 · 将在下一次上下文检查时自动重试", `unexpected blocked notice: ${blocked}`);

// Task 633: failed/blocked receipts are generation-scoped same-view fallbacks,
// never a final give-up — the copy must say the flow retries by itself.
// tl1648: the retry happens at the NEXT CONTEXT CHECK, not "later" — the copy
// names the step that actually exists (blocked = no automatic retry this
// generation).
const failed = formatContextMaintenanceNotice({ status: "failed" }, translate);
ok(failed === "摘要未完成 · 将在下一次上下文检查时自动重试", `unexpected failed notice: ${failed}`);

// A failed refresh after an earlier round already installed the fold keeps the
// compaction — the notice must say the short view survived, not that summary
// work stopped.
const failedWithFold = formatContextMaintenanceNotice({
  status: "failed",
  foldInstalled: true,
}, translate);
ok(failedWithFold === "短视图已保留 · 摘要更新失败，将在下一次上下文检查时自动重试", `unexpected fold-kept failed notice: ${failedWithFold}`);

const truncated = formatContextMaintenanceNotice({ status: "applied", action: "truncate" }, translate);
ok(truncated === "已裁剪上下文视图", `unexpected truncated notice: ${truncated}`);

const contextPanelSource = readFileSync(new URL("../components/ContextPanel.tsx", import.meta.url), "utf8");
ok(
  !contextPanelSource.includes('className="context-panel__maintenance"'),
  "ContextPanel must not render the context checkpoint detail block",
);
ok(
  !contextPanelSource.includes('t("context.maintenanceCanonical")')
    && !contextPanelSource.includes('t("context.maintenanceCheckpoint")'),
  "ContextPanel must not expose canonical, model-visible, or checkpoint details",
);
// 668f118ca(任务549 切片2)把主读数改为 projected(实际发送量)并在投影失效
// 时以可见「投影失效中」标注回退 canonical 全量——canonicalTokens/projectedTokens
// 自此是主读数的合法来源(可见、有标注),不再是「隐藏 checkpoint 呈现状态」。
// 本钉收窄为只禁 checkpointState(旧隐藏块的状态机名),并正向钉 549 的可见语义:
// 主读数读 projected、失效标注读 canonical 且走同一人话键。
ok(
  !contextPanelSource.includes("checkpointState"),
  "ContextPanel must not derive hidden checkpoint presentation state",
);
// tl1656 把 canonical 的取数从字面 `context?.maintenance?.canonicalTokens` 重构成
// 先取 maintenanceInfo 再读 `maintenanceInfo?.canonicalTokens`——语义不变，钉按
// 字面 grep 失配（基线 59f4eed299 即红，本件顺手把钉收成语义等价的两种写法）。
// tl1752 单源收口：主读数取数再重构为 resolveContextDisplayMetrics 唯一真相源
// （projectedTokens/canonicalTokens 自解构变量承载，字面链彻底消失）——语义不
// 变，钉再收成语义等价形态（基点 04c78530a8 即红，tl2039 预存红顺手收口；
// 「投影失效中」可见标注键不变）。
ok(
  contextPanelSource.includes("resolveContextDisplayMetrics(context, info)")
    && contextPanelSource.includes('t("context.projectionInvalidTitle"')
    && contextPanelSource.includes("canonicalTokens,"),
  "ContextPanel main readout uses projected tokens and labels projection-invalid state visibly (任务549)",
);
ok(
  !contextPanelSource.includes("snipTrigger") && !contextPanelSource.includes("forceTrigger"),
  "ContextPanel must not present retired multi-threshold triggers as user settings",
);

ok(isNewMaintenanceOperation([], "op-1"), "empty seen list accepts first operationId");
ok(isNewMaintenanceOperation(["op-1"], "op-1") === false, "duplicate operationId is rejected");
ok(isNewMaintenanceOperation(["op-1"], "op-2"), "distinct operationId is accepted");
ok(isNewMaintenanceOperation(["op-1"], ""), "missing operationId is still shown");
const remembered = rememberMaintenanceOperation(["op-1"], "op-2");
ok(remembered.includes("op-1") && remembered.includes("op-2"), "remember keeps prior and new ids");
ok(rememberMaintenanceOperation(["op-1"], "op-1").length === 1, "remember is idempotent for same id");
const many = Array.from({ length: 70 }, (_, i) => `op-${i}`);
const bounded = rememberMaintenanceOperation(many.slice(0, 64), "op-new");
ok(bounded.length === 64 && bounded[bounded.length - 1] === "op-new", "remember bounds to 64 ids");

// Task 633 locale ratchet: all three languages carry the new fold-kept key,
// and the misleading "stopped retrying" final-state wording is gone for good.
const bannedMaintenanceCopy = ["已停重试", "已停重試", "auto-retry stopped"];
for (const locale of ["zh", "zh-TW", "en"] as const) {
  const source = readFileSync(new URL(`../locales/${locale}.ts`, import.meta.url), "utf8");
  ok(
    source.includes('"context.maintenanceRefreshFailedSummary"'),
    `${locale}.ts must define context.maintenanceRefreshFailedSummary (task 633)`,
  );
  for (const banned of bannedMaintenanceCopy) {
    ok(!source.includes(banned), `${locale}.ts must not reintroduce the misleading copy "${banned}"`);
  }
}

const settingsSource = readFileSync(new URL("../components/SettingsPanel.tsx", import.meta.url), "utf8");
ok(
  !settingsSource.includes("settings.coldResumePrune") && !settingsSource.includes("SetColdResumePrune"),
  "SettingsPanel must not expose retired coldResumePrune control",
);

console.log("context-maintenance-notice: ok");
