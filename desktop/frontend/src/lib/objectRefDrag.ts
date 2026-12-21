// tl2409 批 A（R1/R3）：五类对象拖入输入框的统一拖放载荷。
//
// 单一自定义类型 + kind 字段（任务书 R1 拍板：不另造第二种键）。标签页 /
// 会话行 / 项目 / 项目分组在原生拖动中保留各自既有类型与原值格式（树内
// 消费者一行不改），只追加本类型；会话分组走指针手势（R2），松手到输入框
// 时经 emitObjectRefDrop 通知（不经过 dataTransfer）。
//
// 硬约束（R3）：只接受当前应用可核实的来源、类型与标识；无效载荷一律
// 返回 null，由接收端忽略，绝不降级插入裸 ID。

export const OBJECT_REF_DRAG_TYPE = "application/x-reasonix-object-ref";

// tl2409 批 A（R2）：会话分组指针手势松手到输入框的落点通知事件名。
// 手势不经过 HTML5 拖放（无 dataTransfer），Composer 以 window 事件收货。
export const OBJECT_REF_DROP_EVENT = "reasonix:object-ref-drop";

export type ObjectRefKind = "session" | "topicGroup" | "project" | "projectGroup";

export interface ObjectRefDragPayload {
  kind: ObjectRefKind;
  /** 稳定标识：session=topicId、topicGroup=分组节点 id、project=projectDragKey、projectGroup=group.id */
  id: string;
  /** 显示标题（拖出端已按显示名剥活动前缀；接收端再做单行规整） */
  title: string;
  /** session：可靠主题 ID（非标签 ID）；其余 kind 不带 */
  topicId?: string;
  /** 所属项目显示名（缺省 → 条目文案省略所属项目段） */
  projectName?: string;
  /** 项目根路径（缺省 → 条目文案只留项目名） */
  projectRoot?: string;
}

const OBJECT_REF_KINDS: ReadonlySet<string> = new Set(["session", "topicGroup", "project", "projectGroup"]);

// 上限只为拦截异常载荷（同应用内写入端可控），不是业务约束。
const MAX_FIELD_LENGTH = 500;

function plausibleString(value: unknown): value is string {
  return typeof value === "string" && value.length > 0 && value.length <= MAX_FIELD_LENGTH;
}

function plausibleOptionalString(value: unknown): value is string | undefined {
  return value === undefined || plausibleString(value);
}

// parseObjectRefDragPayload 校验并归一化一个未知对象。任何字段形态不符
// （kind 不在四类、id 为空、字段超长）都判整体无效——不降级、不裁剪。
export function parseObjectRefDragPayload(raw: unknown): ObjectRefDragPayload | null {
  if (!raw || typeof raw !== "object") return null;
  const candidate = raw as Record<string, unknown>;
  if (!OBJECT_REF_KINDS.has(String(candidate.kind))) return null;
  if (!plausibleString(candidate.id) || !plausibleString(candidate.title)) return null;
  if (!plausibleOptionalString(candidate.topicId)) return null;
  if (!plausibleOptionalString(candidate.projectName)) return null;
  if (!plausibleOptionalString(candidate.projectRoot)) return null;
  // session 必须带可靠主题 ID 才可寻址（任务书 R1：不能把任意标签 ID 当会话 ID；
  // 拖出端无可靠主题身份时不写本类型）。
  if (candidate.kind === "session" && !plausibleString(candidate.topicId)) return null;
  return {
    kind: candidate.kind as ObjectRefKind,
    id: candidate.id,
    title: candidate.title,
    ...(candidate.topicId !== undefined ? { topicId: candidate.topicId } : {}),
    ...(candidate.projectName !== undefined ? { projectName: candidate.projectName } : {}),
    ...(candidate.projectRoot !== undefined ? { projectRoot: candidate.projectRoot } : {}),
  };
}

// 拖出端注册函数：五个源共用同一写入形态（R1「五个源共享同一对象结构和
// 注册函数」）。调用点保证只追加本类型，不改既有类型值。
export function writeObjectRefDrag(dataTransfer: DataTransfer, payload: ObjectRefDragPayload): void {
  try {
    dataTransfer.setData(OBJECT_REF_DRAG_TYPE, JSON.stringify(payload));
  } catch {
    // 个别宿主对自定义 MIME 限制——静默放弃：拖出端不能因引用载荷失败
    // 而破坏既有树内拖动（effectAllowed 等在调用点已先行设置）。
  }
}

export function hasObjectRefDrag(dataTransfer: DataTransfer): boolean {
  return Array.from(dataTransfer.types).includes(OBJECT_REF_DRAG_TYPE);
}

export function readObjectRefDrag(dataTransfer: DataTransfer): ObjectRefDragPayload | null {
  if (!hasObjectRefDrag(dataTransfer)) return null;
  try {
    return parseObjectRefDragPayload(JSON.parse(dataTransfer.getData(OBJECT_REF_DRAG_TYPE)));
  } catch {
    return null;
  }
}

// ── 会话分组指针手势的落点通知（R2）─────────────────────────────────────────

export interface ObjectRefDropDetail {
  payload: ObjectRefDragPayload;
}

// emitObjectRefDrop 由 ProjectTreeOrganization 的手势 finish 调用（pointerup
// 命中输入框落点）。同步派发；无监听者（无输入框挂载）时安全无事。
export function emitObjectRefDrop(payload: ObjectRefDragPayload): void {
  if (typeof window === "undefined") return;
  window.dispatchEvent(new CustomEvent<ObjectRefDropDetail>(OBJECT_REF_DROP_EVENT, { detail: { payload } }));
}

// 返回解绑函数。detail 形态不符时静默忽略（防御跨版本事件残响）。
export function onObjectRefDrop(handler: (payload: ObjectRefDragPayload) => void): () => void {
  if (typeof window === "undefined") return () => {};
  const listener = (event: Event) => {
    const detail = (event as CustomEvent<ObjectRefDropDetail>).detail;
    if (!detail || typeof detail !== "object") return;
    const payload = parseObjectRefDragPayload(detail.payload);
    if (payload) handler(payload);
  };
  window.addEventListener(OBJECT_REF_DROP_EVENT, listener);
  return () => window.removeEventListener(OBJECT_REF_DROP_EVENT, listener);
}
