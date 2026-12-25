// tl2463: 群聊发送者头像的本地存储面与纯 helper。
//
// 定位（任务书 R2/R3/R5 + non-goals N3/N6）：头像 = **独立设置面**，不进
// contacts/会话元数据 SSOT，不塞 purpose 字段；消息流数据链路零改动。与
// collabChatMemory（tl1439）/ tl933 面板偏好同模式：localStorage 持久化，
// 不进桌面 config 数据面——存储失败只损失自定义头像/开关记忆，绝不阻塞
// 面板（A1 默认关、A5 持久两个验收的存储侧契约）。
//
// 键位（全局一个开关 + 一张 contactId→dataURL 选择映射 + 自定义头像库，
// R5 倾向的「全局开关、详情为入口」口径；会话与人类同表，键=contactId）：
//   - collabChat.senderAvatarsEnabled  开关（缺省/损坏值=false，A5 默认关）
//   - collabChat.senderAvatars.custom  JSON map（损坏 JSON → 视为无自定义；
//     tl2480 起值可为内置预设 SVG dataURL 或用户上传的 PNG dataURL）
//   - collabChat.senderAvatars.library JSON 数组（tl2480：自定义头像入库，
//     供预设选择弹窗复用；损坏 JSON → 视为空库）
//
// 图片规一化（normalizeAvatarImageFile）：上传文件 → 96×96 cover 裁切 →
// PNG dataURL。不规一化的原图 dataURL 会迅速吃满 localStorage 配额，拖垮
// 同仓其他 localStorage 面（composer 草稿/折叠记忆等）——压缩是 A3/A5 持久
// 的保护面而非美化面。

export const CHANNEL_AVATAR_ENABLED_KEY = "collabChat.senderAvatarsEnabled";
export const CHANNEL_AVATAR_CUSTOM_KEY = "collabChat.senderAvatars.custom";
/** tl2480：自定义头像库（预设弹窗网格中与内置预设同列复用）。 */
export const CHANNEL_AVATAR_LIBRARY_KEY = "collabChat.senderAvatars.library";
/** 自定义头像库上限：96px PNG 单条最大 80K 字符，24 条为配额留余量。 */
export const AVATAR_CUSTOM_LIBRARY_MAX = 24;

/** 规一化后的边长（px）。显示面最大 28px（消息行），3x DPI = 84px，96 留余。 */
export const AVATAR_MAX_EDGE = 96;
/**
 * dataURL 长度上限（字符）。96×96 PNG 实测 ≤ ~40KB（base64 ≈ 53K 字符）；
 * 上限拦的不是规一化产物，而是绕过规一化的异常超表——超限拒绝写入，
 * 返回失败（UI 走 avatarSetFailed 如实报错，不静默吞）。
 */
export const AVATAR_DATAURL_MAX_CHARS = 80_000;

/** 读取头像开关；缺省/损坏值=false（A1 默认关、A5 新装默认关）。 */
export function readSenderAvatarsEnabled(): boolean {
  try {
    return window.localStorage.getItem(CHANNEL_AVATAR_ENABLED_KEY) === "true";
  } catch {
    return false;
  }
}

export function writeSenderAvatarsEnabled(enabled: boolean): void {
  try {
    window.localStorage.setItem(CHANNEL_AVATAR_ENABLED_KEY, enabled ? "true" : "false");
  } catch {
    // 存储失败只损失开关记忆，不阻塞（collabChatMemory 同款口径）。
  }
}

export type ChannelAvatarMap = Record<string, string>;

function isValidAvatarDataUrl(value: unknown): value is string {
  return typeof value === "string" && value.startsWith("data:image/") && value.length <= AVATAR_DATAURL_MAX_CHARS;
}

function sanitizeAvatarMap(raw: unknown): ChannelAvatarMap {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return {};
  const out: ChannelAvatarMap = {};
  for (const [key, value] of Object.entries(raw as Record<string, unknown>)) {
    if (!key) continue;
    if (isValidAvatarDataUrl(value)) out[key] = value;
  }
  return out;
}

/** 读取自定义头像映射；损坏 JSON/非法条目（非 data:image/ URL）一律剔除。 */
export function readChannelAvatars(): ChannelAvatarMap {
  try {
    const raw = window.localStorage.getItem(CHANNEL_AVATAR_CUSTOM_KEY);
    if (!raw) return {};
    return sanitizeAvatarMap(JSON.parse(raw));
  } catch {
    return {};
  }
}

/**
 * 写入/移除一条自定义头像。dataUrl=null=移除。
 * 返回 false = 校验失败或存储写失败（配额满等）——调用方据此报错，
 * 不静默；返回 true = localStorage 已落盘（A3 持久读回同值）。
 */
export function writeChannelAvatar(contactId: string, dataUrl: string | null): boolean {
  if (!contactId) return false;
  try {
    const next = readChannelAvatars();
    if (dataUrl === null) {
      if (!(contactId in next)) return true; // 幂等移除=成功
      delete next[contactId];
    } else {
      if (!isValidAvatarDataUrl(dataUrl)) return false;
      next[contactId] = dataUrl;
    }
    window.localStorage.setItem(CHANNEL_AVATAR_CUSTOM_KEY, JSON.stringify(next));
    return true;
  } catch {
    return false;
  }
}

function sanitizeAvatarLibrary(raw: unknown): string[] {
  if (!Array.isArray(raw)) return [];
  const out: string[] = [];
  for (const value of raw) {
    if (isValidAvatarDataUrl(value) && !out.includes(value)) out.push(value);
  }
  return out.slice(0, AVATAR_CUSTOM_LIBRARY_MAX);
}

/** 读取自定义头像库；损坏 JSON/非法条目/重复项一律剔除（不裂面）。 */
export function readCustomAvatarLibrary(): string[] {
  try {
    const raw = window.localStorage.getItem(CHANNEL_AVATAR_LIBRARY_KEY);
    if (!raw) return [];
    return sanitizeAvatarLibrary(JSON.parse(raw));
  } catch {
    return [];
  }
}

/**
 * 追加一张自定义头像进库并落盘（幂等：已存在直接成功）。返回 false =
 * 非法 URL / 库满 / 存储写失败——调用方据此如实报错，不静默；返回 true =
 * localStorage 已更新（下次打开弹窗仍可见可复用）。
 */
export function addCustomAvatarToLibrary(dataUrl: string): boolean {
  if (!isValidAvatarDataUrl(dataUrl)) return false;
  try {
    const current = readCustomAvatarLibrary();
    if (current.includes(dataUrl)) return true;
    if (current.length >= AVATAR_CUSTOM_LIBRARY_MAX) return false;
    const next = [dataUrl, ...current];
    window.localStorage.setItem(CHANNEL_AVATAR_LIBRARY_KEY, JSON.stringify(next));
    return true;
  } catch {
    return false;
  }
}

/** 行内展示名 → 回退首字母（首个字形；CJK 取首字，空名回退通用图标）。 */
export function avatarInitialOf(name: string): string {
  const trimmed = name.trim();
  if (!trimmed) return "";
  return Array.from(trimmed)[0].toUpperCase();
}

/**
 * 占位色板（tl2463）：全部既有 CSS token（check-theme-token-contract 合法
 * var() 引用），按 contactId FNV-1a 确定性指派——同一成员恒同色，跨重进
 * 稳定（A4 占位稳定），无新 CSS 常量（color-ratchet 不动）。
 */
export const AVATAR_TONE_TOKENS = [
  "--ctx-prompt",
  "--ctx-completion",
  "--ctx-reasoning",
  "--ctx-amber",
  "--ctx-violet",
  "--ctx-rose",
  "--im-feishu",
  "--im-weixin",
] as const;

export function avatarToneTokenFor(contactId: string): string {
  let hash = 0x811c9dc5;
  for (let i = 0; i < contactId.length; i += 1) {
    hash ^= contactId.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  return AVATAR_TONE_TOKENS[hash % AVATAR_TONE_TOKENS.length];
}

/**
 * 上传文件 → 96×96 cover 裁切 PNG dataURL。浏览器面（FileReader/Image/
 * canvas），失败 reject（Error.message 为机器可读短码），调用方统一走
 * avatarSetFailed 文案如实报错（A4 失败不裂图）。非图片/解码失败/画布
 * 不可用都 reject，绝不把原图原样入库。
 */
export function normalizeAvatarImageFile(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    if (!file || !file.type.startsWith("image/")) {
      reject(new Error("not-image"));
      return;
    }
    const reader = new FileReader();
    reader.onerror = () => reject(new Error("read-failed"));
    reader.onload = () => {
      const raw = typeof reader.result === "string" ? reader.result : "";
      if (!raw.startsWith("data:image/")) {
        reject(new Error("not-image"));
        return;
      }
      const image = new Image();
      image.onerror = () => reject(new Error("decode-failed"));
      image.onload = () => {
        try {
          const width = image.naturalWidth;
          const height = image.naturalHeight;
          if (!width || !height) {
            reject(new Error("decode-failed"));
            return;
          }
          const canvas = document.createElement("canvas");
          canvas.width = AVATAR_MAX_EDGE;
          canvas.height = AVATAR_MAX_EDGE;
          const ctx = canvas.getContext("2d");
          if (!ctx) {
            reject(new Error("canvas-unavailable"));
            return;
          }
          // cover：等比放大到覆盖 96×96，居中裁切（头像不变形）。
          const scale = Math.max(AVATAR_MAX_EDGE / width, AVATAR_MAX_EDGE / height);
          const drawnW = Math.max(1, Math.round(width * scale));
          const drawnH = Math.max(1, Math.round(height * scale));
          ctx.drawImage(image, (AVATAR_MAX_EDGE - drawnW) / 2, (AVATAR_MAX_EDGE - drawnH) / 2, drawnW, drawnH);
          const out = canvas.toDataURL("image/png");
          if (!out.startsWith("data:image/") || out.length > AVATAR_DATAURL_MAX_CHARS) {
            reject(new Error("encode-failed"));
            return;
          }
          resolve(out);
        } catch (error) {
          reject(error instanceof Error ? error : new Error("normalize-failed"));
        }
      };
      image.src = raw;
    };
    reader.readAsDataURL(file);
  });
}
