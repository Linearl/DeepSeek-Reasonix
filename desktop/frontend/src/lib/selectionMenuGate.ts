// tl2144 r3: TranscriptSelectionMenu 的 enabled 门按功能拆分（纯函数，供
// App.tsx 挂载点消费与组合断言测试）。
//
// 门的存在语义（上游 0152a8ebf5 "keep transcript selections from routing
// across sessions"）：菜单的会话绑定动作——加入会话（onAddToChat）与侧查询
// （onQuickAction → RunSelectionSideQuery）——在点击时刻解析「活动会话
// tab」，因此需要 activeTabId 在位、tab 非 readOnly、无 decision surface
// 接管、非 bot 详情页（sidebarImDetailConnection）、非 hydrate 占位期
// （占位期可见的"转录"不是真转录，选区会路由错）。
//
// tl2144 r3 缺口：协作中心两面（信件/聊天，hub overlay 内）的复制通道
// 不依赖会话，但旧门一刀切——无活动会话进入协作面时整个菜单（含复制）
// 不安装监听。修法=按功能拆而非绕过：
//   - enabled（含复制/右键菜单/划选工具条）：会话门通过，或协作面激活；
//   - allowSessionActions（会话绑定动作的 props 通行权）：会话门通过且
//     协作面未激活——协作面激活时底层会话 composer 不可见，动作目标
//     不存在，挂上只会复刻 0152a8ebf5 要防的"看不见的去向"。
export interface SelectionMenuGateInput {
  /** 活动会话 tab id（Go 侧；协作 tab 是前端伪实体，不改变它）。App 层为
   *  string | undefined，此处放宽接收、门内 Boolean 归一。 */
  activeTabId: string | null | undefined;
  activeTabReadOnly: boolean;
  /** 决策面接管（审批/提问/mcp/扩展表单等）期间的非空 kinds。 */
  decisionSurfaceActive: boolean;
  /** bot 详情页激活（sidebarImConnections 详情投影非空）。 */
  sidebarImDetailConnectionActive: boolean;
  /** hydrate 占位期（可见转录=占位，非真转录）。 */
  hydratePlaceholderActive: boolean;
  /** 协作面激活：协作中心 hub overlay 打开，或群聊 tab 叠层面激活。 */
  collabSurfaceActive: boolean;
}

export interface SelectionMenuGateOutput {
  /** 菜单总开关（复制 + 右键菜单 + 划选工具条监听安装）。 */
  enabled: boolean;
  /** 会话绑定动作（加入会话/侧查询）的 props 通行权。 */
  allowSessionActions: boolean;
}

export function selectionMenuGate(input: SelectionMenuGateInput): SelectionMenuGateOutput {
  const sessionGate = Boolean(
    input.activeTabId
      && !input.activeTabReadOnly
      && !input.decisionSurfaceActive
      && !input.sidebarImDetailConnectionActive
      && !input.hydratePlaceholderActive,
  );
  return {
    enabled: sessionGate || input.collabSurfaceActive,
    allowSessionActions: sessionGate && !input.collabSurfaceActive,
  };
}
