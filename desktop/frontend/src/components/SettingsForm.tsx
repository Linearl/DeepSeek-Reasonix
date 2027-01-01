import type { ReactNode } from "react";
import { Tooltip } from "./Tooltip";

export function SettingsSection({
  title,
  className,
  description,
  actions,
  children,
}: {
  title?: ReactNode;
  className?: string;
  description?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
}) {
  const hasHead = Boolean(title || description || actions);
  return (
    <section className={`settings-section${className ? ` ${className}` : ""}`}>
      {hasHead && (
        <div className="settings-section__head">
          <div>
            {title && <div className="settings-section__title">{title}</div>}
            {description && (
              <div className="settings-section__desc">
                <SettingsHint hint={description} />
              </div>
            )}
          </div>
          {actions && <div className="settings-section__actions">{actions}</div>}
        </div>
      )}
      <div className="settings-section__body">{children}</div>
    </section>
  );
}

/** 任务 1099 — 实验室 pane 内的功能族分组卡：把同一族的成员行（SettingsField）
 * 收进一个边界明显的卡片容器（边框 + 微背景 + 圆角 + 内边距），替代原来「细
 * 分割线 + 间距」的弱分组。纯视觉容器：不持有状态、不改写子行的徽章语义
 * （621：成员徽章仍挂在各自行的 label 上）、不触碰 rail 聚合徽章（774 合同）。
 * 首期试点 smartAutomation（梦境/决策模式/后台与续跑三族）；其余 feature 卡
 * 后续按需逐张迁移（775 渐进模式，登记一张删一张）。内部子行沿用
 * settings-field 样式——卡内行间保留细分割线，卡片边框即族边界。 */
export function LabSectionCard({
  title,
  hint,
  children,
}: {
  title: ReactNode;
  hint?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="lab-section-card">
      <div className="lab-section-card__head">
        <div className="lab-section-card__title">{title}</div>
        {hint && <div className="lab-section-card__hint">{hint}</div>}
      </div>
      <div className="lab-section-card__body">{children}</div>
    </section>
  );
}

export function SettingsField({
  label,
  hint,
  icon,
  children,
  className,
  stacked = false,
  testId,
}: {
  label: ReactNode;
  hint?: ReactNode;
  icon?: ReactNode;
  children: ReactNode;
  className?: string;
  stacked?: boolean;
  /** tl1791 — 行级稳定锚点（data-testid，如 lab-toggle-prepairAutosplice）：
   *  CDP/自动化定位用。可选 prop，不传零属性（既有调用零变化）。 */
  testId?: string;
}) {
  return (
    <div data-testid={testId} className={`settings-field${stacked ? " settings-field--stacked" : ""}${className ? ` ${className}` : ""}`}>
      <div className={`settings-field__copy${icon ? " settings-field__copy--icon" : ""}`}>
        {icon && <span className="settings-field__icon" aria-hidden="true">{icon}</span>}
        <div className="settings-field__copy-body">
          <div className="settings-field__label">{label}</div>
          {hint && (
            <div className="settings-field__hint">
              <SettingsHint hint={hint} />
            </div>
          )}
        </div>
      </div>
      <div className="settings-field__control">{children}</div>
    </div>
  );
}

/** tl2563 二期（通道级补可达）：设置行提示是单行截断的「常显摘要 + 悬停全文」通道。
 *  统一开启 Tooltip 的 dismissible：触屏点按与鼠标按下从「按下即隐藏」改为「按下固定/
 *  再按收起」，鼠标可以移进全文卡阅读；全文的 DOM 文本本就完整（截断只是视觉省略），
 *  读屏不受影响；触发器保持纯展示元素（不传 ariaLabel），不新增 Tab 站点。
 *  外观零变化：仍是单行截断摘要，入口不是新增的，就是这条提示自己。 */
function SettingsHint({ hint }: { hint: ReactNode }) {
  if (typeof hint === "string" || typeof hint === "number") {
    const label = String(hint);
    return (
      <Tooltip label={label} fill block dismissible className="settings-field__hint-tooltip">
        <span className="settings-field__hint-line">{label}</span>
      </Tooltip>
    );
  }
  return hint;
}

/** tl2563：标题旁的「查看说明」信息按钮。把长说明从常显文字收进按需详情：悬停
 *  与键盘聚焦显示、鼠标移到说明上不消失、点击/触摸/Enter/空格固定（再按一次
 *  收起）、Esc 收起并把焦点交还按钮。`name` 是按钮的可访问名称（读屏念的是
 *  「查看 X 说明」而不是整段长文）；`children` 是说明正文。
 *  风险、凭据、费用、删除后果、重启与错误类信息不走这里，保持常显。
 *  图标用字符而不用 svg：本地服务页有两个既有测试用「页面里没有任何 svg」
 *  代理「二维码未渲染」，换成 svg 图标会把它们打红，也会破坏这条页面不变量。 */
export function SettingsInfoButton({ name, children }: { name: string; children: ReactNode }) {
  return (
    <Tooltip label={children} dismissible ariaLabel={name} className="settings-info-button">
      <span className="settings-info-button__glyph" aria-hidden="true">i</span>
    </Tooltip>
  );
}
