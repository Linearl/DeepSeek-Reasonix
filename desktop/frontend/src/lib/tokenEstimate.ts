// tl1911 / tl1913: 流式显示读数 tokens 估算的唯一真相源（前端侧）。
// tl1913（TPS-B 一级）：由粗粒 ÷4 升级为双密度字符折算（ASCII 0.3 / CJK 0.6
// token/char，零依赖零资产，对齐竞品 better-er/dsh-live-token-stats density
// 回退口径：逐段保留未取整浮点值累加，展示时统一取整，避免按 chunk 截断漂移）。
// Composer run-strip 与 useController 回合收尾快照都只经本模块调用，禁止裸写
// `/ 4` 或内联系数。Go 压缩 meter 同口径常量在 internal/agent/compact_live.go
// （compactionLiveASCIITokensPerChar / compactionLiveCJKTokensPerChar）；两侧由
// 互读镜像测试钉死（本仓测试读 Go 文件，Go 测试读本文件），单侧改值即红。
//
// 工具调用偏差口径（tl1913 对齐 dsh-live-token-stats 实测）：
// 服务端官方计费模板在工具调用时会额外计入模板与 call id 开销（竞品实测单工具
// 约 +40~60 token、双工具约 +70~80 token）。前端 run-strip 通过 turnArgChars 将
// 流式工具参数计入分子（不伪造模板开销），并在 composer.runStripEstimateHint 中
// 明示该偏差；请求结算后由 provider usage 实际值校准。
// 契约正文：docs/superpowers/specs/2026-12-01-tps-dual-caliber-contract.md。

/**
 * Dual-density token-per-character weights for the display-side streaming
 * estimate (tl1913 / TPS-B Level 1). Must match Go's compaction live meter
 * (`compactionLiveASCIITokensPerChar` / `compactionLiveCJKTokensPerChar` in
 * `internal/agent/compact_live.go`); bidirectional cross-language drift tests
 * fail immediately if either side changes alone.
 */
export const ASCII_TOKENS_PER_CHAR = 0.3;
export const CJK_TOKENS_PER_CHAR = 0.6;

/**
 * IEEE-754 safety epsilon when rounding exact tenths (`0.3 * a + 0.6 * b`),
 * preventing representation drift like `3 * 0.3 + 0.6 = 1.4999999999999998` from
 * mis-rounding at half-integer or integer boundaries.
 */
const FLOAT_EPSILON = 1e-9;

/**
 * Classify whether a Unicode scalar value (code point) belongs to CJK blocks
 * (Han ideographs, CJK symbols/punctuation, Hiragana/Katakana, Hangul syllables,
 * compatibility ideographs, and fullwidth forms such as Chinese `，！？：；（）`).
 * Must stay identical to `isCJKCodePoint` in `internal/agent/compact_live.go`.
 */
export function isCJKCodePoint(cp: number): boolean {
  return (
    (cp >= 0x4e00 && cp <= 0x9fff) || // CJK Unified Ideographs
    (cp >= 0x3400 && cp <= 0x4dbf) || // CJK Unified Ideographs Extension A
    (cp >= 0x3000 && cp <= 0x30ff) || // CJK Symbols/Punctuation + Hiragana + Katakana
    (cp >= 0xac00 && cp <= 0xd7af) || // Hangul Syllables
    (cp >= 0xf900 && cp <= 0xfaff) || // CJK Compatibility Ideographs
    (cp >= 0xff00 && cp <= 0xffef) || // Halfwidth & Fullwidth Forms
    (cp >= 0x20000 && cp <= 0x2fa1f)  // CJK Extensions B..F + Compatibility Supplement
  );
}

/**
 * Count non-CJK (ASCII/Latin/symbols) and CJK Unicode code points in `text`.
 * Iterates code points (not UTF-16 code units) so surrogate pairs outside the
 * BMP match Go's `for _, r := range text` 1-to-1.
 */
export function countDualDensityChars(text: string): { asciiChars: number; cjkChars: number } {
  let asciiChars = 0;
  let cjkChars = 0;
  for (let i = 0; i < text.length; ) {
    const cp = text.codePointAt(i)!;
    if (isCJKCodePoint(cp)) {
      cjkChars += 1;
    } else {
      asciiChars += 1;
    }
    i += cp > 0xffff ? 2 : 1;
  }
  return { asciiChars, cjkChars };
}

/**
 * Compute the unrounded dual-density token estimate for `text`.
 * Keeping the unrounded value during incremental accumulation ensures streaming
 * chunk-by-chunk sums match one-shot estimation of the concatenated string.
 */
export function estimateRawTokensFromText(text: string): number {
  if (!text) return 0;
  const { asciiChars, cjkChars } = countDualDensityChars(text);
  return asciiChars * ASCII_TOKENS_PER_CHAR + cjkChars * CJK_TOKENS_PER_CHAR;
}

/**
 * Compute the unrounded token estimate when only a character count is available
 * (e.g. `turnArgChars` for streaming JSON tool arguments, which are predominantly
 * ASCII syntax/keys). Uses `ASCII_TOKENS_PER_CHAR`.
 */
export function estimateRawTokensFromChars(chars: number): number {
  if (!Number.isFinite(chars) || chars <= 0) return 0;
  return chars * ASCII_TOKENS_PER_CHAR;
}

/**
 * Round an accumulated unrounded token estimate to a display-ready non-negative
 * integer (half-up with IEEE-754 epsilon guard).
 */
export function roundEstimatedTokens(rawTokens: number): number {
  if (!Number.isFinite(rawTokens) || rawTokens <= 0) return 0;
  return Math.round(rawTokens + FLOAT_EPSILON);
}

/**
 * Estimate integer tokens directly from text via dual-density weights.
 */
export function estimateTokensFromText(text: string): number {
  return roundEstimatedTokens(estimateRawTokensFromText(text));
}

/**
 * Convert a character count (without text content, e.g. streaming JSON tool-arg
 * length) into the display-side streaming token estimate using the ASCII weight.
 */
export function estimateTokensFromChars(chars: number): number {
  return roundEstimatedTokens(estimateRawTokensFromChars(chars));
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
