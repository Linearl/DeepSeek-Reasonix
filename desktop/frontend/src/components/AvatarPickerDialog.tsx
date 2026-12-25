// tl2480: 头像预设选择弹窗（群详情成员行点头像打开）。
//
// 交互：网格陈列内置预设（≥8）+ 已入库自定义头像，点选即生效并持久化（写
// 既有 contactId→dataURL 映射，重开仍在）；底部「添加自定义头像」为二级
// 入口——选图走 tl2463 的 96×96 PNG 规一化管线，成功后入库（自定义库）+ 选中，
// 新头像留在网格里可复选。弹窗 portal 到 body：不被抽屉裁剪，宿主点外关闭
// 守卫已豁免 .modal-backdrop（ChannelChatPanel tl1369 口径）。
//
// 降级：预设资源缺失（presets 为空）显示空态提示不崩，自定义入口照常可用；
// 单张加载失败走 SenderAvatar 首字母占位链（回退链本身不动）。

import { useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ImageUp } from "lucide-react";
import { ModalCloseButton } from "./ModalCloseButton";
import { SenderAvatar } from "./SenderAvatar";
import { useT } from "../lib/i18n";
import { AVATAR_PRESETS, type AvatarPreset } from "../lib/avatarPresets";
import { normalizeAvatarImageFile } from "../lib/channelAvatars";
import { addCustomAvatarToLibrary, setChannelAvatar, useChannelAvatarsStore } from "../store/channelAvatars";

export interface AvatarPickerDialogProps {
  contactId: string;
  contactName: string;
  onClose: () => void;
  /** 预设集合（缺省=内置库；空数组=库缺失降级态——空态提示 + 自定义入口仍可用）。 */
  presets?: readonly AvatarPreset[];
}

export function AvatarPickerDialog({ contactId, contactName, onClose, presets = AVATAR_PRESETS }: AvatarPickerDialogProps) {
  const t = useT();
  const titleId = useId();
  const closeRef = useRef<HTMLButtonElement>(null);
  const restoreRef = useRef<HTMLElement | null>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const currentSrc = useChannelAvatarsStore((s) => s.avatars[contactId]);
  const library = useChannelAvatarsStore((s) => s.library);
  const [failed, setFailed] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    restoreRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    closeRef.current?.focus();
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      onClose();
    };
    document.addEventListener("keydown", onKey, true);
    return () => {
      document.removeEventListener("keydown", onKey, true);
      if (restoreRef.current?.isConnected) restoreRef.current.focus();
    };
  }, [onClose]);

  const choose = (dataUrl: string): void => {
    setFailed(false);
    if (!setChannelAvatar(contactId, dataUrl)) {
      setFailed(true);
      return;
    }
    onClose();
  };

  const chooseFile = async (file: File | null): Promise<void> => {
    setFailed(false);
    if (!file) return;
    setBusy(true);
    try {
      const dataUrl = await normalizeAvatarImageFile(file);
      if (!addCustomAvatarToLibrary(dataUrl) || !setChannelAvatar(contactId, dataUrl)) {
        setFailed(true);
        return;
      }
      // 成功留在弹窗：新头像已入库并选中，网格中即时可见、可继续复选。
    } catch {
      setFailed(true);
    } finally {
      setBusy(false);
    }
  };

  const hasAny = presets.length > 0 || library.length > 0;
  const pickTitle = t("collabGroup.chat.avatarPickTitle", { name: contactName });

  return createPortal(
    <div
      className="modal-backdrop avatar-picker-backdrop"
      role="presentation"
      onMouseDown={(event) => { if (event.target === event.currentTarget) onClose(); }}
    >
      <div className="modal avatar-picker-dialog" role="dialog" aria-modal="true" aria-labelledby={titleId}>
        <div className="avatar-picker__head">
          <span id={titleId} className="avatar-picker__title">{pickTitle}</span>
          <ModalCloseButton ref={closeRef} label={t("collabGroup.close")} onClick={onClose} />
        </div>
        {hasAny ? (
          <div className="avatar-picker__grid" role="group" aria-label={pickTitle}>
            {presets.map((preset) => {
              const selected = currentSrc === preset.dataUrl;
              const label = t("collabGroup.chat.avatarPresetLabel", { name: preset.label });
              return (
                <button
                  key={`preset:${preset.id}`}
                  type="button"
                  className={`avatar-picker__tile${selected ? " avatar-picker__tile--selected" : ""}`}
                  data-avatar-preset={preset.id}
                  aria-pressed={selected}
                  aria-label={label}
                  title={label}
                  onClick={() => choose(preset.dataUrl)}
                >
                  <SenderAvatar contactId={`preset:${preset.id}`} name={preset.label} src={preset.dataUrl} size={40} />
                </button>
              );
            })}
            {library.map((dataUrl, index) => {
              const selected = currentSrc === dataUrl;
              const label = t("collabGroup.chat.avatarCustomLabel", { n: index + 1 });
              return (
                <button
                  key={`custom:${index}`}
                  type="button"
                  className={`avatar-picker__tile${selected ? " avatar-picker__tile--selected" : ""}`}
                  data-avatar-custom={index}
                  aria-pressed={selected}
                  aria-label={label}
                  title={label}
                  onClick={() => choose(dataUrl)}
                >
                  <SenderAvatar contactId={`custom:${index}`} name={String(index + 1)} src={dataUrl} size={40} />
                </button>
              );
            })}
          </div>
        ) : (
          <div className="avatar-picker__empty">{t("collabGroup.chat.avatarPickEmpty")}</div>
        )}
        <div className="avatar-picker__foot">
          <button
            type="button"
            className="btn btn--secondary btn--small"
            disabled={busy}
            onClick={() => fileRef.current?.click()}
          >
            <ImageUp size={14} aria-hidden="true" />
            {t("collabGroup.chat.avatarAddCustom")}
          </button>
          <input
            ref={fileRef}
            className="avatar-picker__file"
            type="file"
            accept="image/*"
            aria-label={t("collabGroup.chat.avatarAddCustom")}
            onChange={(event) => {
              const file = event.target.files?.[0] ?? null;
              event.target.value = "";
              void chooseFile(file);
            }}
          />
          {failed && <span className="avatar-picker__error" role="alert">{t("collabGroup.chat.avatarSetFailed")}</span>}
        </div>
      </div>
    </div>,
    document.body,
  );
}
