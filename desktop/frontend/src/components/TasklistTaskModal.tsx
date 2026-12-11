// tl2159 批1 — 任务详情弹窗：body md 渲染 + 编辑保存（写通道走 Go 侧
// tl.py 子进程）+ 复制全文 + 元数据/notes 时间线一屏展示。
//
// 渲染安全（XSS）：ReactMarkdown 默认不解析 raw HTML（无 rehype-raw）——
// body 里的 <script>/<img onerror> 恒以纯文本呈现，永不执行；URL 属性走
// react-markdown 内建 defaultUrlTransform（javascript: 等危险协议清空）。
// 破坏即红对偶钉在 tl2159-tasklist-detail-modal.test.tsx（含危险标签的
// body 渲染后断言零 script/iframe/onerror 元素 + 危险标记仍在文本里可读）。
//
// 三护栏 UI 契约（与 tasklist_write.go 对偶）：
//   护栏1 probe.available=false → 编辑按钮置灰（title 携带原因），只读降级；
//   护栏2 conflict=true → 错误条提示「已被外部修改」，编辑器内容原样保留；
//   护栏3 ok=false → 错误条展示 stderr 原文，编辑器内容原样保留可重试。
//
// 复制全文 = 元数据 + body 的 markdown 全文（writeClipboardText 三级通道，
// CopyButton 同款）。

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { Check, Copy, Pencil, Save, X } from "lucide-react";
import { writeClipboardText } from "./CopyButton";
import type { TasklistTaskDetail, TasklistTaskSaveRequest, TasklistTaskSaveResult, TasklistWriteProbe } from "../lib/bridge";
import { useT } from "../lib/i18n";
import { TASKLIST_STATUS_KEYS, tasklistStatusLabel } from "../lib/tasklistStatus";

/** 数据通道注入缝：面板透传，harness 传 fixture。 */
export interface TasklistModalBindings {
  getTaskDetail(path: string, num: number): Promise<TasklistTaskDetail>;
  saveTask(req: TasklistTaskSaveRequest): Promise<TasklistTaskSaveResult>;
}

const MODAL_STATUSES = TASKLIST_STATUS_KEYS;
const MODAL_PRIORITIES = ["P0", "P1", "P2", "P3"] as const;

interface TasklistTaskModalProps {
  num: number;
  path: string;
  bindings: TasklistModalBindings;
  /** 护栏1 探测结果（面板加载时探测；available=false 编辑置灰）。 */
  probe: TasklistWriteProbe | null;
  onClose: () => void;
  /** 保存成功后回调（面板重拉总览+列表，批次内刷新可见化）。 */
  onSaved: () => void;
}

/** 编辑器表单态（五字段全量；保存请求整体送 Go，Go diff 决定传给 tl.py 的
 * 字段——前端不做白名单裁剪，非法值由 Go 侧拒绝并回显）。 */
interface EditorForm {
  title: string;
  body: string;
  status: string;
  priority: string;
  domain: string;
}

export function TasklistTaskModal({ num, path, bindings, probe, onClose, onSaved }: TasklistTaskModalProps) {
  const t = useT();
  const [detail, setDetail] = useState<TasklistTaskDetail | null>(null);
  const [loadError, setLoadError] = useState("");
  const [mode, setMode] = useState<"view" | "edit">("view");
  const [form, setForm] = useState<EditorForm>({ title: "", body: "", status: "", priority: "", domain: "" });
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState("");
  const [conflict, setConflict] = useState(false);
  const [copied, setCopied] = useState(false);
  const copiedTimerRef = useRef(0);

  const loadDetail = useCallback(async () => {
    try {
      const d = await bindings.getTaskDetail(path, num);
      setDetail(d);
      setLoadError("");
      setForm({ title: d.title, body: d.body, status: d.status, priority: d.priority, domain: d.domain });
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : String(err));
    }
  }, [bindings, path, num]);

  useEffect(() => {
    void loadDetail();
    return () => {
      if (copiedTimerRef.current) window.clearTimeout(copiedTimerRef.current);
    };
  }, [loadDetail]);

  // Esc 只关弹窗：捕获级监听先于面板的 bubble 级处理器执行，
  // stopImmediatePropagation 把本次事件从 document 的监听清单里截断——
  // 面板处理器（同节点 bubble）不再收到该事件；配合面板侧 detailNumRef
  // 判空双保险，杜绝「先关弹窗 ref 已置空、面板处理器随后读到 null 连面板
  // 一起关」的叠关时序。
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopImmediatePropagation();
        onClose();
      }
    };
    document.addEventListener("keydown", onKey, true);
    return () => document.removeEventListener("keydown", onKey, true);
  }, [onClose]);

  const onBackdropPointerDown = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      if (e.target === e.currentTarget) onClose();
    },
    [onClose],
  );

  const startEdit = useCallback(() => {
    if (!detail) return;
    setForm({ title: detail.title, body: detail.body, status: detail.status, priority: detail.priority, domain: detail.domain });
    setSaveError("");
    setConflict(false);
    setMode("edit");
  }, [detail]);

  const cancelEdit = useCallback(() => {
    setMode("view");
    setSaveError("");
    setConflict(false);
  }, []);

  const save = useCallback(async () => {
    if (!detail || saving) return;
    setSaving(true);
    setSaveError("");
    setConflict(false);
    try {
      const res = await bindings.saveTask({
        path,
        num,
        baseHash: detail.hash, // 护栏2：弹窗加载时的内容哈希，Go 重读比对
        title: form.title,
        body: form.body,
        status: form.status,
        priority: form.priority,
        domain: form.domain,
      });
      if (res.ok) {
        setMode("view");
        setSaveError("");
        setConflict(false);
        await loadDetail(); // 重读拿新哈希+新 body（续编辑不再误报冲突）
        onSaved();
      } else {
        // 护栏2/3：错误条展示（conflict 专属文案），编辑器内容原样保留。
        setSaveError(res.error);
        setConflict(res.conflict);
      }
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }, [bindings, detail, form, num, onSaved, path, saving, loadDetail]);

  // 复制全文 = 元数据 + body 的 markdown 全文（验收 3）。
  const fullText = useMemo(() => {
    if (!detail) return "";
    const lines: string[] = [`# tl${detail.num} ${detail.title}`, ""];
    lines.push(`- ${t("tasklist.list.col.status")}: ${detail.status}`);
    lines.push(`- ${t("tasklist.list.col.priority")}: ${detail.priority || "—"}`);
    lines.push(`- ${t("tasklist.list.col.domain")}: ${detail.domain || "—"}`);
    lines.push(`- ${t("tasklist.detail.created")}: ${detail.createdAt || "—"}`);
    lines.push(`- ${t("tasklist.detail.done")}: ${detail.doneAt || "—"}`);
    if (detail.commitRef) lines.push(`- ${t("tasklist.detail.commitRef")}: ${detail.commitRef}`);
    if (detail.leftover) lines.push(`- ${t("tasklist.list.note.leftover", { note: detail.leftover })}`);
    if (detail.blockReason) lines.push(`- ${t("tasklist.list.note.blocked", { note: detail.blockReason })}`);
    lines.push("", detail.body || "");
    return lines.join("\n");
  }, [detail, t]);

  const copyFullText = useCallback(async () => {
    if (!detail) return;
    try {
      await writeClipboardText(fullText);
      setCopied(true);
      if (copiedTimerRef.current) window.clearTimeout(copiedTimerRef.current);
      copiedTimerRef.current = window.setTimeout(() => setCopied(false), 1600);
    } catch {
      setCopied(false);
    }
  }, [detail, fullText]);

  const editBlocked = probe !== null && !probe.available;
  const editBlockedReason = probe?.reason || "";

  return (
    <div className="tlpanel__detail-backdrop" data-testid="tl-detail" onPointerDown={onBackdropPointerDown}>
      <div className="tlpanel__detail" role="dialog" aria-modal="true" aria-label={`${t("tasklist.detail.title")} #${num}`} data-testid="tl-detail-modal">
        <div className="tlpanel__detail-head">
          <span className="tlpanel__detail-title" data-testid="tl-detail-title">
            #{num} {detail?.title ?? ""}
          </span>
          <span className="res-panel__spacer" />
          {mode === "view" && (
            <>
              <button type="button" className="btn btn--secondary btn--sm" data-testid="tl-detail-copy" onClick={() => { void copyFullText(); }}>
                {copied ? <Check size={13} /> : <Copy size={13} />}
                {copied ? t("tasklist.detail.copied") : t("tasklist.detail.copy")}
              </button>
              <button
                type="button"
                className="btn btn--secondary btn--sm"
                data-testid="tl-detail-edit"
                disabled={!detail || editBlocked}
                title={editBlocked ? editBlockedReason : undefined}
                data-edit-disabled-reason={editBlocked ? editBlockedReason : undefined}
                onClick={startEdit}
              >
                <Pencil size={13} />
                {t("tasklist.detail.edit")}
              </button>
            </>
          )}
          {mode === "edit" && (
            <>
              <button type="button" className="btn btn--primary btn--sm" data-testid="tl-detail-save" disabled={saving} onClick={() => { void save(); }}>
                <Save size={13} />
                {t("tasklist.detail.save")}
              </button>
              <button type="button" className="btn btn--secondary btn--sm" data-testid="tl-detail-cancel" disabled={saving} onClick={cancelEdit}>
                <X size={13} />
                {t("tasklist.detail.cancel")}
              </button>
            </>
          )}
          <button type="button" className="palette__esc" onClick={onClose} aria-label={t("tasklist.close")} data-testid="tl-detail-close">
            <X size={13} />
          </button>
        </div>

        {loadError && (
          <p className="settings-field__hint-line tlpanel__error-reason" role="alert" data-testid="tl-detail-load-error">{loadError}</p>
        )}

        {saveError && (
          <div
            className="tlpanel__detail-saveerror"
            role="alert"
            data-testid="tl-detail-error"
            data-conflict={conflict ? "true" : undefined}
          >
            <p className="tlpanel__error-reason">
              {conflict ? `${t("tasklist.detail.conflict")} ${saveError}` : saveError}
            </p>
          </div>
        )}

        {detail && (
          <div className="tlpanel__detail-body">
            {mode === "edit" ? (
              <div className="tlpanel__detail-form" data-testid="tl-detail-form">
                <label className="tlpanel__detail-field">
                  <span>{t("tasklist.list.col.title")}</span>
                  <input data-testid="tl-detail-f-title" value={form.title} onChange={(e) => setForm({ ...form, title: e.target.value })} />
                </label>
                <div className="tlpanel__detail-fieldrow">
                  <label className="tlpanel__detail-field">
                    <span>{t("tasklist.list.col.status")}</span>
                    <select data-testid="tl-detail-f-status" value={form.status} onChange={(e) => setForm({ ...form, status: e.target.value })}>
                      {MODAL_STATUSES.map((s) => (
                        <option key={s} value={s}>{s}</option>
                      ))}
                    </select>
                  </label>
                  <label className="tlpanel__detail-field">
                    <span>{t("tasklist.list.col.priority")}</span>
                    <select data-testid="tl-detail-f-prio" value={form.priority} onChange={(e) => setForm({ ...form, priority: e.target.value })}>
                      <option value="">{t("tasklist.overview.unlabeled")}</option>
                      {MODAL_PRIORITIES.map((p) => (
                        <option key={p} value={p}>{p}</option>
                      ))}
                    </select>
                  </label>
                  <label className="tlpanel__detail-field">
                    <span>{t("tasklist.list.col.domain")}</span>
                    <input data-testid="tl-detail-f-domain" value={form.domain} onChange={(e) => setForm({ ...form, domain: e.target.value })} />
                  </label>
                </div>
                <label className="tlpanel__detail-field">
                  <span>{t("tasklist.detail.body")}</span>
                  <textarea data-testid="tl-detail-f-body" rows={16} value={form.body} onChange={(e) => setForm({ ...form, body: e.target.value })} />
                </label>
              </div>
            ) : (
              <>
                <div className="tlpanel__detail-meta" data-testid="tl-detail-meta">
                  <span className={`tlpanel__status tlpanel__status--${detail.status}`}>{tasklistStatusLabel(detail.status, t)}</span>
                  {detail.priority ? (
                    <span className={`tlpanel__prio tlpanel__prio--${detail.priority.trim().toLowerCase()}`}>{detail.priority}</span>
                  ) : (
                    <span className="tlpanel__prio">{t("tasklist.overview.unlabeled")}</span>
                  )}
                  <span className="tlpanel__detail-meta-item">{t("tasklist.list.col.domain")}: {detail.domain || "—"}</span>
                  <span className="tlpanel__detail-meta-item">{t("tasklist.detail.created")}: {detail.createdAt || "—"}</span>
                  <span className="tlpanel__detail-meta-item">{t("tasklist.detail.done")}: {detail.doneAt || "—"}</span>
                  {detail.commitRef && (
                    <span className="tlpanel__detail-meta-item" data-testid="tl-detail-commitref">{t("tasklist.detail.commitRef")}: {detail.commitRef}</span>
                  )}
                  {detail.leftover && <span className="tlpanel__detail-meta-item">{t("tasklist.list.note.leftover", { note: detail.leftover })}</span>}
                  {detail.blockReason && <span className="tlpanel__detail-meta-item">{t("tasklist.list.note.blocked", { note: detail.blockReason })}</span>}
                </div>
                {detail.timeline.length > 0 && (
                  <div className="tlpanel__detail-timeline" data-testid="tl-detail-timeline">
                    <span className="tlpanel__detail-section-label">{t("tasklist.detail.timeline")}</span>
                    {detail.timeline.map((e, i) => (
                      <div className="tlpanel__detail-timeline-row" key={`${e.at}-${i}`} data-testid="tl-detail-timeline-row">
                        <span className="tlpanel__detail-timeline-at">{e.at}</span>
                        <span className="tlpanel__detail-timeline-field">{e.field}</span>
                        <span className="tlpanel__detail-timeline-change">{e.from || "—"} → {e.to || "—"}</span>
                      </div>
                    ))}
                  </div>
                )}
                <div className="tlpanel__detail-md md" data-testid="tl-detail-md">
                  {/* XSS 面：ReactMarkdown 默认（无 rehype-raw）不解析 raw HTML，
                      危险标签以文本呈现；urlTransform 清 javascript: 协议。 */}
                  <ReactMarkdown remarkPlugins={[[remarkGfm, { singleTilde: false }]]}>{detail.body || t("tasklist.detail.noBody")}</ReactMarkdown>
                </div>
              </>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
