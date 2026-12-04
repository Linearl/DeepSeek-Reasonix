import { formatPreRepairMergePreview } from "../lib/preRepairMergeScan";
import { zh } from "../locales/zh";
import { en } from "../locales/en";
import { zhTW } from "../locales/zh-TW";
import type { Translator } from "../lib/i18n";
import type { PreRepairMergeCheckView } from "../lib/bridge";

// tl2004 验收②前端面：合并确认弹窗的扫描读数（并入消息数与衔接点）。
// 破坏即红：locale 缺键 / 分支文案错位 / 非 mergeable 出预览，任一回归即红。

const zhTable = zh as unknown as Record<string, string>;

// t 的签名与真 Translator 同形（DictKey 受限键集）——formatPreRepairMergePreview
// 直接收它，键位打错会在 zhTable lookup 处抛错。
const t: Translator = (key, vars) => {
  const raw = zhTable[key];
  if (raw === undefined) throw new Error(`missing locale key: ${key}`);
  let out = raw;
  if (vars) for (const [k, v] of Object.entries(vars)) out = out.replaceAll(`{${k}}`, String(v));
  return out;
};

function verdict(patch: Partial<PreRepairMergeCheckView>): PreRepairMergeCheckView {
  return { dir: "d", status: "mergeable", grafted: 243, ownerMessages: 35, ...patch };
}

function assert(cond: unknown, msg: string): asserts cond {
  if (!cond) throw new Error(msg);
}

// ① 血缘通道：整链前接文案，含并入数，不出现「主线已含」措辞。
{
  const line = formatPreRepairMergePreview(verdict({ kinship: true, forkIndex: 0 }), t);
  assert(line !== null, "kinship verdict must produce a preview line");
  assert(line.includes("243"), `kinship preview must carry the grafted count, got: ${line}`);
  assert(line.includes("整链") || line.includes("主线开头"), `kinship preview must say whole-chain prepend, got: ${line}`);
  assert(!line.includes("已含备份前"), `kinship preview must not use prefix wording, got: ${line}`);
}

// ② 前缀通道：主线已含前 skip 条，衔接点在主线第 at 条之前。
{
  const line = formatPreRepairMergePreview(verdict({ kinship: false, forkIndex: 7, grafted: 5 }), t);
  assert(line !== null, "prefix verdict must produce a preview line");
  assert(line.includes("7") && line.includes("5") && line.includes("8"), `prefix preview must carry skip/n/at, got: ${line}`);
}

// ③ 非 mergeable 与缺读数：不出预览（确认弹窗退回原有文案）。
{
  const blocked = formatPreRepairMergePreview(verdict({ status: "blocked" }), t);
  assert(blocked === null, "blocked verdict must not produce a preview");
  const none = formatPreRepairMergePreview(undefined, t);
  assert(none === null, "missing verdict must not produce a preview");
}

// ④ 破坏即红：新 reason 分型键（kinship-id-conflict / kinship-timeline-conflict）
// 必须在 zh / en / zh-TW 三语齐备——删任一 locale 键本测试红。
{
  const keys = [
    "settings.recoveryCopiesPreRepairReasonKinshipIdConflict",
    "settings.recoveryCopiesPreRepairReasonKinshipTimeline",
    "settings.recoveryCopiesPreRepairMergePreviewKinship",
    "settings.recoveryCopiesPreRepairMergePreviewPrefix",
  ];
  const locales: Record<string, Record<string, string>> = {
    zh: zh as unknown as Record<string, string>,
    en: en as unknown as Record<string, string>,
    "zh-TW": zhTW as unknown as Record<string, string>,
  };
  for (const [name, table] of Object.entries(locales)) {
    for (const key of keys) {
      assert(typeof (table as Record<string, string>)[key] === "string", `locale ${name} missing key: ${key}`);
    }
  }
}

console.log("tl2004-kinship-merge-preview: all checks passed");
