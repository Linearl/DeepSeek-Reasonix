export function resolveViewedImagePath(name: string, args: string): string {
  if (name !== "view_image") return "";
  try {
    const value: unknown = JSON.parse(args);
    if (!value || typeof value !== "object" || Array.isArray(value)) return "";
    const path = (value as { path?: unknown }).path;
    return typeof path === "string" && path.trim() ? path : "";
  } catch { return ""; }
}

// tl2473: generate_image renders its saved attachments inline on the tool
// card via the same ViewedImageLazy channel as view_image. The tool lists one
// "generated-image: <workspace-relative path>" line per saved file in its
// text result — the same marker line the model reads. Bounded at 8: the tool
// itself caps n at 4, so a longer list means a tampered/history payload.
const MAX_GENERATED_IMAGE_PATHS = 8;

// tl2528: generate_speech carries the same marker-line contract, one
// "generated-audio: <workspace-relative path>" line per saved file. The tool
// emits exactly one audio per call, so the list stays tiny; the bound mirrors
// the image parser for tampered/history payload safety.
const MAX_GENERATED_AUDIO_PATHS = 4;

export function resolveGeneratedAudioPaths(output: string | undefined): string[] {
  if (!output) return [];
  const paths: string[] = [];
  for (const line of output.split("\n")) {
    const match = /^generated-audio: (.+)$/.exec(line.trim());
    if (!match) continue;
    const path = match[1].trim();
    if (!path || path.startsWith("<")) continue; // "<save failed: …>" markers stay text-only
    if (paths.includes(path)) continue;
    paths.push(path);
    if (paths.length >= MAX_GENERATED_AUDIO_PATHS) break;
  }
  return paths;
}

export function resolveGeneratedImagePaths(output: string | undefined): string[] {
  if (!output) return [];
  const paths: string[] = [];
  for (const line of output.split("\n")) {
    const match = /^generated-image: (.+)$/.exec(line.trim());
    if (!match) continue;
    const path = match[1].trim();
    if (!path || path.startsWith("<")) continue; // "<save failed: …>" markers stay text-only
    if (paths.includes(path)) continue;
    paths.push(path);
    if (paths.length >= MAX_GENERATED_IMAGE_PATHS) break;
  }
  return paths;
}
