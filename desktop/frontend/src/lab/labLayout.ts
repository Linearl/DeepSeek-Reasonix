// 任务 724 — 实验室布局解析器：yaml → 校验 → 布局数据；任何一步失败
// 回退内置默认（labLayoutDefault.ts），附 warnings 供 dev 诊断。
//
// 安全网契约（任务书 724）：yaml 缺失或损坏 ⇒ 回退内置默认，不白屏。
// 「损坏」= 解析失败、schema 不合、引用越界（未知组 key / 未登记档位 /
// 未知配置键引用 / 字典里不存在的 labelKey / 重复或未登记的 id）——宁可
// 回退也不用半份数据渲染。
//
// 硬约束落点：配置键引用只认 labLightKeys 白名单（键语义零变化）；文案
// 一律 labelKey 且逐键验字典（禁止内联，三语不回归）。

import { en } from "../locales/en";
import { EXPERIMENT_FEATURE_TIERS, LAB_TIER_ORDER, type LabTier } from "../lib/experimentTiers";
import type { SettingsView } from "../lib/settingsViewTypes";
import { LAB_LAYOUT_DEFAULT_DATA } from "./labLayoutDefault";
import { LAB_LIGHT_KEYS, LAB_LIGHT_KEY_IDS } from "./labLightKeys";
import { LAB_PARAM_FIELD_IDS, LAB_PARAM_FIELDS } from "./labParamFields";
import { parseSimpleYaml, YamlParseError } from "./parseSimpleYaml";
import { LAB_GROUP_KEYS, type LabGroupKey, type LabLayoutData, type LabLayoutEntry } from "./labLayoutTypes";
import type { DictKey } from "../locales/en";

const LAB_TIER_VALUES: ReadonlySet<string> = new Set<string>(LAB_TIER_ORDER);
const REGISTER_IDS: ReadonlySet<string> = new Set(Object.keys(EXPERIMENT_FEATURE_TIERS));
/** 任务 775 — 合法 entry kind（缺省 = "feature"）；tl1227 增 "action"。 */
const LAB_ENTRY_KINDS: ReadonlySet<string> = new Set(["feature", "param", "action"]);
/** 任务 775 — 合法参数字段形态（四类；与注册表绑定逐字段核对一致性）。 */
const LAB_PARAM_INPUTS: ReadonlySet<string> = new Set(["number", "text", "segment", "checkbox"]);

export interface ResolvedLabLayout {
  layout: LabLayoutData;
  /** "yaml" = lab-layout.yaml 通过全部校验；"default" = 回退内置默认。 */
  source: "yaml" | "default";
  /** 解析/校验问题清单（回退时非空；dev 控制台可见）。 */
  warnings: string[];
}

export interface ResolveLabLayoutOptions {
  /** Pane 白名单：entry.id 必须是 SettingsPanel 里真实存在的卡片分支。 */
  allowedEntryIds: ReadonlySet<string>;
}

/** Resolve the lab layout from a yaml document; fall back to the built-in
 * default on ANY problem. Pure — same input, same output. */
export function resolveLabLayout(yamlText: string | null | undefined, opts: ResolveLabLayoutOptions): ResolvedLabLayout {
  if (yamlText == null || yamlText.trim() === "") {
    return { layout: LAB_LAYOUT_DEFAULT_DATA, source: "default", warnings: ["lab-layout.yaml missing — built-in default in use"] };
  }
  let parsed: unknown;
  try {
    parsed = parseSimpleYaml(yamlText);
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    return { layout: LAB_LAYOUT_DEFAULT_DATA, source: "default", warnings: [`lab-layout.yaml unusable (${message}) — built-in default in use`] };
  }
  const problems: string[] = [];
  try {
    const layout = validateLayout(parsed, opts, problems);
    return { layout, source: "yaml", warnings: [] };
  } catch {
    // Every problem is already collected in `problems`; half-validated data
    // never renders — fall back to the built-in default wholesale.
    return { layout: LAB_LAYOUT_DEFAULT_DATA, source: "default", warnings: [...problems, "lab-layout.yaml rejected — built-in default in use"] };
  }
}

function isPlainObject(v: unknown): v is { [key: string]: unknown } {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function fail(warnings: string[], message: string): never {
  warnings.push(message);
  throw new YamlParseError(message);
}

function validateLayout(root: unknown, opts: ResolveLabLayoutOptions, warnings: string[]): LabLayoutData {
  if (!isPlainObject(root)) fail(warnings, "root must be a mapping");
  if (root.version !== 1) fail(warnings, `unsupported layout version ${String(root.version)} (expected 1)`);
  const rawGroups = root.groups;
  if (!Array.isArray(rawGroups) || rawGroups.length === 0) fail(warnings, "groups must be a non-empty list");

  const seenKeys = new Set<string>();
  const seenIds = new Set<string>();
  const groups = rawGroups.map((rawGroup, gi) => {
    if (!isPlainObject(rawGroup)) fail(warnings, `groups[${gi}] must be a mapping`);
    const key = rawGroup.key;
    if (typeof key !== "string" || !(LAB_GROUP_KEYS as readonly string[]).includes(key)) {
      fail(warnings, `groups[${gi}].key "${String(key)}" is not a known group key`);
    }
    if (seenKeys.has(key)) fail(warnings, `duplicate group key "${key}"`);
    seenKeys.add(key);
    checkLabelKey(rawGroup.labelKey, `groups[${gi}].labelKey`, warnings);

    const rawEntries = rawGroup.entries;
    if (!Array.isArray(rawEntries) || rawEntries.length === 0) fail(warnings, `group "${key}" entries must be a non-empty list`);
    const entries = rawEntries.map((rawEntry, ei) => {
      if (!isPlainObject(rawEntry)) fail(warnings, `group "${key}" entries[${ei}] must be a mapping`);
      const id = rawEntry.id;
      if (typeof id !== "string" || id === "") fail(warnings, `group "${key}" entries[${ei}].id must be a non-empty string`);
      if (!opts.allowedEntryIds.has(id)) fail(warnings, `entry "${id}" has no pane branch in SettingsPanel`);
      if (seenIds.has(id)) fail(warnings, `duplicate id "${id}"`);
      seenIds.add(id);
      checkLabelKey(rawEntry.labelKey, `entry "${id}".labelKey`, warnings);

      // tl2069 — 搜索别名：可选 labelKey 列表（pane 硬编码行入搜索索引的
      // 登记面），逐键验字典；非列表/空表/字典外引用都打回默认（宁可回退
      // 也不用半份数据——724 同款语义）。
      let searchKeys: DictKey[] | undefined;
      const rawSearchKeys = rawEntry.searchKeys;
      if (rawSearchKeys != null) {
        if (!Array.isArray(rawSearchKeys) || rawSearchKeys.length === 0) {
          fail(warnings, `entry "${id}".searchKeys must be a non-empty list`);
        }
        searchKeys = rawSearchKeys.map((key) => {
          if (typeof key !== "string") fail(warnings, `entry "${id}".searchKeys must be labelKey strings`);
          checkLabelKey(key, `entry "${id}".searchKeys`, warnings);
          return key as DictKey;
        });
      }

      // 任务 775 — kind：缺省 "feature"（兼容现状）；param = 无开关参数卡。
      let kind: LabLayoutEntry["kind"];
      if (rawEntry.kind != null) {
        if (typeof rawEntry.kind !== "string" || !LAB_ENTRY_KINDS.has(rawEntry.kind)) {
          fail(warnings, `entry "${id}".kind "${String(rawEntry.kind)}" is not a lab entry kind`);
        }
        kind = rawEntry.kind as LabLayoutEntry["kind"];
      }
      const isParam = (kind ?? "feature") === "param";
      // tl1227 — 动作卡：无开关、无字段、无折叠成员，pane 内部自带动作按钮。
      const isAction = (kind ?? "feature") === "action";

      let tier: LabTier | undefined;
      if (rawEntry.tier != null) {
        if (typeof rawEntry.tier !== "string" || !LAB_TIER_VALUES.has(rawEntry.tier)) {
          fail(warnings, `entry "${id}".tier "${String(rawEntry.tier)}" is not a lab tier`);
        }
        tier = rawEntry.tier as LabTier;
      }

      // 任务 775 — feature 卡带 fields 是 schema 矛盾（fields 是参数卡专有）。
      if (!isParam && rawEntry.fields != null) {
        fail(warnings, `entry "${id}".fields is only valid on kind=param entries`);
      }

      // 任务 775 — onKeys 缺省视作空表（参数卡无开关，yaml 可省略该键）。
      const onKeys = checkOnKeys(rawEntry.onKeys ?? [], `entry "${id}"`, warnings);

      let members: LabLayoutData["groups"][number]["entries"][number]["members"];
      const rawMembers = rawEntry.members;
      if (rawMembers != null) {
        // 任务 775 — 参数卡不折叠成员（折叠面是 fields）；tl1227 — 动作卡同理。
        if (isParam) fail(warnings, `entry "${id}".members is not valid on kind=param entries`);
        if (isAction) fail(warnings, `entry "${id}".members is not valid on kind=action entries`);
        if (!Array.isArray(rawMembers)) fail(warnings, `entry "${id}".members must be a list`);
        members = rawMembers.map((rawMember, mi) => {
          if (!isPlainObject(rawMember)) fail(warnings, `entry "${id}" members[${mi}] must be a mapping`);
          const memberId = rawMember.id;
          if (typeof memberId !== "string" || memberId === "") fail(warnings, `entry "${id}" members[${mi}].id must be a non-empty string`);
          if (!REGISTER_IDS.has(memberId)) fail(warnings, `member "${memberId}" is not in the tier register`);
          if (seenIds.has(memberId)) fail(warnings, `duplicate id "${memberId}"`);
          seenIds.add(memberId);
          checkLabelKey(rawMember.labelKey, `member "${memberId}".labelKey`, warnings);
          if (typeof rawMember.tier !== "string" || !LAB_TIER_VALUES.has(rawMember.tier)) {
            fail(warnings, `member "${memberId}".tier must be a lab tier (a member exists on the rail only through its badge)`);
          }
          return { id: memberId, labelKey: rawMember.labelKey as DictKey, tier: rawMember.tier as LabTier };
        });
      }

      // 任务 775 — 参数卡字段：非空列表，逐字段对注册表核引用与形态一致性
      // （值语义收拢在 labParamFields，yaml 引用未登记字段 ⇒ 整份回退）。
      let fields: LabLayoutEntry["fields"];
      const rawFields = rawEntry.fields;
      if (rawFields != null) {
        if (!Array.isArray(rawFields) || rawFields.length === 0) fail(warnings, `entry "${id}".fields must be a non-empty list`);
        fields = rawFields.map((rawField, fi) => {
          if (!isPlainObject(rawField)) fail(warnings, `entry "${id}" fields[${fi}] must be a mapping`);
          const fieldId = rawField.id;
          if (typeof fieldId !== "string" || fieldId === "") fail(warnings, `entry "${id}" fields[${fi}].id must be a non-empty string`);
          if (!LAB_PARAM_FIELD_IDS.has(fieldId)) fail(warnings, `field "${fieldId}" is not in the param registry`);
          if (typeof rawField.input !== "string" || !LAB_PARAM_INPUTS.has(rawField.input)) {
            fail(warnings, `field "${fieldId}".input "${String(rawField.input)}" is not a param input kind`);
          }
          const binding = LAB_PARAM_FIELDS[fieldId];
          if (binding && binding.input !== rawField.input) {
            fail(warnings, `field "${fieldId}".input "${String(rawField.input)}" does not match the registry binding "${binding.input}"`);
          }
          return { id: fieldId, input: rawField.input as NonNullable<LabLayoutEntry["fields"]>[number]["input"] };
        });
      }
      if (isParam && (!fields || fields.length === 0)) {
        fail(warnings, `entry "${id}" is kind=param and must carry a non-empty fields list`);
      }

      // tl1741r2 尾项 — alwaysOn：无主开关的常开卡标记（rail 不变灰/状态点恒
      // 亮/排序恒启用）。缺省 undefined=按灯语义照旧；非布尔 ⇒ 整份回退默认。
      let alwaysOn: boolean | undefined;
      if (rawEntry.alwaysOn != null) {
        if (typeof rawEntry.alwaysOn !== "boolean") {
          fail(warnings, `entry "${id}".alwaysOn must be a boolean`);
        }
        alwaysOn = rawEntry.alwaysOn as boolean;
      }

      return { id, labelKey: rawEntry.labelKey as DictKey, searchKeys, kind, tier, onKeys, members, fields, alwaysOn };
    });
    return { key: key as LabGroupKey, labelKey: rawGroup.labelKey as DictKey, entries };
  });

  return { version: 1, groups };
}

function checkLabelKey(value: unknown, where: string, warnings: string[]): void {
  if (typeof value !== "string" || !(value in en)) {
    fail(warnings, `${where} "${String(value)}" is not a dictionary key (文案必须走 locale 键)`);
  }
}

function checkOnKeys(value: unknown, where: string, warnings: string[]): string[] {
  if (!Array.isArray(value)) fail(warnings, `${where}.onKeys must be a list of light-key ids`);
  for (const key of value) {
    if (typeof key !== "string" || !LAB_LIGHT_KEY_IDS.has(key)) {
      fail(warnings, `${where}.onKeys references unknown light key "${String(key)}"`);
    }
  }
  return value as string[];
}

// ── 消费侧 helper（SettingsPanel rail / 墙状态从这里取）────────────────

/** Flat render table: every entry with its group, in layout order. */
export function labEntries(layout: LabLayoutData): Array<{ entry: LabLayoutEntry; group: LabGroupKey }> {
  return layout.groups.flatMap((group) => group.entries.map((entry) => ({ entry, group: group.key })));
}

/** 任务 764 — 设置搜索覆盖实验室条目：把自然语言查询对到布局里的一个卡片。
 * 匹配面 = 卡片 label（翻译后）+ 卡内成员 label + 卡片 id；命中成员时返回
 * 成员所在的卡片 id（成员没有独立 pane，父卡才是可打开面）。查组名不返回
 * 卡片（组级命中由 rail 目录 toc 跳转承接）。纯函数，布局序优先（同词多中
 * 取 rail 靠前者）。查无命中或空查询返回 null——调用方回退默认行为。
 * tl2069 — 两段匹配（精确优先，子串兜底）：整词查询先找完全相等的标题/
 * 别名/成员，再退回原子串语义。否则子串首中会被布局序更早的包含词影蔽
 * （实证：搜「任务面板」被「会话与任务面板」卡头抢中、搜「会话存储」被
 * autopilot 别名「会话存储写入」抢中——两例均由 tl2069 全量断言暴露）。
 * tl2088 — 命中面扩 pane 行锚（anchor）：跳转管线的「最后一跳」要知道该滚
 * 到卡内哪一行。别名命中 → anchor=该 searchKey（pane 行以 `lab-row-<DictKey>`
 * 锚渲染，逐行挂锚渐进接线）；成员命中 → anchor=成员 id（pane 行以
 * `lab-toggle-<成员id>` 锚渲染，tl1791 既有稳定锚零新增登记）；卡标题/id
 * 命中 → anchor=null（pane 顶=卡头，落位即在视口，rail 行滚动已定位）。
 * 锚模板两命名空间不相交（别名键恒含「.」，成员 id 为标识符），消费方按
 * 模板查 DOM；锚元素缺失（行未挂锚/豁免行）时回退现行为——只滚 rail 行，
 * 764 契约零变化。本函数（id-only 契约）与 findLabSearchHit 共用同一匹配
 * 实现——单真相源，两半测试（764/2069）面各自钉各自形态。 */
export type LabSearchHit = {
  /** 父卡 id（成员/别名命中归卡——764 契约，卡才是可打开面）。 */
  id: string;
  /** tl2088 — pane 行锚（语义见上）；null = 卡头命中，无最后一跳。 */
  anchor: string | null;
};

export function findLabSearchHit(
  layout: LabLayoutData,
  query: string,
  translate: (key: DictKey) => string,
): LabSearchHit | null {
  const normalized = query.trim().toLocaleLowerCase();
  if (!normalized) return null;
  const labelOf = (key: DictKey): string => translate(key).toLocaleLowerCase();
  for (const exact of [true, false]) {
    const hit = (text: string): boolean => (exact ? text === normalized : text.includes(normalized));
    for (const { entry } of labEntries(layout)) {
      if (hit(labelOf(entry.labelKey)) || hit(entry.id.toLocaleLowerCase())) {
        return { id: entry.id, anchor: null };
      }
      // tl2069 — 搜索别名命中：pane 硬编码行（如「级联审批」）经 searchKeys
      // 命中所属卡（别名只在索引/命中器消费，不渲染）。
      for (const key of entry.searchKeys ?? []) {
        if (hit(labelOf(key))) {
          return { id: entry.id, anchor: key };
        }
      }
      for (const member of entry.members ?? []) {
        if (hit(labelOf(member.labelKey)) || hit(member.id.toLocaleLowerCase())) {
          return { id: entry.id, anchor: member.id };
        }
      }
    }
  }
  return null;
}

export function findLabEntryIdByQuery(
  layout: LabLayoutData,
  query: string,
  translate: (key: DictKey) => string,
): string | null {
  return findLabSearchHit(layout, query, translate)?.id ?? null;
}

export function findLabEntry(layout: LabLayoutData, id: string): LabLayoutEntry | undefined {
  for (const group of layout.groups) {
    const hit = group.entries.find((entry) => entry.id === id);
    if (hit) return hit;
  }
  return undefined;
}

/** The card light: boolean OR over the entry's referenced config keys. */
export function labEntryLightOn(entry: LabLayoutEntry, s: SettingsView): boolean {
  return entry.onKeys.some((key) => {
    const predicate = (LAB_LIGHT_KEYS as Record<string, (s: SettingsView) => boolean>)[key];
    return predicate ? predicate(s) : false;
  });
}

/** Distinct badge tiers of a rail entry (own tier + member tiers), in the
 * canonical badge order. 任务 774 起降为模块内聚合诊断面：rail 行只消费
 * 下方 labEntryBadgeTier 的单枚最高档，不再渲染这份多枚清单。 */
function labEntryBadgeTiers(layout: LabLayoutData, entryId: string): LabTier[] {
  const entry = findLabEntry(layout, entryId);
  if (!entry) return [];
  const tiers = new Set<LabTier>(entry.tier ? [entry.tier] : []);
  for (const member of entry.members ?? []) tiers.add(member.tier);
  return LAB_TIER_ORDER.filter((tier) => tiers.has(tier));
}

/** 任务 774 — 卡头徽章聚合（设计稿《实验室布局可调设计》§4.3）：rail 行/
 * 卡头只渲染一枚徽章 = max(卡 tier, 全部 members tier)。档位强弱序即
 * LAB_TIER_ORDER（推荐 > 可选 > 未稳定 > 已退役，"strongest first"），
 * 用户口径「有推荐和可选显示推荐」。成员自己的徽章不再重复出现在卡头——
 * 它们保留在卡内详情行（labLabel 徽章面，展开详情才可见）。条目无任何
 * 档位（非表A id）返回 null ⇒ 不渲染徽章。 */
export function labEntryBadgeTier(layout: LabLayoutData, entryId: string): LabTier | null {
  return labEntryBadgeTiers(layout, entryId)[0] ?? null;
}

/** 任务 562 兼容面：内置默认布局上的徽章档位。任务 774 后为测试专用
 * 聚合诊断面（多枚去重清单）——rail 渲染已改走 labEntryBadgeTier 单枚。 */
export function railTiersForDefault(entryId: string): LabTier[] {
  return labEntryBadgeTiers(LAB_LAYOUT_DEFAULT_DATA, entryId);
}

/** 任务 722/724 — 注册表一致性检查：默认布局里每个带档位的 id 必须与 562
 * 档位注册表同档（含 727 的 heartbeatRotation）。合并卡 id（contextGovernance
 * 等无自有档位）跳过。供测试调用——不在模块加载期抛错（模块加载抛错正是
 * 724 安全网要防的白屏面）。 */
export function findLabLayoutDefaultRegisterDrift(): string[] {
  const register = EXPERIMENT_FEATURE_TIERS as Readonly<Record<string, LabTier>>;
  const drift: string[] = [];
  for (const group of LAB_LAYOUT_DEFAULT_DATA.groups) {
    for (const entry of group.entries) {
      if (entry.tier && register[entry.id] && register[entry.id] !== entry.tier) {
        drift.push(`entry ${entry.id}: layout ${entry.tier} ≠ register ${register[entry.id]}`);
      }
      for (const member of entry.members ?? []) {
        if (register[member.id] && register[member.id] !== member.tier) {
          drift.push(`member ${member.id}: layout ${member.tier} ≠ register ${register[member.id]}`);
        }
      }
    }
  }
  return drift;
}
