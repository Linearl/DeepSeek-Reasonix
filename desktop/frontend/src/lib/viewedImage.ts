import type { ToolItem } from "./transcriptRows";

// view_image caps a single contact sheet at 16 cells. Repeated cells keep their position.
const MAX_VIEWED_IMAGE_PATHS = 16;

function parseObject(raw: string): Record<string, unknown> | null {
  try {
    const value: unknown = JSON.parse(raw);
    return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : null;
  } catch { return null; }
}

function isPath(value: unknown): value is string {
  return typeof value === "string" && value.trim() !== "" && !value.includes("\0");
}

function viewedPaths(value: Record<string, unknown> | null): string[] {
  if (!value) return [];
  if (value.paths != null) {
    if (value.path != null || !Array.isArray(value.paths)) return [];
    return value.paths.slice(0, MAX_VIEWED_IMAGE_PATHS).filter(isPath);
  }
  return isPath(value.path) ? [value.path] : [];
}

// A host-healed proxy envelope can lack the arguments that were actually dispatched.
// Only the host's leading image receipt is authoritative, never a trailing note.
function viewedOutputPaths(output: string | undefined): string[] {
  if (!output) return [];
  const [head, ...lines] = output.split(/\r?\n/, MAX_VIEWED_IMAGE_PATHS + 1);
  const single = /^\[image: [^,\]\s]+, \d+x\d+\] (.+)$/.exec(head);
  if (single && isPath(single[1])) return [single[1].trim()];
  if (!/^\[contact sheet: image\/png, \d+x\d+, \d+ columns x \d+ rows\]$/.test(head)) return [];
  const paths: string[] = [];
  for (const line of lines) {
    const match = /^(\d+)\. \(row \d+, column \d+\) (.+)$/.exec(line);
    if (!match || Number(match[1]) !== paths.length + 1 || !isPath(match[2])) break;
    paths.push(match[2]);
  }
  return paths;
}

export type ToolImages = { kind: "generated" | "viewed"; paths: string[] };

export function resolveToolImages(item: ToolItem, data?: { args: string; output: string }): ToolImages | undefined {
  if (item.status !== "done") return;
  // Trust host dispatch metadata only. A capability_id in a list/inspect envelope is not a call.
  const proxy = item.name === "use_capability";
  const name = proxy ? item.resolvedName : item.name;
  if (name !== "view_image" && name !== "generate_image") return;
  const kind = name === "generate_image" ? "generated" : "viewed";
  if (!data && item.imagePaths?.length) return { kind, paths: item.imagePaths };
  const output = data?.output ?? item.output;
  const args = proxy || kind === "viewed" ? parseObject(data?.args ?? item.args) : null;
  if (proxy && args && (typeof args.action !== "string" || args.action.trim().toLowerCase() !== "call")) return;
  if (kind === "generated") return { kind, paths: resolveGeneratedImagePaths(output) };
  if (!proxy) return { kind, paths: viewedPaths(args) };
  const target = args?.arguments ?? args;
  const paths = target && typeof target === "object" && !Array.isArray(target)
    ? viewedPaths(target as Record<string, unknown>) : [];
  return { kind, paths: paths.length ? paths : viewedOutputPaths(output) };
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
