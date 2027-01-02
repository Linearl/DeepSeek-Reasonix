const HISTORY_PAGE_TURNS = 60;
export const HISTORY_JUMP_MAX_TURNS = 500;
const HISTORY_JUMP_MAX_ENTRIES = 1000;

/**
 * tl2657 直达页预算：一次 BeforeTurn 请求读目标问邻域（HISTORY_PAGE_TURNS 个
 * 回合），条目上限与 jump 路径同源——不解码不相干的大结果。
 */
export function historyDirectJumpBudget(): { turns: number; entries: number } {
  return { turns: HISTORY_PAGE_TURNS, entries: HISTORY_JUMP_MAX_ENTRIES };
}

export function historyTurnsToLoad(startTurn: number, totalTurns: number, targetTurn?: number): number {
  const normalizedTarget = Number.isInteger(targetTurn) && (targetTurn ?? 0) > 0
    ? Math.min(Math.max(1, totalTurns), targetTurn as number)
    : undefined;
  const missingTurns = normalizedTarget === undefined
    ? HISTORY_PAGE_TURNS
    : Math.max(HISTORY_PAGE_TURNS, startTurn - normalizedTarget);
  return Math.min(HISTORY_JUMP_MAX_TURNS, missingTurns);
}

export function historyPageRequestBudget(
  startTurn: number,
  totalTurns: number,
  targetTurn?: number,
): { turns: number; entries?: number } {
  const turns = historyTurnsToLoad(startTurn, totalTurns, targetTurn);
  return targetTurn === undefined ? { turns } : { turns, entries: HISTORY_JUMP_MAX_ENTRIES };
}

/**
 * tl2657 跨页直达判定：目标问在当前窗口一次 prepend 预算（HISTORY_JUMP_MAX_TURNS）
 * 够不着时，线性逐页补读会按距离放大请求数与正文装载量——改走 BeforeTurn 直达页
 * （窗口替换式跳转）。够得着的目标保持既有一次 prepend，连续阅读语义不变。
 */
export function shouldJumpDirectly(startTurn: number, targetTurn: number): boolean {
  if (!Number.isFinite(startTurn) || !Number.isFinite(targetTurn)) return false;
  return startTurn - targetTurn > HISTORY_JUMP_MAX_TURNS;
}
