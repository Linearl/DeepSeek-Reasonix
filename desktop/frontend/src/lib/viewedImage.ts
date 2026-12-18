export function resolveViewedImagePath(name: string, args: string): string {
  if (name !== "view_image") return "";
  try {
    const value: unknown = JSON.parse(args);
    if (!value || typeof value !== "object" || Array.isArray(value)) return "";
    const path = (value as { path?: unknown }).path;
    return typeof path === "string" && path.trim() ? path : "";
  } catch { return ""; }
}
