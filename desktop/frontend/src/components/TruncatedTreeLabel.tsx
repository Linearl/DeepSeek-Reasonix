// tl2510（tl2483 方案 A）：侧栏标题按需 tooltip——orca 同款 ResizeObserver 实测
// 截断判定（参照 tmp/orca truncated-sidebar-label.tsx）。ResizeObserver 实测
// `scrollWidth > clientWidth`，只有真截断才挂 Tooltip；未截断零 tooltip 输出
// （compact 行恒出原生 title 的噪音收口）。挂点=左栏会话标题/项目标题两处；
// classic hover card 全名自由折行通道不经本件（保留不动），本件也不改
// styles.css——label 的 nowrap+ellipsis 现状规则原样承载。
import { useCallback, useLayoutEffect, useRef, useState } from "react";
import type { CSSProperties, ReactNode } from "react";
import { Tooltip } from "./Tooltip";
import { observeElementResize } from "../lib/sharedResizeObserver";

// tl2510: 实测判定本体——横向溢出即真截断（不猜测、不按文本长度估算）。
export function isTreeLabelTruncated(
  element: Pick<HTMLElement, "clientWidth" | "scrollWidth">,
): boolean {
  return element.scrollWidth > element.clientWidth;
}

// tl2510: Tooltip 触发器包裹层必须继承原 label 的 flex 伸缩行为——label 现为
// 行内 `flex: 1 1 auto` 项（把 recovery/状态/活动徽标等次级子件推到行尾），
// 包裹后该职责上移到触发器；`min-width: 0` 已是 .tooltip-trigger 基础值，
// 不补（零 styles.css 交叉，行布局与包裹前逐像素同形）。
const TRIGGER_FLEX_STYLE: CSSProperties = { flex: "1 1 auto" };

type TruncatedTreeLabelProps = {
  /** 行内可见内容（文本本体+徽标等，原样渲染进 label span） */
  children: ReactNode;
  /** 计量/重测键：内容文本本体（徽标除外）——文本变化不触发 RO，见下 */
  text: string;
  /** label span 类名（现状 nowrap+ellipsis 规则的挂点，本件不改 CSS） */
  labelClassName: string;
  /** 真截断时的 tooltip 内容（会话行=组装好的 titleWithPurpose 多行串） */
  tooltipLabel: string;
  tooltipEnabled?: boolean;
};

export function TruncatedTreeLabel({
  children,
  text,
  labelClassName,
  tooltipLabel,
  tooltipEnabled = true,
}: TruncatedTreeLabelProps) {
  const nodeRef = useRef<HTMLSpanElement | null>(null);
  const stopObservingRef = useRef<(() => void) | null>(null);
  const [truncated, setTruncated] = useState(false);

  const measureTruncated = useCallback(
    (element: HTMLSpanElement | null) => {
      const nextTruncated =
        tooltipEnabled && element ? isTreeLabelTruncated(element) : false;
      setTruncated((current) => (current === nextTruncated ? current : nextTruncated));
    },
    [tooltipEnabled],
  );

  const handleRef = useCallback(
    (node: HTMLSpanElement | null): void => {
      stopObservingRef.current?.();
      stopObservingRef.current = null;

      nodeRef.current = node;
      if (!node || !tooltipEnabled) {
        return;
      }

      const updateTruncated = () => measureTruncated(node);
      if (typeof ResizeObserver === "undefined") {
        // 无 RO 环境（jsdom 测试/老内核）：退化 window resize 重测（orca 同款）。
        window.addEventListener("resize", updateTruncated);
        stopObservingRef.current = () => window.removeEventListener("resize", updateTruncated);
        return;
      }

      stopObservingRef.current = observeElementResize(node, updateTruncated);
    },
    [measureTruncated, tooltipEnabled],
  );

  // 坑位（orca 同款）：文本变化不触发 ResizeObserver——元素盒子尺寸没变，
  // scrollWidth 却可能已变（改名/换会话后截断量漂移）。text 变更时必须就地
  // 重测一次（挂载首测也走这里），不重挂观察器。
  useLayoutEffect(() => {
    measureTruncated(nodeRef.current);
  }, [measureTruncated, text]);

  const label = (
    <span ref={handleRef} className={labelClassName}>
      {children}
    </span>
  );

  if (!tooltipEnabled || !truncated) {
    return label;
  }

  return (
    <Tooltip label={tooltipLabel} triggerStyle={TRIGGER_FLEX_STYLE}>
      {label}
    </Tooltip>
  );
}
