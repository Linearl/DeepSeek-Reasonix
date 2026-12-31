// 一次工具调用里由宿主算出的「代理解析元数据」。use_capability 的 Name/Args 保持
// 提供方可见的代理信封，真实目标只写在 resolvedName/capabilityId 里：
// internal/agent/execute_one.go:50-57 → agent.go:3664-3687（ToolDispatch，Refreshed）
// 与 execute_batch_audit.go:16-36（ToolResult），桥接到前端 useController.ts 的
// resolvedName/capabilityId 字段。
export interface ResolvedToolMeta {
  resolvedName?: string;
  capabilityId?: string;
  output?: string;
}

function parseObject(raw: string): Record<string, unknown> | null {
  try {
    const value: unknown = JSON.parse(raw);
    return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : null;
  } catch { return null; }
}

function nonEmptyPath(value: unknown): string {
  return typeof value === "string" && value.trim() ? value : "";
}

// tl2320 r3：从能力代理信封里取真正分发给 view_image 的 path。Go 侧
// parseUseCapabilityArgs / ResolveCall（usecapability_mcp_arguments.go:554-640、
// usecapability.go:303-384）对注册表工具会成功分发三种形态：
//   ① 标准：arguments 是目标工具自己的参数对象 {path}；
//   ② 参数铺在信封顶层、没有 arguments（task 457 spread，宿主合并后分发）；
//   ③ capability_id 嵌在 arguments 里被提升（task 728，path 同样在 arguments 内）。
// action 按 Go 侧同款 trim+小写规整（:559）。字符串化 arguments 只对 mcp-tool: 目标
// 解包，对 tool: 目标到不了成功态，所以这里同样不解析。
function proxiedViewImagePath(args: string): string {
  const envelope = parseObject(args);
  if (!envelope) return "";
  if (typeof envelope.action !== "string" || envelope.action.trim().toLowerCase() !== "call") return "";
  const target = envelope.arguments === undefined || envelope.arguments === null ? envelope : envelope.arguments;
  if (!target || typeof target !== "object" || Array.isArray(target)) return "";
  return nonEmptyPath((target as Record<string, unknown>).path);
}

// view_image 成功时宿主写出的结果行（internal/tool/builtin/viewimage.go:100）：
// `[image: <mime>, <宽>x<高>] <宿主解析后的显示路径>`；代理的自愈备注只会追加在其后
// （usecapability.go:179-184）。信封被宿主改写后（双层信封解包 task 212、键名/值内
// 控制字符清洗 tl1310/tl2469）arguments 里取不到 path，这一行仍记录真正读过的文件。
const VIEWED_IMAGE_OUTPUT_LINE = /^\[image: [^,\]\s]+, \d+x\d+\] (.+)$/;

function viewedImageOutputPath(output: string | undefined): string {
  if (!output) return "";
  const match = VIEWED_IMAGE_OUTPUT_LINE.exec(output.split("\n", 1)[0] ?? "");
  return match ? match[1].trim() : "";
}

// resolveViewedImagePath 是单卡（ToolCard）与只读批次（ReadOnlyBatch）共用的唯一
// 看图解析入口。只认「成功的真实看图调用」——成功态由调用方的 status 门把关：
//   · 直接调用 view_image：path 在顶层参数（口径不变）；
//   · 经能力代理（tl2320 r3）：必须由宿主解析到 view_image（resolvedName）。
//     inspect/list/search 走 resolveDiscovery 不设 TargetName
//     （usecapability_inspect.go:16-55），模型自称的 capability_id 不算数；不可用
//     解析虽设 TargetName 但带 errMsg（usecapability.go:622-628 +
//     resolved_skip.go:31-33），落到 error 态被挡在门外。路径先取信封，信封被宿主
//     自愈改写时退到宿主结果行——两者都是宿主确认过的「真实读过的文件」。
export function resolveViewedImagePath(name: string, args: string, resolved?: ResolvedToolMeta): string {
  if (name === "view_image") {
    const value = parseObject(args);
    return value ? nonEmptyPath(value.path) : "";
  }
  if (name === "use_capability" && resolved?.resolvedName === "view_image") {
    return proxiedViewImagePath(args) || viewedImageOutputPath(resolved.output);
  }
  return "";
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
