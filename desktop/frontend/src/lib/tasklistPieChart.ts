// tl2281 — 任务面板总览统计子卡片饼状图：分片停靠序列纯函数单点出口。
//
// 实现=纯 CSS conic-gradient（任务书钦定：不新增图表库依赖，bundle 棘轮
// initialJSBudgetKiB=500 在案）。颜色不进本模块——TS 只产出 `--tl-pie-N`
// 色槽变量名，色值由 styles.css 的 `.tlpanel__pie-disc` 自定义属性承载
// （主题 token 的 color-mix，深浅主题自适应，color-ratchet 门零增量）。
//
// 口径：分片占比 = count/数据集总和（与条形图的 max 归一不同——饼图比的是
// 占比，条形图比的是相对最大值；两种形态同源 counts，比例一致性由测试钉面）。
// 零计数分片保留零宽停靠段（start==end 渲染为零宽、不出层），保证色槽下标
// 与图例一一对应；数据集总和为 0 → gradient 返回空串，调用方渲染空态盘面。

/** 色槽数量（与 styles.css `.tlpanel__pie-disc` 的 --tl-pie-1..N 契约）。 */
export const TASKLIST_PIE_PALETTE_SIZE = 8;

export interface TasklistPieSlice {
  /** 分组键（原样透传：状态键/领域名/优先级标记）。 */
  key: string;
  /** 原始计数（图例展示与测试断言用）。 */
  count: number;
  /** 占比百分比（0-100，保留两位小数；总和 0 的数据集为 0）。 */
  percent: number;
  /** 颜色 CSS 变量名（`--tl-pie-N`；图例色槽与分片同槽一一对应）。 */
  colorVar: string;
}

export interface TasklistPieModel {
  slices: TasklistPieSlice[];
  /** conic-gradient 背景串；总和 0 → ""（调用方渲染空态）。 */
  gradient: string;
}

/** 两位小数格式化（去尾零：75 → "75"，33.333… → "33.33"）。 */
function fmtPct(value: number): string {
  return String(Number(value.toFixed(2)));
}

/**
 * tl2281 R1 — hover 命中：盘面坐标 → 角度（度，0-360）。
 * 口径：0° = 12 点钟方向，顺时针递增（与 conic-gradient `from 0deg`
 * 起始/走向一致）。纯几何换算，jsdom 无布局也可用注入矩形测。
 */
export function tasklistPieAngleFromPoint(cx: number, cy: number, x: number, y: number): number {
  // atan2(dx, -dy)：上=0、右=90、下=180、左=270（屏幕 y 轴向下，取负翻正）。
  const deg = (Math.atan2(x - cx, -(y - cy)) * 180) / Math.PI;
  return deg < 0 ? deg + 360 : deg;
}

/**
 * tl2281 R1 — hover 命中：角度（度，0-360，0°=12 点钟顺时针）→ 扇区下标
 * （null=无命中）。角度先折算停靠百分比（deg/3.6，与 conic-gradient 停靠
 * 同一满圈口径）；边界左闭右开 [start, end)，末片收口 100% 兜底；
 * 零计数分片停靠段零宽（start==end）永不被角度命中——hover 走图例行。
 * 空数据集 / 总和 0 → null（空态盘面无 hover 语义）。
 */
export function tasklistPieIndexAtAngle(slices: readonly TasklistPieSlice[], deg: number): number | null {
  const total = slices.reduce((sum, s) => sum + s.count, 0);
  if (slices.length === 0 || total <= 0) return null;
  const point = deg / 3.6;
  let acc = 0;
  for (let i = 0; i < slices.length; i += 1) {
    const next = i === slices.length - 1 ? 100 : acc + (slices[i].count / total) * 100;
    if (point >= acc && point < next) return i;
    acc = next;
  }
  return slices.length - 1;
}

/**
 * tl2281 R1 — hover 高亮层：只涂第 index 片、其余透明（覆盖在降透明度的
 * 主盘面之上=该片满色、其余变暗）。停靠边界与主 gradient 同源同口径
 * （原样 counts 累计、末片收口 100%），叠加后与主盘严丝合缝。
 * index 越界 / 空数据集 → ""（不渲染高亮层）。
 */
export function buildTasklistPieHotGradient(slices: readonly TasklistPieSlice[], index: number): string {
  const total = slices.reduce((sum, s) => sum + s.count, 0);
  if (index < 0 || index >= slices.length || total <= 0) return "";
  let acc = 0;
  for (let i = 0; i < index; i += 1) {
    acc = i === slices.length - 1 ? 100 : acc + (slices[i].count / total) * 100;
  }
  const start = acc;
  const end = index === slices.length - 1 ? 100 : start + (slices[index].count / total) * 100;
  const slot = slices[index].colorVar;
  return `conic-gradient(from 0deg, transparent ${fmtPct(start)}% ${fmtPct(start)}%, var(${slot}) ${fmtPct(start)}% ${fmtPct(end)}%, transparent ${fmtPct(end)}% ${fmtPct(end)}%)`;
}

/** 分布计数 → 饼图分片模型（停靠序列累计衔接，末片收口 100% 防浮点缺口露底）。 */
export function buildTasklistPieSlices(entries: readonly { key: string; count: number }[]): TasklistPieModel {
  const total = entries.reduce((sum, e) => sum + e.count, 0);
  const slices: TasklistPieSlice[] = entries.map((e, i) => ({
    key: e.key,
    count: e.count,
    percent: total > 0 ? Number(((e.count / total) * 100).toFixed(2)) : 0,
    colorVar: `--tl-pie-${(i % TASKLIST_PIE_PALETTE_SIZE) + 1}`,
  }));
  if (total <= 0) return { slices, gradient: "" };
  const parts: string[] = [];
  let acc = 0;
  for (let i = 0; i < slices.length; i += 1) {
    const start = acc;
    // 末片收口 100%：累计百分比可能因两位小数舍入差 0.01，末片兜底防露底。
    acc = i === slices.length - 1 ? 100 : acc + entries[i].count * (100 / total);
    // 色槽必须包 var(--tl-pie-N)：裸 `--tl-pie-1` 是无效 CSS 值，浏览器/cssstyle
    // 会整体丢弃 background（tl2281 首跑 DOM 面实锤，纯函数面未覆盖 var 包裹）。
    parts.push(`var(${slices[i].colorVar}) ${fmtPct(start)}% ${fmtPct(acc)}%`);
  }
  return { slices, gradient: `conic-gradient(from 0deg, ${parts.join(", ")})` };
}
