import { AlertTriangle } from "lucide-react";
import { useI18n } from "../lib/i18n";
import type { SessionCheckpointDriftInfo } from "../lib/types";

// tl2024 — checkpoint 外部改动漂移提示（读侧防线，方案 A：只提示不阻断）。
//
// 触发链：load 时 agent 检测器判中（.jsonl checkpoint 与权威事件日志重放
// 不一致且 checkpoint mtime 更新 = 手工合并/编辑器/同步工具改过 checkpoint
// 而 events.jsonl 未动，2026-12-04 15:03 现场）→ Controller meta push →
// 本横幅。文案给出路（错误文案的「下一步」必须已存在）：会话合并规程
// （docs-site/troubleshooting/session-merge.md，应用内文档）或版本管理
// 面板。非阻断：会话照常打开（权威源内容），下一次保存的重物化行为不变。
// 无 drift（meta 无字段/检测关）时返回 null——默认视图零改动。

const COPY = {
  en: {
    title: "Checkpoint edited outside the app",
    detail: (d: SessionCheckpointDriftInfo) =>
      `The .jsonl checkpoint holds ${d.checkpointMessages} messages but the authoritative event log replays to ${d.replayMessages}, and the checkpoint's file time is newer. It may be a hand merge or an external edit — the next save re-materializes the checkpoint from the event log and would overwrite it. Follow the session-merge runbook (merge the .jsonl, then move events.jsonl away and restart) or use the version-management panel; nothing has been changed yet.`,
  },
  zh: {
    title: "检测到 checkpoint 被应用外改动",
    detail: (d: SessionCheckpointDriftInfo) =>
      `.jsonl checkpoint 现有 ${d.checkpointMessages} 条消息，与权威事件日志的重放结果（${d.replayMessages} 条）不一致，且 checkpoint 文件时间更新——可能是手工合并或外部改动。下一次保存会用事件日志内容重写 checkpoint 并覆盖它（尚未发生任何改动）。请按会话合并规程处理（合并 .jsonl 后把 events.jsonl 改名移走再重启），或走版本管理面板。`,
  },
  "zh-TW": {
    title: "偵測到 checkpoint 被應用外變更",
    detail: (d: SessionCheckpointDriftInfo) =>
      `.jsonl checkpoint 現有 ${d.checkpointMessages} 條訊息，與權威事件日誌的重放結果（${d.replayMessages} 條）不一致，且 checkpoint 檔案時間更新——可能是手工合併或外部變更。下一次儲存會用事件日誌內容重寫 checkpoint 並覆寫它（尚未發生任何變更）。請按會話合併規程處理（合併 .jsonl 後把 events.jsonl 改名移走再重啟），或走版本管理面板。`,
  },
} as const;

export function CheckpointDriftBanner({ drift }: { drift?: SessionCheckpointDriftInfo }) {
  const { locale } = useI18n();
  if (!drift) return null;
  const t = COPY[locale];
  return (
    <section className="composer-guidance-shelf" role="status" aria-label={t.title}>
      <div className="banner banner--warning">
        <AlertTriangle size={17} aria-hidden="true" />
        <span className="banner__msg">
          <strong>{t.title}</strong>{" "}
          <span>{t.detail(drift)}</span>
        </span>
      </div>
    </section>
  );
}
