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
