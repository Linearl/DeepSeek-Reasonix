// tl2653 —— 「未分组」虚拟分组区（对照 GC 端 SessionOrganizationProjection 的
// UngroupedHeader 形态，任务书 tl2653）：分区花名册里存在自定义分组、且仍有
// 未入组会话时，在全部普通组之前渲染「未分组」区头（分组头+计数，收起只藏
// children、头与计数保留，GC 同款）。分区里一个组都没有时保持旧平铺（不伪造
// 层级，GC 端 nodes.isEmpty 同款闸）；全会话已入组时本区整个不出现。
//
// 纯渲染期虚拟分组：__ungrouped__ 是保留键，永不写入会话分组花名册——归属的
// 唯一真相源仍是花名册本身。折叠态复用既有 sessionGroupCollapsed 持久化通道
// （UX 态，同普通分组；GC 端 sectionCollapsed 同款），不属于「落库」。
// 计数口径：读本组件收到的 children 渲染清单（classic 截断模式下随窗口收缩，
// 与组徽标读持久花名册的 #9518 口径不同——未分组无花名册可读，见任务实施报告）。
import type { ReactNode } from "react";
import type { Translator } from "../lib/i18n";
import type { ProjectNode } from "../lib/types";
import type { ProjectTreeOrganizationController } from "./ProjectTreeOrganization";

/** 「未分组」区的保留键（折叠态、测试钉共用）。真实分组 id 一律是 `group-*`
 *  形式（createGroup/createSubGroup 生成），永远不会与之冲突。对照 GC 端
 *  SESSION_ORG_UNGROUPED_KEY。 */
export const SESSION_GROUP_UNGROUPED_KEY = "__ungrouped__";

export function ProjectTreeUngroupedSection({
  children,
  organizationKey,
  organization,
  renderNode,
  depth,
  section,
  visible,
  t,
}: {
  /** 本分区的会话行（调用方已做 classic 截断时即窗口清单） */
  children: ProjectNode[];
  /** 分区组织键（"global|" / "project|<root>"）——折叠态与花名册都按它读写 */
  organizationKey: string;
  organization: ProjectTreeOrganizationController;
  renderNode: (node: ProjectNode, depth: number, section: "pinned" | "projects", visible: boolean) => ReactNode;
  depth: number;
  section: "pinned" | "projects";
  visible: boolean;
  t: Translator;
}): ReactNode {
  const groups = organization.groupsForKey(organizationKey);
  const groupedIDs = new Set(groups.flatMap((group) => group.topicIds ?? []));
  const ungrouped = children.filter((child) => !groupedIDs.has(child.topicId ?? ""));
  // 平铺回退：分区无任何自定义分组，或全会话已入组——旧行为逐字节保留。
  if (groups.length === 0 || ungrouped.length === 0) {
    return <>{ungrouped.map((child) => renderNode(child, depth, section, visible))}</>;
  }
  const collapsed = organization.groupCollapsed(organizationKey, SESSION_GROUP_UNGROUPED_KEY);
  const toggle = () => organization.toggleGroup(organizationKey, SESSION_GROUP_UNGROUPED_KEY);
  // 区头缩进走会话分组头同一条公式（8 + (depth - 1) * 16，task 313 列位），
  // 视觉复用分组头的 chevron/title/count 三个内部件；容器类名单独一族，
  // 不进 .project-tree__group——既有测试按该类数行/定位行不受影响。
  return <>
    <div
      role="button"
      tabIndex={0}
      aria-expanded={!collapsed}
      className={`project-tree__ungrouped-main${collapsed ? " project-tree__ungrouped-main--collapsed" : ""}`}
      style={{ paddingLeft: 8 + (depth - 1) * 16 }}
      title={t("projectTree.ungroupedGroup")}
      onClick={toggle}
      onKeyDown={(event) => {
        if (event.key !== "Enter" && event.key !== " ") return;
        event.preventDefault();
        toggle();
      }}
    >
      <span className="project-tree__group-chevron" aria-hidden="true">{collapsed ? "▸" : "▾"}</span>
      <span className="project-tree__group-title">{t("projectTree.ungroupedGroup")}</span>
      <span className="project-tree__group-count">{ungrouped.length}</span>
    </div>
    {!collapsed && ungrouped.map((child) => renderNode(child, depth, section, visible))}
  </>;
}
