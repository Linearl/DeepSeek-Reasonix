// tl2480: 聊天头像预设库（风格对齐 orca bot 头像的简洁几何/色块头像）。
//
// 预设以 SVG dataURL 内联在包里（不引外部资源/构建管线）：单条不足 1KB，
// 直接复用 tl2463 的 contactId→dataURL 存储映射与 SenderAvatar 回退链——
// 点选预设 = 把 dataURL 写进既有映射（预设/自定义同一条展示与持久化路径，
// 不新增第二套头像真相源）。未知/缺失资源由调用方降级：选择弹窗空态提示 +
// SenderAvatar 占位链（首字母/图标），绝不抛错。

export interface AvatarPreset {
  id: string;
  /** 短名：网格 aria-label 与图片加载失败时的首字符占位来源。 */
  label: string;
  /** 内联 SVG dataURL（data:image/svg+xml;charset=utf-8,...）。 */
  dataUrl: string;
}

function svgAvatarDataUrl(background: string, body: string): string {
  const svg =
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 96 96">` +
    `<rect width="96" height="96" fill="${background}"/>` +
    `<circle cx="48" cy="48" r="34" fill="#ffffff" fill-opacity="0.14"/>` +
    `${body}</svg>`;
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}

const PRESET_DEFS: ReadonlyArray<{ id: string; label: string; background: string; body: string }> = [
  // teal · 四角星
  { id: "a", label: "A", background: "#13a7a5", body: `<path d="M48 20l7 21 21 7-21 7-7 21-7-21-21-7 21-7z" fill="#ffffff"/>` },
  // blue · 圆环
  { id: "b", label: "B", background: "#2f6df6", body: `<circle cx="48" cy="48" r="20" fill="none" stroke="#ffffff" stroke-width="8"/>` },
  // violet · 菱形
  { id: "c", label: "C", background: "#7c3aed", body: `<rect x="31" y="31" width="34" height="34" rx="7" transform="rotate(45 48 48)" fill="#ffffff"/>` },
  // rose · 月牙
  { id: "d", label: "D", background: "#e11d48", body: `<path d="M48 22a26 26 0 1 0 26 26 20 20 0 0 1-26-26z" fill="#ffffff"/>` },
  // amber · 三角
  { id: "e", label: "E", background: "#f59e0b", body: `<path d="M48 24l25 43H23z" fill="#ffffff"/>` },
  // orange · 加号
  { id: "f", label: "F", background: "#f97316", body: `<path d="M42 23h12v19h19v12H54v19H42V54H23V42h19z" fill="#ffffff"/>` },
  // green · 水滴
  { id: "g", label: "G", background: "#22c55e", body: `<path d="M48 21c15 10 22 22 22 32a22 22 0 0 1-44 0c0-10 7-22 22-32z" fill="#ffffff"/>` },
  // sky · 双波
  { id: "h", label: "H", background: "#0ea5e9", body: `<path d="M20 42c9-9 19-9 28 0s19 9 28 0v14c-9 9-19 9-28 0s-19-9-28 0z" fill="#ffffff"/>` },
  // indigo · 柱状
  { id: "i", label: "I", background: "#4f46e5", body: `<rect x="24" y="42" width="11" height="30" rx="5" fill="#ffffff"/><rect x="42" y="26" width="11" height="46" rx="5" fill="#ffffff"/><rect x="60" y="34" width="11" height="38" rx="5" fill="#ffffff"/>` },
  // plum · 四瓣花
  { id: "j", label: "J", background: "#a21caf", body: `<circle cx="48" cy="31" r="11" fill="#ffffff"/><circle cx="48" cy="65" r="11" fill="#ffffff"/><circle cx="31" cy="48" r="11" fill="#ffffff"/><circle cx="65" cy="48" r="11" fill="#ffffff"/>` },
  // slate · 四圆点
  { id: "k", label: "K", background: "#475569", body: `<circle cx="35" cy="35" r="9" fill="#ffffff"/><circle cx="61" cy="35" r="9" fill="#ffffff"/><circle cx="35" cy="61" r="9" fill="#ffffff"/><circle cx="61" cy="61" r="9" fill="#ffffff"/>` },
  // coral · 闪电
  { id: "l", label: "L", background: "#fb7185", body: `<path d="M53 19L28 52h15l-5 25 25-35H48z" fill="#ffffff"/>` },
];

export const AVATAR_PRESETS: readonly AvatarPreset[] = PRESET_DEFS.map((preset) => ({
  id: preset.id,
  label: preset.label,
  dataUrl: svgAvatarDataUrl(preset.background, preset.body),
}));

/** 按 id 找预设；未知/缺失返回 null（调用方降级，不抛错）。 */
export function avatarPresetById(id: string): AvatarPreset | null {
  if (!id) return null;
  return AVATAR_PRESETS.find((preset) => preset.id === id) ?? null;
}
