// tl1911: chars→tokens 估算的唯一真相源（前端侧）。显示读数族的折算比收口到
// 这一个常量——Composer run-strip 与 useController 回合收尾快照都只经
// estimateTokensFromChars() 调用，禁止再写裸 `/ 4`。Go 压缩 meter 的同口径
// 常量在 internal/agent/compact_live.go（compactionLiveCharsPerToken）；两侧
// 由互读镜像测试钉死（本仓测试读 Go 文件，Go 测试读本文件），单侧改值即红。
// 契约正文：docs/superpowers/specs/2026-12-01-tps-dual-caliber-contract.md。
// TPS-B 换算法（双密度/BPE）时只改这里 + Go 侧常量，两侧镜像测试会强制同改。

/**
 * Characters per token for the display-side streaming estimate. Same ratio the
 * Go compaction live meter uses (compactionLiveCharsPerToken); rune-counted on
 * the Go side, UTF-16 length on this side — the ratio was calibrated against
 * the JS-side length semantics.
 */
export const CHARS_PER_TOKEN = 4;

/**
 * Convert a character count into the display-side streaming token estimate.
 * Math.round semantics (0.5 rounds up) match the previous inline `/ 4` faces;
 * non-positive or non-finite inputs clamp to 0.
 */
export function estimateTokensFromChars(chars: number): number {
  if (!Number.isFinite(chars) || chars <= 0) return 0;
  return Math.round(chars / CHARS_PER_TOKEN);
}

/**
 * Reconciliation readout comparing a streaming estimate against provider-settled
 * actual tokens (contract C3, aligned with dsh-live-token-stats).
 * Positive deltaPercent means overestimate; negative means underestimate.
 */
export interface EstimateReconciliation {
  estimatedTokens: number;
  actualTokens: number;
  deltaPercent: number;
  deltaPercentText: string;
}

/**
 * Compute the estimate-vs-actual reconciliation delta for detail surfaces
 * (e.g. TPS-D compaction card reconciliation and TPS-B accuracy checks).
 * Returns null when either side is absent or non-positive (honest degradation).
 */
export function computeEstimateReconciliation(
  estimatedTokens: number | null | undefined,
  actualTokens: number | null | undefined,
): EstimateReconciliation | null {
  if (
    typeof estimatedTokens !== "number" || !Number.isFinite(estimatedTokens) || estimatedTokens <= 0 ||
    typeof actualTokens !== "number" || !Number.isFinite(actualTokens) || actualTokens <= 0
  ) {
    return null;
  }
  const est = Math.round(estimatedTokens);
  const act = Math.round(actualTokens);
  const deltaPercent = Math.round(((est - act) / act) * 100);
  const sign = deltaPercent > 0 ? "+" : "";
  return {
    estimatedTokens: est,
    actualTokens: act,
    deltaPercent,
    deltaPercentText: `${sign}${deltaPercent}%`,
  };
}
