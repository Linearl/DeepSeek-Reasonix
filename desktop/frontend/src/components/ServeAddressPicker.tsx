// tl2205（扫码连接地址切换三合一）：内置+自定义地址统一下拉选择器与自定义
// 地址管理面。三件事：
// ① 下拉可视化 —— 地址控件从裸 <select> 换成带 ▼ affordance 的按钮 +
//    AnchoredPopover 弹层（复用既有浮层机制：外点关闭/Esc/视口夹持），点击
//    弹出全部候选（内置模拟器/局域网 + 自定义），选中即重编码 QR。
// ② 齿轮管理 —— 下拉右侧齿轮按钮弹管理面，可添加/编辑/移除多条自定义地址
//    （Tailscale IP、tunnel 域名等），操作即时反映进下拉并持久化。
// ③ 追加不替换 —— 自定义地址是**追加项**：内置候选始终在下拉中可选；后端
//    serve_connect_base_override 单值通道语义收窄为「当前选中的自定义地址」
//    （空 = 内置 lan 模式），地址簿列表存前端 localStorage（本机语义，与
//    ChannelChatPanel/CollabHubPanel 同模式）。
// tl1539 的旧 <details> 单值自定义输入被本组件取代（入口唯一化）；迁移：
// 旧单值 base_override 首次升级时注入列表首位（migrateLegacyCustomBase）。

import { useEffect, useRef, useState } from "react";
import { Settings as SettingsIcon } from "lucide-react";

import { useT } from "../lib/i18n";
import { AnchoredPopover } from "./AnchoredPopover";
import { sanitizeBase } from "./LocalServerPage";

/** 自定义地址簿的 localStorage 键（本机语义：不进后端 config，不跨机同步）。 */
export const CUSTOM_BASES_STORAGE_KEY = "serve.customBases.v1";
/** 旧单值 base_override → 列表的一次性迁移标记（写入即视为已迁移，此后
 *  列表与 base_override 独立演化——移除迁移条目不会在下次挂载被重新种入）。 */
export const CUSTOM_BASES_MIGRATED_KEY = "serve.customBasesMigrated.v1";
/** tl2316：「启用 https」偏好键（本机语义，与地址簿同走 localStorage，跨会话
 *  持久）。tl2316 R2（用户 20261218 口径）：开关与存侧完全解耦——只喂 URL
 *  生成单点出口（LocalServerPage buildServeConnectURLFromBase →
 *  resolveBaseScheme）：无 scheme 的值按开关补 http://（默认关）或 https://
 *  （开）；带 scheme 的值=写死原样。地址簿条目（存裸）永不被开关改写。 */
export const SERVE_HTTPS_PREF_KEY = "serve.preferHttps.v1";

/** loadPreferHttps tolerates a missing/corrupted store: anything but the
 *  persisted "1" reads as OFF (the default). */
export function loadPreferHttps(): boolean {
  try {
    return window.localStorage.getItem(SERVE_HTTPS_PREF_KEY) === "1";
  } catch {
    return false;
  }
}

export function savePreferHttps(on: boolean): void {
  try {
    window.localStorage.setItem(SERVE_HTTPS_PREF_KEY, on ? "1" : "0");
  } catch {
    // 存储不可用（隐私模式等）：静默降级为会话内开关，本页功能不受影响。
  }
}

/** loadCustomBases tolerates a corrupted/foreign payload: any non-array or
 *  unparsable value degrades to an empty book instead of throwing at mount. */
export function loadCustomBases(): string[] {
  try {
    const raw = window.localStorage.getItem(CUSTOM_BASES_STORAGE_KEY);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.map((v) => String(v)).filter((v) => v !== "");
  } catch {
    return [];
  }
}

export function saveCustomBases(list: string[]): void {
  try {
    window.localStorage.setItem(CUSTOM_BASES_STORAGE_KEY, JSON.stringify(list));
  } catch {
    // 存储不可用（隐私模式等）：静默降级为会话内列表，连接功能不受影响。
  }
}

/** migrateLegacyCustomBase is the tl2205 R4 migration (pure, unit-testable):
 *  the tl1539-era single base_override becomes the FIRST element of the
 *  custom book - append semantics, nothing replaced or dropped. Empty legacy
 *  values are a no-op. tl2316 R2（用户 20261218 口径推翻 R1 存时拼头）: the
 *  seed is the RAW sanitized value (sanitizeBase: trim + trailing slashes,
 *  NO scheme added) - a bare legacy value seeds bare (switch-following at
 *  URL-generation time), a scheme-carrying legacy value seeds verbatim
 *  (= user-hardcoded semantics; the documented non-goal - no存量回退). */
export function migrateLegacyCustomBase(legacyBase: string, existing: string[]): string[] {
  const b = sanitizeBase(legacyBase);
  if (b === "") return existing;
  return existing.includes(b) ? existing : [b, ...existing];
}

export type ServeAddressPickerProps = {
  /** lan_hosts（后端枚举，best-first 排序梯 tl1536 不动）。可为空（纯 tunnel 场景）。 */
  builtinHosts: string[];
  /** 当前内置选中下标（父组件已 clamp）。 */
  activeBuiltinIdx: number;
  /** 当前生效的自定义 base（= base_override，trim 后；"" = 内置 lan 模式）。 */
  activeCustomBase: string;
  busy: boolean;
  /** 选中内置候选：父组件清 base_override 并切 hostIdx。 */
  onPickBuiltin: (idx: number) => void;
  /** 选中/切换自定义候选（传 "" = 清自定义回内置；编辑当前生效项亦走此通道）。 */
  onPickCustom: (base: string) => void;
};

/** ServeAddressPicker renders the address control row (picker button + gear)
 *  plus its two popovers: the candidate menu and the manage panel. It owns
 *  the custom address book (localStorage) and the legacy-base migration; the
 *  parent owns the backend override channel and the QR itself.
 *  tl2316 R2：本组件是纯存侧（sanitizeBase 存裸/原样，不拼 scheme）——
 *  「启用 https」开关只在父组件的 URL 生成出口消费，不再进本组件。 */
export function ServeAddressPicker({ builtinHosts, activeBuiltinIdx, activeCustomBase, busy, onPickBuiltin, onPickCustom }: ServeAddressPickerProps) {
  const t = useT();
  const [customBases, setCustomBases] = useState<string[]>(loadCustomBases);
  const [menuOpen, setMenuOpen] = useState(false);
  const [manageOpen, setManageOpen] = useState(false);
  const pickerBtnRef = useRef<HTMLButtonElement>(null);
  const gearBtnRef = useRef<HTMLButtonElement>(null);

  // R4 迁移：组件仅在 QR 块内挂载（= status 已就绪），挂载后一次性执行。
  // 迁移标记落 localStorage，防止「用户移除迁移条目后再挂载又被种回来」。
  const migrationDoneRef = useRef(false);
  useEffect(() => {
    if (migrationDoneRef.current) return;
    migrationDoneRef.current = true;
    try {
      if (window.localStorage.getItem(CUSTOM_BASES_MIGRATED_KEY)) return;
      window.localStorage.setItem(CUSTOM_BASES_MIGRATED_KEY, "1");
    } catch {
      return; // localStorage 不可用：跳过迁移（列表本就只在内存层降级）。
    }
    if (activeCustomBase.trim() === "") return;
    setCustomBases((cur) => {
      const next = migrateLegacyCustomBase(activeCustomBase, cur);
      saveCustomBases(next);
      return next;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // tl2316 R2：生效值与地址簿条目的比较全部走 sanitizeBase（存侧语义，
  // 不拼 scheme）——裸值与带 scheme 值是不同身份（后者=写死）。
  const normActive = sanitizeBase(activeCustomBase);
  const activeIsCustom = normActive !== "";
  // 按钮显示当前生效地址：自定义模式显示 base 本身（诚实显示实际生效值，
  // 即便它刚被编辑改名尚未刷新），内置模式显示选中 host。
  const shownBase = activeIsCustom ? activeCustomBase : builtinHosts[activeBuiltinIdx] ?? "";

  // ── 自定义地址簿 CRUD（列表即时更新 + 持久化）──
  const [addDraft, setAddDraft] = useState("");
  const [editIdx, setEditIdx] = useState<number | null>(null);
  const [editDraft, setEditDraft] = useState("");
  const [manageError, setManageError] = useState("");

  const closeManage = () => {
    setManageOpen(false);
    setEditIdx(null);
    setEditDraft("");
    setAddDraft("");
    setManageError("");
  };

  /** applyBook persists and updates the book in one step. */
  const applyBook = (next: string[]) => {
    setCustomBases(next);
    saveCustomBases(next);
  };

  const addEntry = () => {
    // tl2316 R2：存裸——trim/尾斜杠，不拼 scheme（开关只在 URL 生成侧）。
    const b = sanitizeBase(addDraft);
    if (b === "") {
      setManageError(t("localserver.qrAddrInvalid"));
      return;
    }
    if (customBases.includes(b)) {
      setManageError(t("localserver.qrAddrDup"));
      return;
    }
    applyBook([...customBases, b]);
    setAddDraft("");
    setManageError("");
  };

  const startEdit = (i: number) => {
    setEditIdx(i);
    setEditDraft(customBases[i] ?? "");
    setManageError("");
  };

  const saveEdit = () => {
    if (editIdx === null) return;
    // tl2316 R2：存裸——trim/尾斜杠，不拼 scheme；手写 scheme 原样保留。
    const b = sanitizeBase(editDraft);
    if (b === "") {
      setManageError(t("localserver.qrAddrInvalid"));
      return;
    }
    if (customBases.some((v, i) => i !== editIdx && v === b)) {
      setManageError(t("localserver.qrAddrDup"));
      return;
    }
    const prev = customBases[editIdx] ?? "";
    const next = customBases.map((v, i) => (i === editIdx ? b : v));
    applyBook(next);
    setEditIdx(null);
    setEditDraft("");
    setManageError("");
    // 编辑的正是当前生效项：base_override 同步改名，QR 与选中态保持一致。
    if (sanitizeBase(prev) === normActive && b !== normActive) onPickCustom(b);
  };

  const removeEntry = (i: number) => {
    const removed = customBases[i] ?? "";
    applyBook(customBases.filter((_, idx) => idx !== i));
    setManageError("");
    if (editIdx === i) {
      setEditIdx(null);
      setEditDraft("");
    }
    // 移除的正是当前生效项：清 base_override 回内置（诚实行为——生效地址
    // 不该指向一个已从地址簿删除的值；内置候选不受影响，R3 语义保持）。
    if (sanitizeBase(removed) === normActive) onPickCustom("");
  };

  const pickBuiltin = (idx: number) => {
    setMenuOpen(false);
    onPickBuiltin(idx);
  };

  const pickCustom = (base: string) => {
    setMenuOpen(false);
    onPickCustom(base);
  };

  return (
    <div style={{ display: "flex", gap: 6, alignItems: "center", width: "100%" }}>
            <button
        ref={pickerBtnRef}
        type="button"
        className="serve-addr-picker"
        data-testid="serve-addr-picker"
        aria-label={t("localserver.qrHostPick")}
        aria-haspopup="listbox"
        aria-expanded={menuOpen}
        disabled={busy}
        onClick={() => { setMenuOpen((v) => !v); closeManage(); }}
      >
        <span className="serve-addr-picker__value">{shownBase || "—"}</span>
        <span className="serve-addr-picker__caret" aria-hidden="true">▼</span>
      </button>
      <button
        ref={gearBtnRef}
        type="button"
        className="serve-addr-gear"
        data-testid="serve-addr-manage"
        aria-label={t("localserver.qrAddrManage")}
        title={t("localserver.qrAddrManage")}
        aria-haspopup="dialog"
        aria-expanded={manageOpen}
        disabled={busy}
        onClick={() => { setManageOpen((v) => !v); setMenuOpen(false); }}
      >
        <SettingsIcon size={15} />
      </button>

      {/* ① 候选菜单：内置组恒在（R3 追加不替换——自定义再多内置也不消失），
          自定义组仅在非空时显示组头（避免死行）。 */}
      <AnchoredPopover open={menuOpen} anchorRef={pickerBtnRef} onClose={() => setMenuOpen(false)} className="serve-addr-menu" placement="flip">
        <div role="listbox" aria-label={t("localserver.qrHostPick")}>
          <div className="serve-addr-menu__max">
            <div className="serve-addr-menu__group">{t("localserver.qrAddrGroupBuiltin")}</div>
            {builtinHosts.length === 0 ? (
              <div className="serve-addr-manage__empty" style={{ padding: "2px 10px 6px" }}>{t("localserver.qrAddrNoBuiltin")}</div>
            ) : (
              builtinHosts.map((h, i) => (
                <button
                  key={`builtin-${h}`}
                  type="button"
                  role="option"
                  aria-selected={!activeIsCustom && i === activeBuiltinIdx}
                  className={`serve-addr-menu__item${!activeIsCustom && i === activeBuiltinIdx ? " serve-addr-menu__item--active" : ""}`}
                  data-testid="serve-addr-option-builtin"
                  onClick={() => pickBuiltin(i)}
                >
                  <span className="serve-addr-menu__item-text">{h}</span>
                </button>
              ))
            )}
            {customBases.length > 0 && (
              <div className="serve-addr-menu__group">{t("localserver.qrAddrGroupCustom")}</div>
            )}
            {customBases.map((b) => (
              <button
                key={`custom-${b}`}
                type="button"
                role="option"
                aria-selected={sanitizeBase(b) === normActive}
                className={`serve-addr-menu__item${sanitizeBase(b) === normActive ? " serve-addr-menu__item--active" : ""}`}
                data-testid="serve-addr-option-custom"
                onClick={() => pickCustom(b)}
              >
                <span className="serve-addr-menu__item-text">{b}</span>
              </button>
            ))}
          </div>
        </div>
      </AnchoredPopover>

      {/* ② 管理面：添加 / 行内编辑 / 移除；操作即时反映进下拉并持久化。 */}
      <AnchoredPopover open={manageOpen} anchorRef={gearBtnRef} onClose={closeManage} className="serve-addr-manage" placement="flip">
        <div role="dialog" aria-label={t("localserver.qrAddrManage")}>
          <div className="serve-addr-manage__title">{t("localserver.qrAddrManage")}</div>
          <small className="serve-addr-manage__hint">{t("localserver.qrAddrHint")}</small>
          <div className="serve-addr-manage__list" data-testid="serve-addr-manage-list">
            {customBases.length === 0 ? (
              <div className="serve-addr-manage__empty">{t("localserver.qrAddrEmpty")}</div>
            ) : (
              customBases.map((b, i) => (
                editIdx === i ? (
                  <div key={`edit-${b}`} className="serve-addr-manage__row" data-testid="serve-addr-edit-row">
                    <input
                      className="mem-input"
                      type="text"
                      value={editDraft}
                      onChange={(e) => setEditDraft(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter") { e.preventDefault(); saveEdit(); }
                        if (e.key === "Escape") { e.preventDefault(); setEditIdx(null); setEditDraft(""); }
                      }}
                      aria-label={t("localserver.qrAddrEdit")}
                      style={{ flex: 1, minWidth: 0 }}
                    />
                    <button className="btn btn--secondary btn--small" type="button" onClick={saveEdit}>{t("localserver.qrAddrSave")}</button>
                    <button className="btn btn--secondary btn--small" type="button" onClick={() => { setEditIdx(null); setEditDraft(""); }}>{t("localserver.qrAddrCancel")}</button>
                  </div>
                ) : (
                  <div key={`row-${b}`} className="serve-addr-manage__row" data-testid="serve-addr-manage-row">
                    <span className={`serve-addr-manage__addr${sanitizeBase(b) === normActive ? " serve-addr-manage__addr--active" : ""}`} title={b}>{b}</span>
                    <button className="serve-addr-manage__icon" type="button" aria-label={t("localserver.qrAddrEdit")} title={t("localserver.qrAddrEdit")} onClick={() => startEdit(i)}>✎</button>
                    <button className="serve-addr-manage__icon" type="button" aria-label={t("localserver.qrAddrRemove")} title={t("localserver.qrAddrRemove")} onClick={() => removeEntry(i)}>🗑</button>
                  </div>
                )
              ))
            )}
          </div>
          <div className="serve-addr-manage__row">
            <input
              className="mem-input"
              type="text"
              value={addDraft}
              placeholder={t("localserver.qrAddrAddPlaceholder")}
              onChange={(e) => setAddDraft(e.target.value)}
              onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); addEntry(); } }}
              aria-label={t("localserver.qrAddrAdd")}
              data-testid="serve-addr-add-input"
              style={{ flex: 1, minWidth: 0 }}
            />
            <button className="btn btn--secondary btn--small" type="button" data-testid="serve-addr-add-btn" onClick={addEntry}>
              {t("localserver.qrAddrAdd")}
            </button>
          </div>
          {manageError ? <div className="serve-addr-manage__error" role="alert">{manageError}</div> : null}
        </div>
      </AnchoredPopover>
    </div>
  );
}
