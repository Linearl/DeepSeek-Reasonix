import { useCallback, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ProviderDialog } from "../../../components/ProviderDialog";
import { reportFrontendLog } from "../../../lib/frontendLog";
import type { TaskCardReceipt } from "../../../lib/heartbeatReceipt";
import { useManagementT } from "../../../lib/managementLocale";
import { automationTaskChanges, useAutomationDraftStore } from "../../../store/automationDrafts";
import { heartbeatGetTask, heartbeatUpdateTask, type HeartbeatDetail } from "./heartbeat.bridge";
import { useHeartbeatT } from "./heartbeat.i18n";
import { TaskEditor } from "./HeartbeatTaskEditor";
import "./heartbeat.css";
import "./heartbeatReceipt.css";

const drafts = useAutomationDraftStore.getState;

function taskFailure(error: unknown, saving: boolean) {
  const message = String(error);
  if (message.includes("heartbeat task missing or replaced")) return "heartbeat.cardMissing";
  if (message.includes("heartbeat task read-only")) return "heartbeat.cardReadOnly";
  if (message.includes("heartbeat config changed concurrently")) return "heartbeat.cardStale";
  if (saving && /field "|invalid heartbeat task changes|topicId/.test(message)) return "heartbeat.cardInvalid";
  return saving ? "heartbeat.cardSaveFailed" : "heartbeat.cardUnavailable";
}

export default function HeartbeatTaskDialog({ receipt, onClose }: { receipt: TaskCardReceipt; onClose: () => void }) {
  const t = useHeartbeatT();
  const m = useManagementT();
  const target = useMemo(() => ({ id: receipt.taskId, createdAt: receipt.createdAt }), [receipt.taskId, receipt.createdAt]);
  const entry = useAutomationDraftStore((state) => state.entries[target.id]);
  const [detail, setDetail] = useState<HeartbeatDetail>();
  const [failure, setFailure] = useState<ReturnType<typeof taskFailure>>();
  const generation = useRef(0);
  const pending = useRef<number | null>(null);
  const body = useRef<HTMLDivElement>(null);

  const load = useCallback(async () => {
    const request = ++generation.current;
    setDetail(undefined);
    setFailure(undefined);
    try {
      // Skip a mount superseded by StrictMode replay or an immediate close.
      await Promise.resolve();
      if (request !== generation.current) return;
      const view = await heartbeatGetTask(target);
      if (request !== generation.current) return;
      if (view.revision < receipt.revision) throw new Error("heartbeat config changed concurrently");
      if (!drafts().reconcileOne(view.task, view.revision)) throw new Error("heartbeat task unavailable");
      setDetail(view);
    } catch (error) {
      if (request !== generation.current) return;
      const reason = taskFailure(error, false);
      reportFrontendLog("heartbeat-card", "task read failed", reason, "warn");
      setFailure(reason);
    }
  }, [target, receipt.revision]);

  useLayoutEffect(() => {
    body.current?.focus({ preventScroll: true });
    void load();
    return () => {
      generation.current++;
      if (pending.current !== null) drafts().settle(target.id, pending.current, true);
      pending.current = null;
    };
  }, [load, target]);
  useLayoutEffect(() => {
    if (detail) body.current?.querySelector<HTMLInputElement>(".heartbeat-editor__title")?.focus({ preventScroll: true });
  }, [detail?.task.id]);

  const blocked = detail?.readOnly || (failure && failure !== "heartbeat.cardInvalid");
  const save = async (toggle: boolean) => {
    const current = drafts().entries[target.id];
    if (!detail || blocked || !current?.baseline || current.missing || current.conflicts.length || current.busy
      || current.baseline.createdAt !== target.createdAt || current.draft.id !== target.id) return false;
    const changes = toggle ? { enabled: !detail.task.enabled } : automationTaskChanges(current);
    if (!Object.keys(changes).length) return false;
    const version = drafts().begin(target.id);
    if (version === null) return false;
    const request = generation.current;
    pending.current = version;
    const active = () => request === generation.current && pending.current === version;
    try {
      const saved = await heartbeatUpdateTask(target, detail, changes, active);
      if (!saved || !active()) return false;
      if (toggle) drafts().settle(target.id, version, true);
      else drafts().finish(target.id, version, saved.task);
      drafts().reconcileOne(saved.task, saved.revision);
      setDetail(saved);
      setFailure(undefined);
      return true;
    } catch (error) {
      if (!active()) return false;
      drafts().settle(target.id, version, false);
      const reason = taskFailure(error, true);
      reportFrontendLog("heartbeat-card", "task update failed", reason, "warn");
      setFailure(reason);
      return false;
    } finally {
      if (active()) pending.current = null;
    }
  };

  const bound = entry?.baseline?.createdAt === target.createdAt && entry.draft.id === target.id;
  const problem = failure ?? (detail && !bound ? "heartbeat.cardMissing" : detail?.readOnly ? "heartbeat.cardReadOnly" : undefined);
  return <ProviderDialog title={t("heartbeat.detailTitle")} onClose={onClose}>
    <div className="heartbeat-task-dialog" ref={body} tabIndex={-1}>
      {!detail && !problem && <div role="status">{m("loading")}</div>}
      {problem && <div role="alert" className="management-notice">
        {t(problem)}
        {problem !== "heartbeat.cardMissing" && problem !== "heartbeat.cardInvalid" && (
          <button type="button" className="btn btn--small" onClick={() => void load()}>
            {detail ? m("reloadTask") : m("retry")}
          </button>
        )}
      </div>}
      {detail && bound && problem !== "heartbeat.cardMissing" && <TaskEditor single readOnly={Boolean(blocked)} task={detail.task}
        onCloseDetail={onClose} onDiscard={() => drafts().discard(target.id)}
        onSave={() => save(false)} onToggleEnabled={() => save(true)} />}
    </div>
  </ProviderDialog>;
}
