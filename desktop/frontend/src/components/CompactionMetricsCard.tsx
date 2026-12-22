import { useI18n } from "../lib/i18n";
import { formatTokens } from "../lib/format";
import { computeEstimateReconciliation } from "../lib/tokenEstimate";
import type { CompactionItem } from "../lib/transcriptRows";

// tl1689: 压缩卡 hover 指标卡（对标 tl1671 思考指标卡 ReasoningMetricsCard：
// 同一条 .tooltip 载体 ReactNode 直渲，不新造弹层，样式复用
// .tooltip__thoughtcard 行族）。数据取自压缩卡既有字段：
//   耗时——durationMs（tl1689 补强 Done 直带，水合卡也可用）优先，
//        回退 startedAt→endedAt 内存戳；
//   平均吞吐——tokensPerSec（seal 帧落卡，chars÷4 估算；tl1911 契约 C1 模板带 ~）；
//   折叠消息——messages；
//   摘要输出——tokens（chars÷4 估算；tl1911 契约 C1 模板带 ~）；
//   释放量——sourceTokens→projectionTokens（tl1689 补强 Done 直带）；
//   摘要输入——summaryHitTokens/summaryMissTokens（tl1689 补强 Done 直带，provider 真值不带 ~）。
// 缺数据的行整行隐藏（水合历史卡/legacy 后端只显有值行），不造 0 值噪音。
// 挂点：CompactionCard 终局卡头部按钮（终局卡才挂——pending 卡已有内联
// 实时读数，failed 卡的失败事实另有其面）。

type MetricsRow = { label: string; value: string };

/** 行可用性判定（挂点复用）：有任一可显数据行才挂 Tooltip。 */
export function compactionHasMetrics(item: CompactionItem): boolean {
  const timed = (item.durationMs ?? 0) > 0
    || Boolean(item.startedAt && item.endedAt && item.endedAt > item.startedAt);
  const released = (item.sourceTokens ?? 0) > 0 && (item.projectionTokens ?? 0) > 0;
  const input = ((item.summaryHitTokens ?? 0) + (item.summaryMissTokens ?? 0)) > 0;
  // tl2370: 计数行（计划段/实际请求/复用/整次累计）有任一数据即挂。
  const stats = item.stats;
  const hasStats = Boolean(stats && ((stats.plannedSegments ?? 0) > 0 || (stats.segmentRequests ?? 0) > 0 || (stats.mergeRequests ?? 0) > 0 || (stats.reusedSegments ?? 0) > 0));
  const sess = item.sessionStats;
  const hasSession = Boolean(sess && ((sess.plannedSegments ?? 0) > 0 || (sess.segmentRequests ?? 0) + (sess.mergeRequests ?? 0) > 0));
  return timed
    || (item.tokensPerSec ?? 0) > 0
    || (item.tokens ?? 0) > 0
    || (item.summaryOutputTokens ?? 0) > 0
    || released
    || input
    || hasStats
    || hasSession;
}

export function CompactionMetricsCard({ item }: { item: CompactionItem }) {
  const { t } = useI18n();
  const rows: MetricsRow[] = [];
  const durationMs = item.durationMs ?? 0;
  if (durationMs > 0) {
    rows.push({
      label: t("compaction.metricsDurationLabel"),
      value: t("compaction.metricsDurationValue", { s: (durationMs / 1000).toFixed(1) }),
    });
  } else if (item.startedAt && item.endedAt && item.endedAt > item.startedAt) {
    rows.push({
      label: t("compaction.metricsDurationLabel"),
      value: t("compaction.metricsDurationValue", { s: ((item.endedAt - item.startedAt) / 1000).toFixed(1) }),
    });
  }
  const tps = item.tokensPerSec ?? 0;
  if (tps > 0) {
    rows.push({ label: t("compaction.metricsTpsLabel"), value: t("compaction.metricsTpsValue", { n: tps }) });
  }
  if (item.messages > 0) {
    rows.push({ label: t("compaction.metricsMessagesLabel"), value: t("compaction.metricsMessagesValue", { n: item.messages }) });
  }
  const sourceTokens = item.sourceTokens ?? 0;
  const projectionTokens = item.projectionTokens ?? 0;
  if (sourceTokens > 0 && projectionTokens > 0) {
    rows.push({
      label: t("compaction.metricsReleasedLabel"),
      value: t("compaction.metricsReleasedValue", { from: formatTokens(sourceTokens), to: formatTokens(projectionTokens) }),
    });
  }
  const hit = item.summaryHitTokens ?? 0;
  const miss = item.summaryMissTokens ?? 0;
  if (hit + miss > 0) {
    rows.push({
      label: t("compaction.metricsInputLabel"),
      value: t("compaction.metricsInputValue", { hit: formatTokens(hit), miss: formatTokens(miss) }),
    });
  }
  const tokens = item.tokens ?? 0;
  const actualOutput = item.summaryOutputTokens ?? 0;
  const reconciled = computeEstimateReconciliation(tokens, actualOutput);
  if (reconciled) {
    rows.push({
      label: t("compaction.metricsTokensLabel"),
      value: t("compaction.metricsTokensReconciledValue", {
        est: formatTokens(reconciled.estimatedTokens),
        actual: formatTokens(reconciled.actualTokens),
        delta: reconciled.deltaPercentText,
      }),
    });
  } else if (tokens > 0) {
    rows.push({ label: t("compaction.metricsTokensLabel"), value: t("compaction.metricsTokensValue", { n: formatTokens(tokens) }) });
  } else if (actualOutput > 0) {
    rows.push({ label: t("compaction.metricsTokensLabel"), value: t("compaction.metricsTokensActualValue", { n: formatTokens(actualOutput) }) });
  }
  // tl2370: 请求计数行——数字全部来自后端事件实测（provider 层 HTTP 发送数），
  // 缺数据整行隐藏（未知≠0）；绝不据段数推算请求或费用。重试是分段/合并
  // 请求的声明子集（不是第三类）。
  const stats = item.stats;
  if (stats && ((stats.plannedSegments ?? 0) > 0 || (stats.segmentRequests ?? 0) > 0 || (stats.mergeRequests ?? 0) > 0 || (stats.reusedSegments ?? 0) > 0)) {
    if ((stats.plannedSegments ?? 0) > 0) {
      rows.push({
        label: t("compaction.metricsPlanLabel"),
        value: (stats.splitCount ?? 0) > 0
          ? t("compaction.metricsPlanSplitValue", { n: stats.plannedSegments ?? 0, splits: stats.splitCount ?? 0 })
          : t("compaction.metricsPlanValue", { n: stats.plannedSegments ?? 0 }),
      });
    }
    if ((stats.segmentRequests ?? 0) > 0 || (stats.mergeRequests ?? 0) > 0) {
      const retry = stats.retryRequests ?? 0;
      rows.push({
        label: t("compaction.metricsRequestsLabel"),
        value: retry > 0
          ? t("compaction.metricsRequestsRetryValue", { seg: stats.segmentRequests ?? 0, merge: stats.mergeRequests ?? 0, retry })
          : t("compaction.metricsRequestsValue", { seg: stats.segmentRequests ?? 0, merge: stats.mergeRequests ?? 0 }),
      });
    }
    if ((stats.reusedSegments ?? 0) > 0) {
      rows.push({ label: t("compaction.metricsReusedLabel"), value: t("compaction.metricsReusedValue", { n: stats.reusedSegments ?? 0 }) });
    }
  }
  const sess = item.sessionStats;
  if (sess) {
    const sessReqs = (sess.segmentRequests ?? 0) + (sess.mergeRequests ?? 0);
    if ((sess.plannedSegments ?? 0) > 0 || sessReqs > 0) {
      rows.push({ label: t("compaction.metricsSessionLabel"), value: t("compaction.metricsSessionValue", { segs: sess.plannedSegments ?? 0, reqs: sessReqs }) });
    }
  }
  if (rows.length === 0) return null;
  return (
    <span className="tooltip__thoughtcard">
      {rows.map((row) => (
        <span className="tooltip__thoughtcard-row" key={row.label}>
          <span className="tooltip__thoughtcard-label">{row.label}</span>
          <span className="tooltip__thoughtcard-value">{row.value}</span>
        </span>
      ))}
    </span>
  );
}
