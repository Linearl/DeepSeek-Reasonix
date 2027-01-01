import { useManagementT } from "../../../lib/managementLocale";
import { automationDraftDirty, automationTaskChanges, useAutomationDraftStore } from "../../../store/automationDrafts";
import { Fragment, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { Check, ChevronsUpDown, CirclePause, Play, Trash2, X } from "lucide-react";
import { Tooltip } from "../../../components/Tooltip";
import { app } from "../../../lib/bridge";
import { formatModelNameOnly } from "../../../lib/modelRefLabel";
import { providerDisplayLabel } from "../../../lib/providerLabel";
import type { WorkspaceView } from "../../../lib/types";
import { CycleEditor } from "./HeartbeatCycleEditor";
import { HeartbeatSessionPicker } from "./HeartbeatSessionPicker";
import { emptySessionDirectory, heartbeatBoundTopicLabel, type HeartbeatSessionDirectory } from "./heartbeat.directory";
import { CirclePlaySolid, mergeEngineRunState } from "./HeartbeatShared";
import { useHeartbeatT } from "./heartbeat.i18n";
import { changeHeartbeatFrequency, describeCron, formatCronNext, formatRelativeTime, heartbeatNextRunAt, isCronExpr, type HeartbeatApprovalMode, type HeartbeatFrequencyType } from "./heartbeat.presentation";
import type { HeartbeatRun, HeartbeatTask } from "./heartbeat.types";

function normalizeMode(mode: "ask" | "auto" | "yolo" | undefined): "ask" | "auto" | "yolo" {
  if (mode === "ask" || mode === "auto" || mode === "yolo") return mode;
  return "yolo"; // default
}

export function TaskEditor({
  task,
  single = false, readOnly = false,
  onSave,
  onDelete,
  onCloseDetail,
  onDirtyChange,
  onOpenTopic,
  onTrigger, onDiscard, onToggleEnabled, onSaveAsNew,
  globalApprovalDefault = "",
  sessionDirectory = emptySessionDirectory,
  globalScopeLabel = "Global",
}: {
  onDiscard?: () => void;
  onToggleEnabled?: () => Promise<boolean>;
  onSaveAsNew?: (task: HeartbeatTask) => Promise<boolean>;
  task: HeartbeatTask;
  onSave: (t: HeartbeatTask) => Promise<boolean>;
  single?: boolean;
  readOnly?: boolean;
  onDelete?: () => Promise<boolean>;
  onCloseDetail: () => void;
  onDirtyChange?: (dirty: boolean) => void;
  onOpenTopic?: (scope: string, workspaceRoot: string, topicId: string) => void;
  onTrigger?: (id: string) => void;
  // tl 1142：全局默认审批模式（设置→默认工具审批模式），空串=尚未读到。
  // 仅用于新建草稿的 auto 降级提示，不参与保存。
  globalApprovalDefault?: HeartbeatApprovalMode | "";
  // tl1851 ①/②: the panel's session directory — resolves「项目名-会话名」
  // for the bound-conversation displays and follows renames via refetch.
  sessionDirectory?: HeartbeatSessionDirectory;
  globalScopeLabel?: string;
}) {
  const t = useHeartbeatT();
  const m = useManagementT();
  const entry = useAutomationDraftStore((state) => state.entries[task.id]);
  const managed = Boolean(onDiscard);
  const [localTab, setLocalTab] = useState<"configuration" | "history">("configuration");
  const tab = single ? "configuration" : managed ? entry?.tab ?? "configuration" : localTab;
  const Advanced = single ? "details" : Fragment;
  const [loadOptions, setLoadOptions] = useState(!single);
  const setTab = (value: "configuration" | "history") => managed ? useAutomationDraftStore.getState().ui(task.id, { tab: value }) : setLocalTab(value);
  const titleRef = useRef<HTMLInputElement>(null);
  const [workspaces, setWorkspaces] = useState<WorkspaceView[]>([]);
  const [projectOpen, setProjectOpen] = useState(false);
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const [localSaving, setSaving] = useState(false);
  const saving = localSaving || (managed && Boolean(entry?.busy));
  const blocked = saving || readOnly || Boolean(single && (entry?.missing || entry?.conflicts.length));
  const [saveError, setSaveError] = useState(false);
  const [frequencyError, setFrequencyError] = useState(false);
  const projectRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!single) app.ListWorkspaces().then((list) => setWorkspaces(list ?? [])).catch(() => {});
  }, [single]);

  useEffect(() => {
    if (!projectOpen) return;
    const close = (e: MouseEvent) => {
      if (projectRef.current && !projectRef.current.contains(e.target as Node)) {
        setProjectOpen(false);
      }
    };
    document.addEventListener("click", close);
    return () => document.removeEventListener("click", close);
  }, [projectOpen]);

  const [localDraft, setLocalDraft] = useState(task);
  const draft = managed && entry ? entry.draft : localDraft;
  const setDraft = useCallback((update: HeartbeatTask | ((task: HeartbeatTask) => HeartbeatTask)) => {
    if (managed) useAutomationDraftStore.getState().edit(task.id, (current) => typeof update === "function" ? update(current) : update);
    else setLocalDraft(update);
  }, [managed, task.id]);
  const initialTaskRef = useRef(task);
  // Preserve a locally picked binding across engine-side topic advances.
  const initialTopicIdRef = useRef(task.topicId);
  // 保存后父组件 setEditing({...task}) 传入新引用，同步基线使 isDirty
  // 复位（保存按钮与 dirtyRef 不再保持脏状态）。
  useEffect(() => {
    initialTaskRef.current = task;
  }, [task]);
  // TriggerNow advances run state without replacing the draft.
  useEffect(() => {
    if (managed) return;
    setDraft((current) => {
      const merged = mergeEngineRunState({ ...current, enabled: task.enabled }, task);
      if (current.topicId && current.topicId !== initialTopicIdRef.current) {
        merged.topicId = current.topicId;
      }
      return merged;
    });
  }, [managed, setDraft, task.enabled, task.lastRunAt, task.runHistory, task.topicId, task.runsUsed]);
  const isNew = managed ? !entry?.baseline : !task.createdAt;
  const isDirty = single && entry ? Object.keys(automationTaskChanges(entry)).length > 0
    : managed && entry ? automationDraftDirty(entry) : draft.title !== initialTaskRef.current.title
    || draft.prompt !== initialTaskRef.current.prompt
    || draft.interval !== initialTaskRef.current.interval
    || draft.enabled !== initialTaskRef.current.enabled
    || draft.approvalMode !== initialTaskRef.current.approvalMode
    || draft.newConversationEachRun !== initialTaskRef.current.newConversationEachRun
    || draft.reuseSession !== initialTaskRef.current.reuseSession
    || draft.topicId !== initialTaskRef.current.topicId // tl1851: re-bind counts as an edit
    || draft.maxRuns !== initialTaskRef.current.maxRuns
    || draft.priority !== initialTaskRef.current.priority // tl2172: 优先级选择计入脏状态
    || draft.notifyChannels !== initialTaskRef.current.notifyChannels
    || draft.scope !== initialTaskRef.current.scope
    || draft.workspaceRoot !== initialTaskRef.current.workspaceRoot
    || draft.timeWindowStart !== initialTaskRef.current.timeWindowStart
    || draft.timeWindowEnd !== initialTaskRef.current.timeWindowEnd
    || draft.provider !== initialTaskRef.current.provider
    || draft.model !== initialTaskRef.current.model;

  useEffect(() => {
    onDirtyChange?.(isDirty);
  }, [isDirty, onDirtyChange]);

  const promptRef = useRef<HTMLTextAreaElement>(null);

  // Auto-grow prompt textarea: shrink-to-fit then cap at 180px
  const autoGrowPrompt = useCallback(() => {
    const el = promptRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = Math.min(el.scrollHeight, 180) + "px";
  }, []);

  useLayoutEffect(() => {
    autoGrowPrompt();
  }, [draft.prompt, autoGrowPrompt]);

  // 手动保存（ChatGPT 式）：修改后底部出现取消/保存，无修改时不显示。
  // enabled 开关走头部即时保存并同步基线，不进入 isDirty。
  const handleCancel = useCallback(() => {
    setSaveError(false);
    if (onDiscard) onDiscard(); else setDraft(initialTaskRef.current);
  }, [onDiscard, setDraft]);

  const handleSave = useCallback(async () => {
    if (!draft.title.trim() || !draft.prompt.trim()) return;
    setSaving(true);
    const saved = await onSave(draft);
    setSaving(false);
    setSaveError(!saved);
  }, [draft, onSave]);
  const set = useCallback((field: keyof HeartbeatTask, value: string | boolean) => {
    setDraft((prev) => ({ ...prev, [field]: value }));
  }, [setDraft]);

  // task 327: 0/缺省 = 无限，1 = 单次，自定义 N 跑满停用，切换时默认 3。
  const maxRunsKind: "unlimited" | "once" | "custom" = !draft.maxRuns
    ? "unlimited"
    : draft.maxRuns === 1
      ? "once"
      : "custom";
  const selectMaxRuns = useCallback((kind: "unlimited" | "once" | "custom") => {
    setDraft((prev) => ({
      ...prev,
      maxRuns: kind === "unlimited"
        ? 0
        : kind === "once"
          ? 1
          : Math.max(2, prev.maxRuns && prev.maxRuns !== 1 ? prev.maxRuns : 3),
    }));
  }, [setDraft]);

  // Display the connection label, persist its name. A closed card needs no settings.
  const [providerOptions, setProviderOptions] = useState<{ name: string; label: string; models: string[] }[]>([]);
  useEffect(() => {
    if (!loadOptions) return;
    let cancelled = false;
    void app.Settings().then((settings) => {
      if (cancelled) return;
      const options: { name: string; label: string; models: string[] }[] = [];
      for (const provider of settings.providers ?? []) {
        // Hidden connections stay out of every picker (provider hidden field).
        if (provider.hidden) continue;
        // Only connections that actually declare models belong in a model-override
        // picker; a provider with no models would offer a dead end.
        const models = provider.models ?? [];
        if (models.length > 0) options.push({ name: provider.name, label: providerDisplayLabel(provider), models });
      }
      setProviderOptions(options);
    }).catch(() => { /* settings unavailable: keep the free-text fallback */ });
    return () => { cancelled = true; };
  }, [loadOptions]);
  const modelOptions = draft.provider ? (providerOptions.find((option) => option.name === draft.provider)?.models ?? []) : [];

  // 启用/暂停切换（状态文字入口 + 右侧按钮共用）：
  // 只持久化 enabled 变更，基于最近保存基线（initialTaskRef）翻转，
  // 不携带 draft 中尚未保存的 title/prompt/schedule 编辑；同时保留草稿，
  // 等待中的用户输入不被基线快照覆盖。
  const toggleEnabled = useCallback(async () => {
    const saved = initialTaskRef.current;
    const updated = { ...saved, enabled: !saved.enabled };
    setSaving(true);
    const persisted = onToggleEnabled ? await onToggleEnabled() : await onSave(updated);
    setSaving(false);
    setSaveError(!persisted);
    if (persisted && !managed) {
      // 只同步 enabled（磁盘已持久化），title/prompt/interval 等草稿编辑保留。
      setDraft((prev) => ({ ...prev, enabled: updated.enabled }));
      initialTaskRef.current = { ...saved, enabled: updated.enabled };
    }
  }, [managed, onSave, onToggleEnabled, setDraft]);

  // Detect frequency type from interval value
  const [localFrequency, setLocalFrequency] = useState<HeartbeatFrequencyType>(
    (() => {
      const iv = task.interval || "";
      if (isCronExpr(iv)) return "cron";
      const m = iv.match(/^(\d+)[smh]\|(daily|weekly|biweekly|monthly|yearly)/);
      if (m) return m[2] as "daily" | "weekly" | "biweekly" | "monthly" | "yearly";
      return "interval";
    })()
  );

  const freqType = managed ? entry?.frequency ?? localFrequency : localFrequency;
  const cronNext = freqType === "cron" && isCronExpr(draft.interval) ? heartbeatNextRunAt(draft) : null;
  const setFreqType = useCallback((frequency: HeartbeatFrequencyType) => {
    if (managed) useAutomationDraftStore.getState().ui(task.id, { frequency }); else setLocalFrequency(frequency);
  }, [managed, task.id]);

  // 切换频率类型时重建 interval（摊开的 7 个选项）
  const onFreqSelect = useCallback((ft: HeartbeatFrequencyType) => {
    const converted = changeHeartbeatFrequency(draft, ft);
    if (converted === null) {
      setFrequencyError(true);
      return;
    }
    setFrequencyError(false);
    setDraft(converted);
    setFreqType(ft);
  }, [draft, setDraft, setFreqType]);

  const selectedWorkspace = draft.scope === "project" && draft.workspaceRoot
    ? workspaces.find((w) => w.path === draft.workspaceRoot)
    : null;

  return (
    <div className="heartbeat-editor">
      {/* Header: 状态文字（点击切换，CodeX 式）+ 操作菜单 + 关闭 */}
      <header className="heartbeat-editor__header">
        {isNew ? (
          <span className="heartbeat-editor__status heartbeat-editor__status--new">
            {t("heartbeat.newTask")}{!draft.enabled && ` · ${t("heartbeat.statusDisabled")}`}
          </span>
        ) : (
          <button
            className={`heartbeat-editor__status${draft.enabled ? " heartbeat-editor__status--on" : ""}`}
            type="button"
            title={draft.enabled ? t("heartbeat.statusDisabled") : t("heartbeat.statusEnabled")}
            disabled={blocked}
            onClick={() => void toggleEnabled()}
          >
            {draft.enabled ? t("heartbeat.statusEnabled") : t("heartbeat.statusDisabled")}
          </button>
        )}
        <span className="heartbeat-editor__header-spacer" />
        {!single && !isNew && (
          <Tooltip
            label={t("heartbeat.runNow")}
            side="top"
            delay={60}
          >
            <button
              className="heartbeat-editor__header-action"
              type="button"
              onClick={() => { if (onTrigger) onTrigger(task.id); }}
            >
              <Play size={14} strokeWidth={1.9} />
              {t("heartbeat.runNow")}
            </button>
          </Tooltip>
        )}
        {!isNew && (
          <Tooltip
            label={draft.enabled ? t("heartbeat.clickPause") : t("heartbeat.clickStart")}
            side="top"
            delay={60}
          >
            <button
              className={`heartbeat-editor__header-action${draft.enabled ? " heartbeat-editor__header-action--on" : ""}`}
              type="button"
              disabled={blocked}
              onClick={() => void toggleEnabled()}
            >
              {draft.enabled ? (
                <CirclePause size={14} strokeWidth={2.4} />
              ) : (
                <CirclePlaySolid size={14} />
              )}
              {draft.enabled ? t("heartbeat.btnPause") : t("heartbeat.btnStart")}
            </button>
          </Tooltip>
        )}
        {!single && !isNew && onDelete && (
          <Tooltip
            label={confirmingDelete ? t("heartbeat.confirmDelete") : t("heartbeat.delete")}
            side="top"
            delay={60}
          >
            <button
              className={`heartbeat-editor__header-action heartbeat-editor__header-action--danger${confirmingDelete ? " heartbeat-editor__header-action--confirm" : ""}`}
              type="button"
              disabled={saving}
              onClick={() => {
                if (managed || confirmingDelete) {
                  void onDelete();
                } else {
                  setConfirmingDelete(true);
                  window.setTimeout(() => setConfirmingDelete(false), 3000);
                }
              }}
            >
              <Trash2 size={14} />
              {confirmingDelete ? t("heartbeat.confirmDelete") : t("heartbeat.delete")}
            </button>
          </Tooltip>
        )}
        {!single && <button className="heartbeat-editor__close" type="button" onClick={onCloseDetail} title={t("common.close")}>
          <X size={14} />
        </button>}
      </header>

      {/* Fields: 表单滚动区 */}
      {isDirty && !isNew && <div className="management-notice">{m("savedRun")}</div>}
      {managed && entry && (entry.missing || entry.conflicts.length > 0) && <div className="management-notice" role="alert">
        {m(entry.missing ? "missingTask" : "conflict")}
        {!entry.missing && <button className="btn btn--secondary btn--small" disabled={saving} onClick={handleCancel}>{m(single ? "discard" : "reloadTask")}</button>}
        {!single && <button className="btn btn--secondary btn--small" disabled={saving || !draft.title.trim() || !draft.prompt.trim()} onClick={() => void onSaveAsNew?.(draft)}>{m("saveAsNew")}</button>}
      </div>}
      {!single && <div className="heartbeat-detail-tabs" role="tablist" aria-label={t("heartbeat.detailTitle")}>
        <button role="tab" aria-selected={tab === "configuration"} onClick={() => setTab("configuration")}>{m("configuration")}</button>
        <button role="tab" aria-selected={tab === "history"} onClick={() => setTab("history")}>{t("heartbeat.runHistory")}</button>
      </div>}
      <div className="heartbeat-editor__fields">
      <fieldset className="automation-fields" disabled={saving || readOnly} hidden={tab !== "configuration"}>
      {/* Title: 隐形输入框——无边框大标题样式，点击仍可直接编辑 */}
      <input
        ref={titleRef}
        className="heartbeat-editor__title"
        value={draft.title}
        onChange={(e) => set("title", e.target.value)}
        placeholder={t("heartbeat.titlePlaceholder")}
        aria-label={t("heartbeat.fieldTitle")}
      />

      {/* Scope：仅新建任务时可选项目，保存后锁定（已创建任务不显示项目字段） */}
      {isNew && (
        <div className="heartbeat-editor__field">
          <label>{t("heartbeat.scopeProject")}</label>
          <div className="heartbeat-scope-wrap" ref={projectRef}>
          <button
            className="heartbeat-scope-select"
            onClick={() => setProjectOpen((v) => !v)}
          >
            {selectedWorkspace ? selectedWorkspace.name : t("heartbeat.scopeGlobal")}
            <ChevronsUpDown size={12} />
          </button>
          {projectOpen && (
            <div className="heartbeat-project-menu">
              {workspaces.length === 0 ? (
                <div className="heartbeat-project-menu__empty">{t("heartbeat.noProjects")}</div>
              ) : (
                <>
                  <button
                    className={`heartbeat-project-menu__item${!draft.scope || draft.scope === "global" || !draft.workspaceRoot ? " heartbeat-project-menu__item--active" : ""}`}
                    onClick={() => {
                      setDraft((prev) => ({ ...prev, scope: "global", workspaceRoot: "" }));
                      setProjectOpen(false);
                    }}
                  >
                    {t("heartbeat.scopeGlobal")}
                    {(!draft.scope || draft.scope === "global" || !draft.workspaceRoot) && <Check size={12} className="heartbeat-filter-menu__check" />}
                  </button>
                  {workspaces.map((ws) => (
                    <button
                      key={ws.path}
                      className={`heartbeat-project-menu__item${draft.workspaceRoot === ws.path ? " heartbeat-project-menu__item--active" : ""}`}
                      onClick={() => {
                        setDraft((prev) => ({ ...prev, scope: "project", workspaceRoot: ws.path }));
                        setProjectOpen(false);
                      }}
                    >
                      {ws.name}
                      {ws.current && <span className="heartbeat-project-menu__current">{t("heartbeat.currentWorkspace")}</span>}
                      {draft.workspaceRoot === ws.path && <Check size={12} className="heartbeat-filter-menu__check" />}
                    </button>
                  ))}
                </>
              )}
            </div>
          )}
        </div>
      </div>
      )}

      {/* Prompt（无字段标题） */}
      <div className="heartbeat-editor__field">
        <textarea
          className="heartbeat-editor__textarea"
          aria-label={t("heartbeat.fieldPrompt")}
          value={draft.prompt}
          onChange={(e) => set("prompt", e.target.value)}
          placeholder={t("heartbeat.promptPlaceholder")}
          rows={5}
        />
      </div>

      <Advanced>
      {single && <summary onClick={() => setLoadOptions(true)}>{t("heartbeat.cardAdvanced")}</summary>}
      {/* Model override（#9070，可选项） */}
      <div className="heartbeat-editor__field">
        <label>
          {t("heartbeat.fieldModelOverride")} <span className="heartbeat-editor__optional">{t("heartbeat.optional")}</span>
        </label>
        <div className="heartbeat-editor__model-override">
          {providerOptions.length > 0 ? (
            <select
              className="heartbeat-editor__input"
              value={draft.provider ?? ""}
              onChange={(e) => { set("provider", e.target.value); set("model", ""); }}
            >
              <option value="">{t("heartbeat.providerPlaceholder")}</option>
              {/* Labelled because a provider name can look exactly like a model name - this
                  install has a provider called "minimax-M3" next to a model of the same name, so
                  an unlabelled list reads as "the model picker is showing models". */}
              {providerOptions.map((option) => (
                <option key={option.name} value={option.name}>{t("heartbeat.providerOption", { name: option.label })}</option>
              ))}
            </select>
          ) : (
            <input
              className="heartbeat-editor__input"
              type="text"
              value={draft.provider ?? ""}
              onChange={(e) => set("provider", e.target.value)}
              placeholder={t("heartbeat.providerPlaceholder")}
            />
          )}
          {modelOptions.length > 0 ? (
            <select
              className="heartbeat-editor__input"
              value={draft.model ?? ""}
              onChange={(e) => set("model", e.target.value)}
            >
              <option value="">{t("heartbeat.modelPlaceholder")}</option>
              {modelOptions.map((model) => (
                <option key={model} value={model}>
                  {formatModelNameOnly(draft.provider ? `${draft.provider}/${model}` : model)}
                </option>
              ))}
            </select>
          ) : (
            <input
              className="heartbeat-editor__input"
              type="text"
              value={draft.model ?? ""}
              onChange={(e) => set("model", e.target.value)}
              placeholder={t("heartbeat.modelPlaceholder")}
            />
          )}
        </div>
        <span className="heartbeat-editor__mode-hint">{t("heartbeat.modelOverrideHint")}</span>
      </div>

      {/* Goal 模式（#31）：提交后持续执行直到目标完成，而非一轮即停 */}
      <div className="heartbeat-editor__field">
        <label>
          {t("heartbeat.fieldGoalMode")} <span className="heartbeat-editor__optional">{t("heartbeat.optional")}</span>
        </label>
        {/* tl2496: goal mode rides the shared pill switch face. Still a draft —
            the textarea below keeps its show/hide coupling to the same field. */}
        <label className="heartbeat-editor__toggle-field">
          <input
            className="provider-capability-row__switch"
            type="checkbox"
            role="switch"
            aria-label={t("heartbeat.fieldGoalMode")}
            checked={Boolean(draft.goalMode)}
            onChange={(e) => set("goalMode", e.target.checked)}
          />
          <span>{t("heartbeat.goalModeHint")}</span>
        </label>
        {draft.goalMode && (
          <textarea
            className="heartbeat-editor__input"
            value={draft.goalText ?? ""}
            onChange={(e) => set("goalText", e.target.value)}
            placeholder={t("heartbeat.goalTextPlaceholder")}
            rows={2}
          />
        )}
      </div>

      {/* Approval Mode（竖排） */}
      <div className="heartbeat-editor__field">
          <label>{t("heartbeat.fieldApprovalMode")}</label>
          <div className="set-seg" style={{ alignSelf: "flex-start" }}>
            <button
              className={`set-seg__btn${normalizeMode(draft.approvalMode) === "ask" ? " set-seg__btn--on" : ""}`}
              onClick={() => setDraft((prev) => ({ ...prev, approvalMode: "ask" }))}
              title={t("heartbeat.approvalModeAskTooltip")}
            >
              {t("heartbeat.approvalModeAsk")}
            </button>
            <button
              className={`set-seg__btn${normalizeMode(draft.approvalMode) === "auto" ? " set-seg__btn--on" : ""}`}
              onClick={() => setDraft((prev) => ({ ...prev, approvalMode: "auto" }))}
              title={t("heartbeat.approvalModeAutoTooltip")}
            >
              {t("heartbeat.approvalModeAuto")}
            </button>
            <button
              className={`set-seg__btn${normalizeMode(draft.approvalMode) === "yolo" ? " set-seg__btn--on" : ""}`}
              onClick={() => setDraft((prev) => ({ ...prev, approvalMode: "yolo" }))}
              title={t("heartbeat.approvalModeYoloTooltip")}
            >
              {t("heartbeat.approvalModeYolo")}
            </button>
          </div>
          <span className="heartbeat-editor__mode-hint">
            {normalizeMode(draft.approvalMode) === "yolo" ? t("heartbeat.approvalModeYoloHint") :
             normalizeMode(draft.approvalMode) === "auto" ? t("heartbeat.approvalModeAutoHint") :
             t("heartbeat.approvalModeAskHint")}
          </span>
          {/* tl 1142：新建草稿因「全局默认 auto 降级」落到 yolo 时给出说明，
              用户可在此手动改回 auto（编辑器三档可见可改，降级只发生在新建入口）。 */}
          {isNew && globalApprovalDefault === "auto" && normalizeMode(draft.approvalMode) === "yolo" && (
            <span className="heartbeat-editor__mode-hint">{t("heartbeat.approvalModeAutoFallbackHint")}</span>
          )}
        </div>

        {/* Push to bot channels */}
        <div className="heartbeat-editor__field">
          <label>{t("heartbeat.notifyChannels")} <span className="heartbeat-editor__optional">{t("heartbeat.optional")}</span></label>
          <div className="set-seg" style={{ alignSelf: "flex-start" }}>
            <button
              className={`set-seg__btn${draft.notifyChannels === true ? " set-seg__btn--on" : ""}`}
              onClick={() => setDraft((prev) => ({ ...prev, notifyChannels: true }))}
            >
              {t("heartbeat.notifyChannelsOn")}
            </button>
            <button
              className={`set-seg__btn${draft.notifyChannels !== true ? " set-seg__btn--on" : ""}`}
              onClick={() => setDraft((prev) => ({ ...prev, notifyChannels: false }))}
            >
              {t("heartbeat.notifyChannelsOff")}
            </button>
          </div>
          <span className="heartbeat-editor__mode-hint">
            {draft.notifyChannels === true
              ? t("heartbeat.notifyChannelsOnHint")
              : t("heartbeat.notifyChannelsOffHint")}
          </span>
        </div>

      {/* New conversation per run + 复用已有会话（对话模式三态）
          两控件组合出三种语义（引擎判定：reuseSession 优先，tl 1059 实锤于
          heartbeat.go 的 heartbeatReuseMode / heartbeatFreshConversationMode）：
          ①「每轮新建对话」开 = 每次执行创建全新会话，互不延续；
          ②「每轮新建」关（默认）= 固定同一个会话——绑定了已有会话就直接续它，
            未绑定则首次运行自动创建并绑定（现行为）；
          ③「复用已有会话续跑」开 = 把每次执行追加到绑定的已有会话，此时①失效。
          ①与「绑定会话」互斥；③优先于①。 */}
      <div className="heartbeat-editor__field" data-testid="heartbeat-conversation-mode">
        <label>{t("heartbeat.fieldNewConversation")}</label>
        <div className="set-seg" style={{ alignSelf: "flex-start" }}>
          <button
            className={`set-seg__btn${!draft.newConversationEachRun ? " set-seg__btn--on" : ""}`}
            onClick={() => setDraft((prev) => ({ ...prev, newConversationEachRun: false }))}
          >
            {t("heartbeat.newConversationEachRunOff")}
          </button>
          <button
            className={`set-seg__btn${draft.newConversationEachRun ? " set-seg__btn--on" : ""}`}
            // ①与显式绑定互斥：切到每轮新建时清掉绑定，避免保存被引擎拒绝。
            title={draft.topicId ? t("heartbeat.bindTopicExclusive") : undefined}
            onClick={() => setDraft((prev) => ({ ...prev, newConversationEachRun: true, topicId: undefined }))}
          >
            {t("heartbeat.newConversationEachRunOn")}
          </button>
        </div>
        <span className="heartbeat-editor__mode-hint">
          {draft.reuseSession
            ? t("heartbeat.reuseSessionPrecedence")
            : draft.newConversationEachRun
              ? t("heartbeat.conversationModeHintOn")
              : t("heartbeat.conversationModeHintOff")}
        </span>
      </div>

      {/* 绑定会话（tl 1059 新建可选；tl1851 起已有任务同样可改绑）：
          显式指定任务绑定的已有会话，首跑直接注入该会话而非自建；不选 =
          现行为（首跑自建并绑定）。已有任务在此更换绑定后，下一次运行起
          改用新会话，topicId 随保存落盘。与「每轮新建对话」互斥（选中后禁用）。 */}
      <div className="heartbeat-editor__field" data-testid="heartbeat-bind-topic-field">
        <label>
          {t("heartbeat.fieldBindTopic")} <span className="heartbeat-editor__optional">{t("heartbeat.optional")}</span>
        </label>
        <HeartbeatSessionPicker
          value={draft.topicId}
          disabled={Boolean(draft.newConversationEachRun)}
          onChange={(topicId) => setDraft((prev) => ({ ...prev, topicId }))}
          onOpenTopic={onOpenTopic}
          taskScope={draft.scope}
          taskRoot={draft.workspaceRoot}
          boundLabel={(() => {
            if (!draft.topicId) return undefined;
            // Only a resolved「项目名-会话名」overrides the picker's own lookup —
            // an unresolved id would mask the label the picker can still derive.
            const resolved = heartbeatBoundTopicLabel(draft.topicId, sessionDirectory, globalScopeLabel);
            return resolved.resolved ? resolved.name : undefined;
          })()}
        />
        <span className="heartbeat-editor__mode-hint">
          {draft.newConversationEachRun
            ? t("heartbeat.bindTopicExclusive")
            : isNew
              ? t("heartbeat.bindTopicHint")
              : t("heartbeat.bindTopicHintExisting")}
        </span>
      </div>

      {/* 复用已有会话续跑（task 437）：开 = 每次运行把 prompt 追加到绑定的会话
          （上下文连续、不新增会话）；目标会话忙时跳过等下次。默认关 = 现有行为。 */}
      <div className="heartbeat-editor__field">
        <label>
          {t("heartbeat.fieldReuseSession")} <span className="heartbeat-editor__optional">{t("heartbeat.optional")}</span>
        </label>
        <label className="heartbeat-editor__toggle-field">
          {/* tl2496: same pill face as goal mode; draft-only until Save, and
              the bound-conversation row below keeps its visibility coupling. */}
          <input
            className="provider-capability-row__switch"
            type="checkbox"
            role="switch"
            aria-label={t("heartbeat.fieldReuseSession")}
            checked={Boolean(draft.reuseSession)}
            onChange={(e) => set("reuseSession", e.target.checked)}
          />
          <span>{t("heartbeat.reuseSessionHint")}</span>
        </label>
        {Boolean(draft.reuseSession) && (
          <div className="heartbeat-editor__bound-topic" data-testid="heartbeat-bound-topic">
            <span className="heartbeat-editor__bound-label">{t("heartbeat.reuseSessionBoundLabel")}</span>
            {draft.topicId ? (
              <>
                {/* tl1851 ①:「项目名-会话名」为主显示（跟随会话改名），
                    id 降为小字；tooltip 补全 id 便于对照。 */}
                <button
                  className="heartbeat-editor__bound-id heartbeat-editor__bound-name"
                  type="button"
                  title={`${heartbeatBoundTopicLabel(draft.topicId, sessionDirectory, globalScopeLabel).name} (${draft.topicId})`}
                  onClick={() => {
                    if (draft.topicId && onOpenTopic) {
                      onOpenTopic(draft.scope || "global", draft.workspaceRoot || "", draft.topicId);
                    }
                  }}
                >
                  {heartbeatBoundTopicLabel(draft.topicId, sessionDirectory, globalScopeLabel).name}
                </button>
                <span className="heartbeat-editor__bound-unbound" data-testid="heartbeat-bound-topic-id">{draft.topicId}</span>
              </>
            ) : (
              <span className="heartbeat-editor__bound-unbound">{t("heartbeat.reuseSessionUnbound")}</span>
            )}
          </div>
        )}
      </div>

      {/* 运行次数上限（task 327）：interval 决定何时跑，maxRuns 决定跑几次停；
          0/缺省=无限重复（现行为不变），1=单次，N=跑满自动禁用。计数按触发算
          （失败也计），跑满后列表显示「已完成（已自动禁用）」与 k/N。 */}
      <div className="heartbeat-editor__field">
        <label>{t("heartbeat.fieldMaxRuns")}</label>
        <div className="set-seg" style={{ alignSelf: "flex-start" }}>
          {([
            ["unlimited", t("heartbeat.maxRunsUnlimited")],
            ["once", t("heartbeat.maxRunsOnce")],
            ["custom", t("heartbeat.maxRunsCustom")],
          ] as const).map(([v, label]) => (
            <button
              key={v}
              type="button"
              className={`set-seg__btn${maxRunsKind === v ? " set-seg__btn--on" : ""}`}
              onClick={() => selectMaxRuns(v)}
            >
              {label}
            </button>
          ))}
        </div>
        {maxRunsKind === "custom" && (
          <div className="heartbeat-editor__freq-interval">
            <input
              type="number"
              min={2}
              step={1}
              value={Math.max(2, draft.maxRuns || 3)}
              onChange={(e) => {
                const parsed = Math.floor(Number(e.target.value));
                setDraft((prev) => ({ ...prev, maxRuns: Number.isFinite(parsed) && parsed > 1 ? parsed : 2 }));
              }}
              aria-label={t("heartbeat.maxRunsCustom")}
              data-testid="heartbeat-max-runs-input"
            />
            <span>{t("heartbeat.maxRunsCustomHint")}</span>
          </div>
        )}
        <span className="heartbeat-editor__mode-hint">{t("heartbeat.maxRunsHint")}</span>
        {Boolean(draft.maxRuns) && (
          <span className="heartbeat-editor__mode-hint" data-testid="heartbeat-max-runs-progress">
            {t("heartbeat.maxRunsProgress", { used: draft.runsUsed ?? 0, max: draft.maxRuns ?? 0 })}
          </span>
        )}
      </div>

      {/* 优先级（tl2172）：展示标签 P0-P3，仅用于列表徽章/筛选/排序，不影响
          调度。默认档存空串（=P2 读侧缺省，历史任务零迁移），选「默认(P2)」
          的任务不显示徽章（默认态视觉安静）；显式 P2 才渲染 P2 徽章。非法值
          由引擎写路径拒绝，表单分段本身只产出合法值。 */}
      <div className="heartbeat-editor__field">
        <label>{t("heartbeat.fieldPriority")}</label>
        <div className="set-seg" style={{ alignSelf: "flex-start", flexWrap: "wrap" }} data-testid="heartbeat-priority-picker">
          {([
            ["", t("heartbeat.priorityDefault")],
            ["P0", "P0"],
            ["P1", "P1"],
            ["P2", "P2"],
            ["P3", "P3"],
          ] as const).map(([value, label]) => (
            <button
              key={value || "default"}
              type="button"
              data-testid={`heartbeat-priority-option-${value || "default"}`}
              className={`set-seg__btn${(draft.priority || "") === value ? " set-seg__btn--on" : ""}`}
              onClick={() => setDraft((prev) => ({ ...prev, priority: value }))}
            >
              {label}
            </button>
          ))}
        </div>
        <span className="heartbeat-editor__mode-hint">{t("heartbeat.priorityHint")}</span>
      </div>

      </Advanced>
      {/* Frequency */}
      <div className="heartbeat-editor__field">
        <label>{t("heartbeat.fieldInterval")}</label>
        <div className="set-seg" style={{ alignSelf: "flex-start", flexWrap: "wrap" }}>
          {([
            ["interval", t("heartbeat.freqInterval")],
            ["daily", t("heartbeat.cycleDaily")],
            ["weekly", t("heartbeat.cycleWeekly")],
            ["biweekly", t("heartbeat.cycleBiweekly")],
            ["monthly", t("heartbeat.cycleMonthly")],
            ["yearly", t("heartbeat.cycleYearly")],
            ["cron", t("heartbeat.freqCron")],
          ] as const).map(([v, label]) => (
            <button
              key={v}
              type="button"
              className={`set-seg__btn${freqType === v ? " set-seg__btn--on" : ""}`}
              onClick={() => onFreqSelect(v)}
            >
              {label}
            </button>
          ))}
        </div>
        {frequencyError && (
          <span className="heartbeat-editor__inline-error" role="status">{t("heartbeat.frequencyConversionFailed")}</span>
        )}

        {freqType === "cron" ? (
          <div className="heartbeat-editor__freq-interval">
            <input
              className="heartbeat-editor__freq-input heartbeat-editor__freq-input--cron"
              value={draft.interval}
              onChange={(e) => setDraft((prev) => ({ ...prev, interval: e.target.value }))}
              placeholder={t("heartbeat.cronPlaceholder")}
            />
            <span className="heartbeat-editor__cron-hint">
              {describeCron(draft.interval, t)}
              {cronNext ? ` ${t("heartbeat.cronNextRun")} ${formatCronNext(cronNext)}` : ""}
            </span>
          </div>
        ) : freqType === "interval" ? (
          <div className="heartbeat-editor__freq-interval">
            <span className="heartbeat-editor__freq-label">{t("heartbeat.freqEvery")}</span>
            <input
              className="heartbeat-editor__freq-input"
              value={(() => {
                const m = (draft.interval || "").match(/^(\d+)/);
                return m ? m[1] : "";
              })()}
              onChange={(e) => {
                const num = e.target.value.replace(/\D/g, "");
                const unit = (draft.interval || "").match(/([smh])$/)?.[1] || "h";
                setDraft((prev) => ({ ...prev, interval: num + unit }));
              }}
              placeholder="1"
            />
            <div className="set-seg">
              {single && task.interval.endsWith("s") && <button type="button" className={`set-seg__btn${draft.interval.endsWith("s") ? " set-seg__btn--on" : ""}`}
                onClick={() => set("interval", ((draft.interval || "").match(/^\d+/)?.[0] || "1") + "s")}>
                {t("heartbeat.unitSec")}
              </button>}
              <button
                className={`set-seg__btn${(() => {
                  const m = (draft.interval || "").match(/^(\d+)([smh])/);
                  return (m ? m[2] : "h") === "m" ? " set-seg__btn--on" : "";
                })()}`}
                onClick={() => {
                  const num = (draft.interval || "").match(/^(\d+)/)?.[1] || "1";
                  setDraft((prev) => ({ ...prev, interval: num + "m" }));
                }}
              >
                {t("heartbeat.unitMin")}
              </button>
              <button
                className={`set-seg__btn${(() => {
                  const m = (draft.interval || "").match(/^(\d+)([smh])/);
                  return (m ? m[2] : "h") === "h" ? " set-seg__btn--on" : "";
                })()}`}
                onClick={() => {
                  const num = (draft.interval || "").match(/^(\d+)/)?.[1] || "1";
                  setDraft((prev) => ({ ...prev, interval: num + "h" }));
                }}
              >
                {t("heartbeat.unitHour")}
              </button>
            </div>
            {draft.timeWindowStart || draft.timeWindowEnd ? (
              <div className="heartbeat-editor__tw-inputs" style={{ marginLeft: "8px" }}>
                <input
                  className="heartbeat-editor__freq-input heartbeat-editor__freq-input--time"
                  type="time"
                  value={draft.timeWindowStart || ""}
                  onChange={(e) => setDraft((prev) => ({ ...prev, timeWindowStart: e.target.value || undefined }))}
                  style={{ width: "90px" }}
                />
                <span className="heartbeat-editor__freq-label heartbeat-editor__tw-sep">—</span>
                <input
                  className="heartbeat-editor__freq-input heartbeat-editor__freq-input--time"
                  type="time"
                  value={draft.timeWindowEnd || ""}
                  onChange={(e) => setDraft((prev) => ({ ...prev, timeWindowEnd: e.target.value || undefined }))}
                  style={{ width: "90px" }}
                />
                <button
                  className="heartbeat-editor__tw-remove"
                  onClick={() => setDraft((prev) => ({ ...prev, timeWindowStart: undefined, timeWindowEnd: undefined }))}
                  title={t("heartbeat.removeTimeWindow")}
                >
                  <X size={12} />
                </button>
              </div>
            ) : (
              <span className="heartbeat-editor__tw-add" style={{ marginLeft: "8px" }}
                onClick={() => !readOnly && !saving && setDraft((prev) => ({ ...prev, timeWindowStart: "09:00", timeWindowEnd: "17:00" }))}
              >
                + {t("heartbeat.timeWindow")}
              </span>
            )}
          </div>
        ) : (
          <CycleEditor
            key={freqType}
            draft={draft}
            setDraft={set}
            cycleType={freqType as "daily" | "weekly" | "biweekly" | "monthly" | "yearly"}
          />
        )}
      </div>

      </fieldset>
      {!single && <div className="heartbeat-run-history" hidden={tab !== "history"}>
        <div className="heartbeat-run-history__header"><span>{t("heartbeat.runHistory")}</span></div>
        {(() => {
          // 旧任务没有 runHistory 时保留最近一次会话入口。
          const history: HeartbeatRun[] = task.runHistory?.length ? [...task.runHistory].reverse()
            : task.topicId ? [{ at: task.lastRunAt || task.createdAt || Date.now(), topicId: task.topicId }] : [];
          if (!history.length) return <div className="heartbeat-run-history__empty">{t("heartbeat.runHistoryEmpty")}</div>;
          return (
            <div className="heartbeat-run-history__list">
              {history.map((run, i) => run.status === "skipped_precheck" ? (
                <button key={`${run.at}-${i}`} className="heartbeat-run-history__item" type="button" disabled>
                  <span>{run.reason === "nonzero" ? t("heartbeat.precheckMissing")
                    : run.reason === "timeout" ? t("heartbeat.precheckTimeout") : t("heartbeat.precheckError")}</span>
                  <span className="heartbeat-run-history__rel">{formatRelativeTime(run.at, Date.now(), t)}</span>
                </button>
              ) : (
                <button
                  key={`${run.at}-${i}`}
                  className="heartbeat-run-history__item"
                  type="button"
                  disabled={!run.topicId}
                  onClick={() => { if (run.topicId) onOpenTopic?.(task.scope || "global", task.workspaceRoot || "", run.topicId); }}
                  title={run.topicId ? t("heartbeat.openTopic") : ""}
                >
                  <span className="heartbeat-run-history__title">{task.title || t("heartbeat.untitled")}</span>
                  <span className="heartbeat-run-history__scope">
                    {task.scope === "project" && task.workspaceRoot
                      ? (workspaces.find((w) => w.path === task.workspaceRoot)?.name
                        || task.workspaceRoot.split("/").pop() || task.workspaceRoot)
                      : t("heartbeat.scopeGlobal")}
                  </span>
                  <span className="heartbeat-run-history__rel">{formatRelativeTime(run.at, Date.now(), t)}</span>
                  {!run.topicId && (
                    <span className="heartbeat-run-history__notopic">{t("heartbeat.runHistoryNoTopic")}</span>
                  )}
                </button>
              ))}
            </div>
          );
        })()}
      </div>}
      </div>

      {/* 保存/取消：仅在有未保存修改时显示（ChatGPT 式），固定在面板底部 */}
      {!single && (saveError || (managed && entry?.error)) && (
        <div className="heartbeat-editor__save-notice">
          <span className="heartbeat-editor__save-error" role="alert">{t("heartbeat.saveFailed")}</span>
        </div>
      )}
      {(managed || isNew || isDirty) && (
        <div className="heartbeat-editor__actions">
          {managed && <span className="automation-save-status" role="status">{m(saving ? "saving" : isDirty ? "unsaved" : "saved")}</span>}
          <button
            className="heartbeat-editor__action-btn"
            type="button"
            disabled={saving || (!single && !isNew && !isDirty)}
            onClick={single ? () => { handleCancel(); onCloseDetail(); } : handleCancel}
          >
            {managed && !single ? m("discard") : t("common.cancel")}
          </button>
          <button
            className="heartbeat-editor__action-btn heartbeat-editor__action-btn--primary"
            type="button"
            disabled={blocked || (!isNew && !isDirty) || Boolean(managed && (entry?.missing || entry?.conflicts.length)) || !draft.title.trim() || !draft.prompt.trim()}
            onClick={() => void handleSave()}
          >
            {t("common.save")}
          </button>
        </div>
      )}
    </div>
  );
}
