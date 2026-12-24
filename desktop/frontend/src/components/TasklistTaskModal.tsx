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
//
// tl2160 批2 增量：
//   第8项 body 目录导航 — view 态 md 区上方 TOC 条（ATX h1-h3；代码块内
//   # 不算，fence 跟踪在 parseTasklistOutline）；点击条目 scrollIntoView
//   定位（渲染后 DOM 标题序与 outline 序同源 ATX 解析、天然一致）。
//   第9项 态迁快捷按钮 — view 态常用态迁一键（verified/done/watching/
//   blocked，当前态不出现）+ConfirmDialog 确认；写通道与编辑保存同源
//   （saveTask=Go diff→tl.py set，护栏2 baseHash 随行），conflict/失败
//   走既有错误条契约。

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { Check, Copy, Pencil, Save, X } from "lucide-react";
import { writeClipboardText } from "./CopyButton";
import { useConfirmDialog } from "./ConfirmDialog";
import { parseTasklistOutline } from "../lib/tasklistOutline";
import { scrollBehavior } from "../lib/motion";
import type { TasklistTaskDetail, TasklistTaskSaveRequest, TasklistTaskSaveResult, TasklistVersion, TasklistWriteProbe } from "../lib/bridge";
import { useT } from "../lib/i18n";
import { TASKLIST_STATUS_DICT, TASKLIST_STATUS_KEYS, tasklistStatusLabel } from "../lib/tasklistStatus";

/** 数据通道注入缝：面板透传，harness 传 fixture。listVersions（tl2420）可选
 * ——harness fixture 未提供时目标版本下拉退化为「保留原值/未排期」两态。 */
export interface TasklistModalBindings {
  getTaskDetail(path: string, num: number): Promise<TasklistTaskDetail>;
  saveTask(req: TasklistTaskSaveRequest): Promise<TasklistTaskSaveResult>;
  listVersions?(path: string): Promise<{ path: string; hasTable: boolean; versions: TasklistVersion[] }>;
}

const MODAL_STATUSES = TASKLIST_STATUS_KEYS;
const MODAL_PRIORITIES = ["P0", "P1", "P2", "P3"] as const;

/** tl2160 第9项 — 态迁快捷按钮目标集（常用态迁一键；当前态不出现）。
 *  全部 8 态都能经编辑表单达到——这里只收最常用四个，保持 view 态头部
 *  一行放得下。 */
const QUICK_TRANSITIONS = ["verified", "done", "watching", "blocked"] as const;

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

/** 编辑器表单态（六字段全量；保存请求整体送 Go，Go diff 决定传给 tl.py 的
 * 字段——前端不做白名单裁剪，非法值由 Go 侧拒绝并回显。tl2420：targetPack
 * 排期目标包号，0=未排期；released 拒改由 tl.py stderr 透传错误条）。 */
interface EditorForm {
  title: string;
  body: string;
  status: string;
  priority: string;
  domain: string;
  targetPack: number;
}

export function TasklistTaskModal({ num, path, bindings, probe, onClose, onSaved }: TasklistTaskModalProps) {
  const t = useT();
  const [detail, setDetail] = useState<TasklistTaskDetail | null>(null);
  const [loadError, setLoadError] = useState("");
  const [mode, setMode] = useState<"view" | "edit">("view");
  const [form, setForm] = useState<EditorForm>({ title: "", body: "", status: "", priority: "", domain: "", targetPack: 0 });
  // tl2420：目标版本下拉数据源（加载失败/未注入 → 空数组，下拉退化为当前值+未排期）。
  const [versions, setVersions] = useState<TasklistVersion[]>([]);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState("");
  const [conflict, setConflict] = useState(false);
  const [copied, setCopied] = useState(false);
  const copiedTimerRef = useRef(0);
  // tl2160 第9项：态迁快捷按钮走 confirm→saveTask；复用 saving/saveError/
  // conflict 通道（与编辑保存同一错误契约）。
  const { confirm, dialog: confirmDialog } = useConfirmDialog();
  // tl2160 第8项：body 目录（ATX h1-h3；fence 内 # 不算）。
  const outline = useMemo(() => parseTasklistOutline(detail?.body ?? ""), [detail?.body]);
  const mdRef = useRef<HTMLDivElement | null>(null);

  const scrollToHeading = useCallback((index: number) => {
    const headings = mdRef.current?.querySelectorAll("h1, h2, h3");
    const target = headings?.[index];
    if (target) {
      // tl2442: 目录跳转消费减动判断——减动时直接落位（标题可见即反馈）。
      target.scrollIntoView({ block: "start", behavior: scrollBehavior() });
    }
  }, []);

  const loadDetail = useCallback(async () => {
    try {
      const d = await bindings.getTaskDetail(path, num);
      setDetail(d);
      setLoadError("");
      setForm({ title: d.title, body: d.body, status: d.status, priority: d.priority, domain: d.domain, targetPack: d.targetPack ?? 0 });
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : String(err));
    }
    // tl2420：versions 全量顺带加载（失败静默降级——下拉保留当前值+未排期）。
    if (bindings.listVersions) {
      try {
        const r = await bindings.listVersions(path);
        setVersions(r.versions);
      } catch {
        setVersions([]);
      }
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
    setForm({ title: detail.title, body: detail.body, status: detail.status, priority: detail.priority, domain: detail.domain, targetPack: detail.targetPack ?? 0 });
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
        targetPack: form.targetPack, // tl2420：排期变化走 Go diff → tl.py set --target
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
    lines.push(`- ${t("tasklist.list.col.target")}: ${detail.targetPack ? t("tasklist.cell.targetPack", { pack: detail.targetPack }) : t("tasklist.cell.targetNone")}`);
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

  // tl2160 第9项：常用态迁一键（view 态）。确认后与编辑保存同通道
  // （saveTask：护栏2 baseHash 比对 → Go diff → 只 status 变化时走
  // tl.py set——done_at 重写等语义由 tl.py 单点承载）。五字段送当前
  // 详情原值，只有 status 换目标态；成功后重读详情（新哈希）+onSaved。
  const quickTransition = useCallback(async (target: string) => {
    if (!detail || saving) return;
    const ok = await confirm({
      title: t("tasklist.detail.quick.title"),
      message: `tl${detail.num} · ${t(TASKLIST_STATUS_DICT[target])}`,
      confirmLabel: t("tasklist.detail.quick.confirm"),
      cancelLabel: t("tasklist.detail.cancel"),
    });
    if (!ok) return;
    setSaving(true);
    setSaveError("");
    setConflict(false);
    try {
      const res = await bindings.saveTask({
        path,
        num,
        baseHash: detail.hash,
        title: detail.title,
        body: detail.body,
        status: target,
        priority: detail.priority,
        domain: detail.domain,
        targetPack: detail.targetPack ?? 0, // tl2420：快捷态迁不动排期（原值送 diff）
      });
      if (res.ok) {
        setSaveError("");
        setConflict(false);
        await loadDetail();
        onSaved();
      } else {
        setSaveError(res.error);
        setConflict(res.conflict);
      }
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }, [bindings, confirm, detail, loadDetail, num, onSaved, path, saving, t]);

  return (
    <div className="tlpanel__detail-backdrop" data-testid="tl-detail" onPointerDown={onBackdropPointerDown}>
      <div className="tlpanel__detail" role="dialog" aria-modal="true" aria-label={`${t("tasklist.detail.title")} #${num}`} data-testid="tl-detail-modal">
        <div className="tlpanel__detail-head">
          <span className="tlpanel__detail-title" data-testid="tl-detail-title">
            #{num} {detail?.title ?? ""}
          </span>
          <span className="res-panel__spacer" />
          {/* tl2160 第9项：常用态迁一键（view 态；当前态不出现；护栏1
              probe 不可用时置灰）。确认框走 ConfirmDialog。 */}
          {mode === "view" && detail && (
            <>
              {QUICK_TRANSITIONS.filter((s) => s !== detail.status).map((s) => (
                <button
                  key={s}
                  type="button"
                  className="btn btn--secondary btn--sm"
                  data-testid={`tl-detail-quick-${s}`}
                  disabled={saving || editBlocked}
                  title={editBlocked ? editBlockedReason : undefined}
                  onClick={() => { void quickTransition(s); }}
                >
                  {t(TASKLIST_STATUS_DICT[s])}
                </button>
              ))}
            </>
          )}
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
                  <label className="tlpanel__detail-field">
                    <span>{t("tasklist.list.col.target")}</span>
                    {/* tl2420：目标版本下拉（0=未排期；released 包置灰=锁定）。
                        当前值不在 versions（未知包/加载失败）时保留显示为附加项。 */}
                    <select data-testid="tl-detail-f-target" value={form.targetPack}
                      onChange={(e) => setForm({ ...form, targetPack: parseInt(e.target.value, 10) || 0 })}>
                      <option value={0}>{t("tasklist.cell.targetNone")}</option>
                      {!versions.some((v) => v.pack === form.targetPack) && form.targetPack !== 0 && (
                        <option value={form.targetPack}>{t("tasklist.cell.targetPack", { pack: form.targetPack })}</option>
                      )}
                      {versions.map((v) => (
                        <option key={v.pack} value={v.pack} disabled={v.status === "released" && v.pack !== form.targetPack}>
                          {t("tasklist.cell.targetPack", { pack: v.pack })}
                          {v.status === "released" ? ` · ${v.version || t("tasklist.cell.versionPending")}` : ""}
                        </option>
                      ))}
                    </select>
                  </label>
                </div>
                <label className="tlpanel__detail-field">
                  <span>{t("tasklist.detail.body")}</span>
                  <textarea data-testid="tl-detail-f-body" rows={16} value={form.body} onChange={(e) => setForm({ ...form, body: e.target.value })} />
                </label>
              </div>
            ) : (
              <>
                {/* tl2160 第8项：body 目录（h1-h3 ≥1 条时渲染；点击滚动
                    定位——渲染 DOM 标题序与 outline 序同源 ATX 解析一致，
                    越界点击静默忽略）。 */}
                {outline.length > 0 && (
                  <nav className="tlpanel__detail-toc" data-testid="tl-detail-toc" aria-label={t("tasklist.detail.toc")}>
                    {outline.map((entry, i) => (
                      <button
                        key={`${i}-${entry.text}`}
                        type="button"
                        className={`tlpanel__toc-item tlpanel__toc-item--l${entry.level}`}
                        data-testid={`tl-detail-toc-${i}`}
                        title={entry.text}
                        onClick={() => scrollToHeading(i)}
                      >
                        {entry.text}
                      </button>
                    ))}
                  </nav>
                )}
                <div className="tlpanel__detail-meta" data-testid="tl-detail-meta">
                  <span className={`tlpanel__status tlpanel__status--${detail.status}`}>{tasklistStatusLabel(detail.status, t)}</span>
                  {detail.priority ? (
                    <span className={`tlpanel__prio tlpanel__prio--${detail.priority.trim().toLowerCase()}`}>{detail.priority}</span>
                  ) : (
                    <span className="tlpanel__prio">{t("tasklist.overview.unlabeled")}</span>
                  )}
                  <span className="tlpanel__detail-meta-item">{t("tasklist.list.col.domain")}: {detail.domain || "—"}</span>
                  {(detail.targetPack ?? 0) !== 0 && (
                    <span className="tlpanel__detail-meta-item" data-testid="tl-detail-targetpack">
                      {t("tasklist.list.col.target")}: {t("tasklist.cell.targetPack", { pack: detail.targetPack ?? 0 })}
                    </span>
                  )}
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
                <div ref={mdRef} className="tlpanel__detail-md md" data-testid="tl-detail-md">
                  {/* XSS 面：ReactMarkdown 默认（无 rehype-raw）不解析 raw HTML，
                      危险标签以文本呈现；urlTransform 清 javascript: 协议。 */}
                  <ReactMarkdown remarkPlugins={[[remarkGfm, { singleTilde: false }]]}>{detail.body || t("tasklist.detail.noBody")}</ReactMarkdown>
                </div>
              </>
            )}
          </div>
        )}
      </div>
      {/* tl2160 第9项：态迁确认框（useConfirmDialog 的 portal 渲染节点）。 */}
      {confirmDialog}
    </div>
  );
}
