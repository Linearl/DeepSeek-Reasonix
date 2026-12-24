// tl2463: 群聊发送者头像显示件（消息流行首 28px / 详情成员行 24px 同一只）。
//
// 回退链对标 orca Avatar（tmp/orca mobile/src/ui/components/Avatar.tsx）的
// 「Image → initials → icon」契约，按我方 token 体系落地：
//   1. 自定义 dataURL 加载成功 → cover 填充（--on 前 opacity 0，加载完成才
//      显示——回退层垫底，加载中不露白、不破行）；
//   2. 无自定义/加载失败（onError）→ 首字母色块（lib/avatarToneTokenFor 按
//      contactId 确定性指派既有 token，A4 占位稳定）；
//   3. 名称为空（无首字母）→ 通用人形图标（TypographySettings 预览同款）。
// 装饰性呈现（aria-hidden + alt=""）：行内 adjacent 已有显示名文本，读屏
// 不重复播报头像。
//
// 破坏即红（B2）：onError 缺失/不回退 → 头像停留裂图态，tl2463-sender-
// avatars 的 A4 用例必红。

import { useState } from "react";
import { UserRound } from "lucide-react";
import { avatarInitialOf, avatarToneTokenFor } from "../lib/channelAvatars";

export interface SenderAvatarProps {
  /** 存储键 + 色板确定性来源（消息流=m.sender；详情行=成员 contact）。 */
  contactId: string;
  /** 行内展示名（首字母回退来源；空名回退图标）。 */
  name: string;
  /** 自定义头像 dataURL（缺省=无自定义 → 占位链）。 */
  src?: string;
  /** 边长 px（消息行 28、详情成员行 24）。 */
  size: number;
}

export function SenderAvatar({ contactId, name, src, size }: SenderAvatarProps) {
  // 加载失败封禁（failedSrc）与加载完成放行（loadedSrc）分开记：同一 src
  // 失败一次即回退占位，不重试裂图；src 换新值时两个状态自然失效。
  const [failedSrc, setFailedSrc] = useState<string | null>(null);
  const [loadedSrc, setLoadedSrc] = useState<string | null>(null);
  const hasImage = Boolean(src) && src !== failedSrc;
  const imageLoaded = hasImage && src === loadedSrc;
  const initial = avatarInitialOf(name);
  const tone = avatarToneTokenFor(contactId);
  return (
    <span
      className={`channel-chat__avatar${imageLoaded ? " channel-chat__avatar--img" : ""}`}
      data-sender-avatar={contactId}
      aria-hidden="true"
      style={{
        width: size,
        height: size,
        fontSize: Math.max(10, Math.round(size * 0.42)),
        // 占位色全部经 var() 引用既有 token（color-ratchet 口径），文字色用
        // --text-on-color（tl1800 batch1 的「色块上文字」token）。
        background: `var(${tone})`,
        color: "var(--text-on-color)",
      }}
    >
      {!imageLoaded && (initial ? (
        <span className="channel-chat__avatarinitial">{initial}</span>
      ) : (
        <UserRound size={Math.max(12, Math.round(size * 0.55))} aria-hidden="true" />
      ))}
      {hasImage && (
        <img
          className={`channel-chat__avatarimg${imageLoaded ? " channel-chat__avatarimg--on" : ""}`}
          src={src}
          alt=""
          draggable={false}
          onLoad={() => setLoadedSrc(src ?? null)}
          onError={() => setFailedSrc(src ?? null)}
        />
      )}
    </span>
  );
}
