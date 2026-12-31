// Run: tsx src/__tests__/tl2636-model-services-low-viewport-css.test.ts
//
// Contract (tl2636): 模型服务页低分屏（视口高度不足）多模型布局坍缩——连接
// 详情的详情卡（.provider-access-card--detail）是纵向弹性列，发现模型评审
// 列表（.provider-model-draft）、能力区（.provider-capabilities）等固定段
// 无收缩保护；.provider-editor 以 flex:1（basis 0，min-height:0）吸收剩余
// 空间。视口充裕时编辑器吃掉剩余、正文内滚（正常屏正常）；视口不足（负自
// 由空间）时收缩权重 = Σ(basis×shrink)，编辑器 basis 0 权重为 0 直接趴 0，
// 全部赤字落在固定段上→模型行区被压扁、内容 overflow:visible 盖到相邻段
// （重叠不可读）；同时基座 div 的 :has(...) overflow:hidden 覆写关掉了外层
// 滚动逃生口，压扁形态没有任何滚动补偿。
//
// 修复（全在 components/ProviderConnections.css）：
//   F1 固定段 flex-shrink: 0（order:2 规则并入）——保持自然高度+各自内滚；
//   F2 卡外启用开关行（.provider-enabled-row）flex-shrink: 0；
//   F3 编辑器 min-height: 220px 地板——正常屏剩余空间远超地板不绑定=零改动；
//      低分屏编辑器保底（趴 0 时其 flex:none footer 会溢出盖段）；
//   F4 收回 :has(...) overflow:hidden 覆写——正常屏无溢出即无滚动条（唯一
//      滚动主仍是 .provider-editor__body），低分屏基座 overflow-y:auto 兜底。
//
// JSDOM 无布局引擎：按 tl2464-channel-chat-height-css.test.ts 模具做静态
// 样式表断言（锁声明，不锁像素），另以纯函数 flex 收缩求解器钉低分屏
// （640px/900px）与正常屏（900px 稳态/1080px 草稿在开）各档视口的分配
// 形态；几何终态由装机验证兜底。
//
// 破坏即红对偶：
//   - B1（压扁形态回潮）：删 F1/F2 的 flex-shrink: 0 → 断言红；
//     求解器以「无保护参数」复跑同一模型复现压扁签名，证明参数承载语义。
//   - B2（编辑器趴 0 回潮）：min-height 地板改回 0（或 < 200）→ 断言红。
//   - B3（外滚逃生口再关死）：:has(...) overflow:hidden 覆写回归 → 断言红；
//     基座 overflow-y:auto / flex:1 / min-height:0 被改坏 → 断言红。
//   - B4（正常屏零改动锚）：head/desc flex:none、编辑器 flex:1（grow 保留）、
//     模型行区内部滚动（草稿列表 overflow:auto、内联列表交 body 滚）被改 →
//     断言红。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
function loadStyles(path: string): string {
  return readFileSync(resolve(testDir, path), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
}
const connectionsStyles = loadStyles("../components/ProviderConnections.css");
const shellStyles = loadStyles("../styles.css");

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

function matchingBlocks(source: string, selector: string): string[] {
  const blocks: string[] = [];
  const rule = /([^{}]+)\{([^{}]*)\}/g;
  let match: RegExpExecArray | null;
  while ((match = rule.exec(source)) !== null) {
    const selectors = match[1].split(",").map((part) => part.trim());
    if (selectors.includes(selector)) blocks.push(match[2]);
  }
  return blocks;
}

function finalDeclaration(source: string, selector: string, property: string): string | undefined {
  let value: string | undefined;
  for (const block of matchingBlocks(source, selector)) {
    const declaration = new RegExp(`(?:^|;)\\s*${property}\\s*:\\s*([^;]+)`, "g");
    let match: RegExpExecArray | null;
    while ((match = declaration.exec(block)) !== null) {
      value = match[1].trim();
    }
  }
  return value;
}

console.log("\ntl2636 model-services low-viewport layout contract css");

// ── 1. F1：卡内固定段不可收缩（B1 对偶：压扁形态回潮即红） ─────────────────
const fixedSectionsSelector =
  ".provider-access-card--detail > :not(.provider-access-card__head):not(.provider-access-card__desc):not(.provider-editor)";
ok(
  finalDeclaration(connectionsStyles, fixedSectionsSelector, "order") === "2"
    && finalDeclaration(connectionsStyles, fixedSectionsSelector, "flex-shrink") === "0",
  "F1/B1: 详情卡固定段（模型评审列表/能力区等）保持 order:2 + flex-shrink:0（删收缩保护=压扁回潮即红）",
);

// ── 2. F2：卡外启用开关行不可收缩 ─────────────────────────────────────────
ok(
  finalDeclaration(connectionsStyles, ".provider-connections__detail > div:not([hidden]) > .provider-enabled-row", "flex-shrink") === "0",
  "F2/B1: 启用开关行 flex-shrink:0（低视口不与详情卡争高度）",
);

// ── 3. F3：编辑器 min-height 地板（B2 对偶：趴 0 回潮即红） ─────────────────
const editorFlex = finalDeclaration(connectionsStyles, ".provider-connections .provider-editor", "flex");
const editorMinHeight = finalDeclaration(connectionsStyles, ".provider-connections .provider-editor", "min-height");
const editorFloorPx = editorMinHeight !== undefined ? Number.parseFloat(editorMinHeight) : Number.NaN;
ok(
  editorFlex === "1",
  "F3: 编辑器 flex:1 保留（正常屏仍由编辑器吸收剩余空间=现布局零改动锚）",
);
ok(
  Number.isFinite(editorFloorPx) && editorFloorPx >= 200,
  `F3/B2: 编辑器 min-height 地板 ≥200px（实测=${editorMinHeight}；改回 min-height:0=趴 0/footer 盖段回潮即红）`,
);

// ── 4. F4：外滚逃生口常开（B3 对偶） ─────────────────────────────────────
const detailDivSelector = ".provider-connections__detail > div:not([hidden])";
const hasHiddenSelector = ".provider-connections__detail > div:has(> .provider-access-card > .provider-editor)";
ok(
  matchingBlocks(connectionsStyles, hasHiddenSelector).length === 0,
  "F4/B3: :has(...) overflow:hidden 覆写已收回（回归=低分屏外滚逃生口再关死即红）",
);
ok(
  finalDeclaration(connectionsStyles, detailDivSelector, "overflow-y") === "auto"
    && finalDeclaration(connectionsStyles, detailDivSelector, "flex") === "1"
    && finalDeclaration(connectionsStyles, detailDivSelector, "min-height") === "0",
  "F4/B3: 基座 div 保留 flex:1 + min-height:0 + overflow-y:auto（高度赤字的滚动兜底）",
);

// ── 5. B4：正常屏零改动锚 ────────────────────────────────────────────────
ok(
  finalDeclaration(connectionsStyles, ".provider-access-card--detail > .provider-access-card__head", "flex") === "none"
    && finalDeclaration(connectionsStyles, ".provider-access-card--detail > .provider-access-card__desc", "flex") === "none",
  "B4: 头/描述 flex:none 保留（正常屏节奏不变锚）",
);
ok(
  finalDeclaration(shellStyles, ".provider-model-draft__list", "overflow") === "auto"
    && /^\d+px$/.test(finalDeclaration(shellStyles, ".provider-model-draft__list", "max-height") ?? ""),
  "B4: 评审草稿模型行列表保留内部滚动（max-height 上限 + overflow:auto）",
);
ok(
  finalDeclaration(connectionsStyles, ".provider-editor--compact .provider-model-draft__list", "max-height") === "none"
    && finalDeclaration(connectionsStyles, ".provider-editor--compact .provider-model-draft__list", "overflow") === "visible",
  "B4: 内联模型行列表交编辑器正文滚动（max-height:none + overflow:visible 保留）",
);
ok(
  finalDeclaration(connectionsStyles, ".provider-connections .provider-editor__body", "overflow-y") === "auto"
    && finalDeclaration(connectionsStyles, ".provider-editor__body > *", "flex-shrink") === "0",
  "B4: 编辑器正文仍是内滚主（overflow-y:auto），正文子项不被压缩",
);

// ── 6. 纯函数收缩求解器：两档视口分配形态 ─────────────────────────────────
// 镜像 CSS 弹性单行布局（column）：hypothetical = max(basis, min)；负自由
// 空间按 Σ(used×shrink) 加权分摊、min 钳制；正自由空间按 grow 分配。数值为
// 代表性自然高度（锁形态不锁像素）；CSS 侧 shrink/floor 声明由上文断言钉死，
// 两处参数同源失效即红。
type FlexItem = { name: string; basis: number; grow: number; shrink: number; min?: number };

function resolveColumn(items: FlexItem[], container: number): Map<string, number> {
  const used = items.map((item) => Math.max(item.basis, item.min ?? 0));
  const free = container - used.reduce((sum, size) => sum + size, 0);
  if (free < 0) {
    const weight = items.reduce((sum, item, index) => sum + (item.shrink > 0 ? used[index] * item.shrink : 0), 0);
    if (weight > 0) {
      items.forEach((item, index) => {
        if (item.shrink > 0) {
          used[index] = Math.max(used[index] + (free * (used[index] * item.shrink)) / weight, item.min ?? 0);
        }
      });
    }
  } else if (free > 0) {
    const growWeight = items.reduce((sum, item) => sum + item.grow, 0);
    if (growWeight > 0) {
      items.forEach((item, index) => {
        used[index] += (free * item.grow) / growWeight;
      });
    }
  }
  return new Map(items.map((item, index) => [item.name, used[index]]));
}

// 连接详情列模型：外层 = [启用开关行, 详情卡]；卡内 = [头, 评审模型列表, 能力区, 编辑器]。
const NATURAL = { enabledRow: 48, head: 60, draftList: 470, capabilities: 120, editorFooter: 60 };
type ModelParams = { fixedShrink: number; editorFloor: number; enabledRowShrink: number };

const FIXED: ModelParams = { fixedShrink: 0, editorFloor: 220, enabledRowShrink: 0 };
const LEGACY: ModelParams = { fixedShrink: 1, editorFloor: 0, enabledRowShrink: 1 };

// 卡内列分配：卡高度已知时求解卡内（头/评审模型列表/能力区/编辑器）。
function cardInterior(cardHeight: number, params: ModelParams) {
  return resolveColumn(
    [
      { name: "head", basis: NATURAL.head, grow: 0, shrink: 0 },
      { name: "draftList", basis: NATURAL.draftList, grow: 0, shrink: params.fixedShrink },
      { name: "capabilities", basis: NATURAL.capabilities, grow: 0, shrink: params.fixedShrink },
      { name: "editor", basis: 0, grow: 1, shrink: 1, min: params.editorFloor },
    ],
    cardHeight,
  );
}

function layout(container: number, params: ModelParams) {
  const outer = resolveColumn(
    [
      { name: "enabledRow", basis: NATURAL.enabledRow, grow: 0, shrink: params.enabledRowShrink },
      { name: "card", basis: 0, grow: 1, shrink: 1, min: 0 },
    ],
    container,
  );
  const interior = cardInterior(outer.get("card") ?? 0, params);
  const contentHeight = NATURAL.enabledRow + NATURAL.head + NATURAL.draftList + NATURAL.capabilities
    + (interior.get("editor") ?? 0);
  return { outer, interior, contentHeight, overflow: Math.max(0, contentHeight - container) };
}

// 低分屏档（视口高 640px）：修复参数下固定段零压缩、编辑器 ≥ 地板、赤字外滚兜底。
const lowFixed = layout(640, FIXED);
ok(
  (lowFixed.interior.get("draftList") ?? 0) === NATURAL.draftList
    && (lowFixed.interior.get("capabilities") ?? 0) === NATURAL.capabilities
    && (lowFixed.outer.get("enabledRow") ?? 0) === NATURAL.enabledRow,
  "低分屏 640px：模型行区/能力区/启用行保持自然高度（零压缩——压扁形态即红判据）",
);
ok(
  (lowFixed.interior.get("editor") ?? 0) >= FIXED.editorFloor
    && (lowFixed.interior.get("editor") ?? 0) >= NATURAL.editorFooter,
  `低分屏 640px：编辑器 ≥ 地板 ${FIXED.editorFloor}px（footer 不溢出盖段）`,
);
ok(
  lowFixed.overflow > 0,
  "低分屏 640px：高度赤字存在且由基座 overflow-y:auto 兜底（断言 4 的滚动声明联动）",
);

// 正常屏档（视口高 1080px，评审草稿在开）：剩余空间 ≥ 地板，编辑器精确吸收
// 剩余、固定段自然高度、零外溢=零滚动条（与修复前逐像素同形）。
const normalFixed = layout(1080, FIXED);
ok(
  (normalFixed.interior.get("editor") ?? 0) === 1080 - NATURAL.enabledRow - NATURAL.head - NATURAL.draftList - NATURAL.capabilities
    && (normalFixed.interior.get("editor") ?? 0) > FIXED.editorFloor,
  "正常屏 1080px：编辑器精确吸收剩余空间（唯一滚动主仍是编辑器正文，现布局行为不变）",
);
ok(
  normalFixed.overflow === 0
    && (normalFixed.interior.get("draftList") ?? 0) === NATURAL.draftList,
  "正常屏 1080px：内容恰好装满、零外溢（无滚动条）",
);

// 正常屏 + 更小视口（900px，草稿在开）：剩余 202px < 地板 → 地板绑定、内容
// 真超视口 → 允许外滚，但任何段都零压缩（滚≠压，压扁形态仍是红判据）。
const tightNormal = layout(900, FIXED);
ok(
  tightNormal.overflow > 0
    && (tightNormal.interior.get("editor") ?? 0) === FIXED.editorFloor
    && (tightNormal.interior.get("draftList") ?? 0) === NATURAL.draftList
    && (tightNormal.interior.get("capabilities") ?? 0) === NATURAL.capabilities,
  "900px+草稿在开：地板绑定走外滚，各段仍零压缩（滚≠压）",
);

// 正常屏稳态（无评审草稿）：900px 下固定段之和远小于视口 → 地板不绑定，
// 编辑器吸收剩余，与修复前同形（区间前提断言）。
ok(
  900 - NATURAL.enabledRow - NATURAL.head - NATURAL.capabilities > FIXED.editorFloor,
  "正常屏 900px 稳态前提：固定段之和远小于视口（地板不绑定区间）",
);

// 压扁签名复现：同一模型以修复前参数（固定段可缩+编辑器无地板）在 640px 复跑，
// 必须产出压扁形态——证明求解器与参数承载判据（参数回退则上文 CSS 断言红）。
const lowLegacy = layout(640, LEGACY);
ok(
  (lowLegacy.interior.get("editor") ?? 0) < NATURAL.editorFooter
    && (lowLegacy.interior.get("draftList") ?? 0) < NATURAL.draftList
    && (lowLegacy.interior.get("capabilities") ?? 0) < NATURAL.capabilities,
  "对偶复现：修复前参数在 640px 下产出压扁签名（编辑器趴 0 + 模型行区被压缩）",
);

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
