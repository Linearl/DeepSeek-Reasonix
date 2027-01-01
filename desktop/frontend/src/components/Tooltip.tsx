import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import type { CSSProperties, KeyboardEvent as ReactKeyboardEvent, ReactNode } from "react";
import { createPortal } from "react-dom";
import { Check, Copy } from "lucide-react";
import { t } from "../lib/i18n";
import { writeClipboardText } from "../lib/clipboard";

type TooltipSide = "top" | "bottom" | "left" | "right";

const GAP = 8;
const EDGE_PAD = 8;
const ARROW_SIZE = 7;
const ARROW_PAD = 12;
// 任务1033: an interactive (wrap-mode) tooltip must survive the pointer hop
// from the trigger across the GAP to its own copy button, so mouse-leave on
// the trigger only *schedules* the hide for this long.
const INTERACTIVE_HIDE_MS = 200;
const COPY_FEEDBACK_MS = 1500;

// wrapCommandLines is the 任务1033 wrap model: greedy word wrap at maxWidthCh
// characters (default 72 — the 60-80 band the panel hover cards asked for),
// hard-cutting only when a single token exceeds the budget. Done in JS rather
// than by CSS soft-wrap so the line count is deterministic: the 30-line cap
// and the "共 N 行" notice must agree with what is actually shown, and the
// harness must be able to verify both without a layout engine.
export function wrapCommandLines(text: string, maxWidthCh: number): string[] {
  const out: string[] = [];
  for (const paragraph of text.split("\n")) {
    if (paragraph.length <= maxWidthCh) {
      out.push(paragraph);
      continue;
    }
    let rest = paragraph;
    while (rest.length > maxWidthCh) {
      let cut = rest.lastIndexOf(" ", maxWidthCh);
      if (cut <= 0) cut = maxWidthCh;
      out.push(rest.slice(0, cut));
      rest = rest.slice(cut).replace(/^ /, "");
    }
    if (rest) out.push(rest);
  }
  return out;
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

function oppositeSide(side: TooltipSide): TooltipSide {
  if (side === "top") return "bottom";
  if (side === "bottom") return "top";
  if (side === "left") return "right";
  return "left";
}

function samePosition(
  current: { left: number; top: number; side: TooltipSide; arrowX: number; arrowY: number },
  next: { left: number; top: number; side: TooltipSide; arrowX: number; arrowY: number },
): boolean {
  return (
    current.side === next.side &&
    Math.abs(current.left - next.left) < 0.5 &&
    Math.abs(current.top - next.top) < 0.5 &&
    Math.abs(current.arrowX - next.arrowX) < 0.5 &&
    Math.abs(current.arrowY - next.arrowY) < 0.5
  );
}

export function Tooltip({
  label,
  children,
  side = "top",
  fill = false,
  block = false,
  disabled = false,
  className,
  triggerStyle,
  delay = 180,
  wrap = false,
  maxLines = 30,
  maxWidthCh = 72,
  dismissible = false,
  ariaLabel,
}: {
  label?: ReactNode;
  children: ReactNode;
  side?: TooltipSide;
  fill?: boolean;
  block?: boolean;
  disabled?: boolean;
  className?: string;
  /** tl2510: 触发器包裹层内联样式（可选）。触发器 span 顶替了原 flex 子件的
   *  布局职责（如 TruncatedTreeLabel 的 label 需要保持 flex:1 1 auto 推挤行尾
   *  子件）；缺省不注入 style 键，既有挂点 DOM 逐字节不变。 */
  triggerStyle?: CSSProperties;
  delay?: number;
  /** 任务1033: wrap-mode hover card for long text (command lines etc.) —
   *  JS word-wrap at maxWidthCh characters, capped at maxLines lines with a
   *  truncation notice + full-text copy button. The default (false) keeps
   *  every pre-existing tooltip byte-for-byte (CSS pre-line, no footer). */
  wrap?: boolean;
  /** 任务1033: wrap-mode line cap; the tail becomes "…（已截断，共 N 行）". */
  maxLines?: number;
  /** 任务1033: wrap-mode width budget in `ch` (rendered as
   *  width: min(maxWidthCh ch, 46vw) so narrow docks clamp, never overflow). */
  maxWidthCh?: number;
  /** tl2563: 按需详情模式（渐进披露）。点击、触摸、Enter 或空格把提示固定住
   *  （再按一次收起），Esc 收起并把焦点交还触发点；悬停与键盘聚焦仍照常显示。
   *  默认 false：既有 151 处挂点的「按下即隐藏」行为逐字节不变。给没有鼠标的
   *  用户（触屏、键盘、读屏）一个能看到详情的入口。 */
  dismissible?: boolean;
  /** tl2563: 触发器自身作为信息按钮时的可访问名称（仅与 dismissible 同用）。
   *  给触发器加 role=button / tabindex=0 / aria-expanded，aria-describedby 因而
   *  直接落在按钮上；Esc 收起后焦点能回到这里。不传则触发器保持纯展示元素
   *  （children 自带按钮的挂点用这种，避免双 Tab 站点）。 */
  ariaLabel?: string;
}) {
  const id = useId();
  const triggerRef = useRef<HTMLElement | null>(null);
  const tooltipRef = useRef<HTMLDivElement>(null);
  const showTimerRef = useRef<number | null>(null);
  const hideTimerRef = useRef<number | null>(null);
  // tl2563: Esc 收起后把焦点交还触发器时，不把这次程序性聚焦当成「用户聚焦」再弹出
  const skipFocusShowRef = useRef(false);
  const [open, setOpen] = useState(false);
  const [pinned, setPinned] = useState(false);
  const [copied, setCopied] = useState(false);
  const [position, setPosition] = useState({ left: 0, top: 0, side, arrowX: 0, arrowY: 0 });
  const active = !disabled && label !== undefined && label !== null && label !== "";
  // 任务1033: only a string label in wrap mode gets the line model (a ReactNode
  // label keeps the plain wrapped rendering, no cap, no footer).
  const wrapText = wrap && typeof label === "string" ? label : null;
  const interactive = wrapText !== null;
  // tl2563: 可固定的详情卡也要能被鼠标移入（任务书「移到提示上不消失」），
  // 所以离开触发器/提示卡时走延迟隐藏，留出跨过间隙的时间；默认挂点仍即时隐藏。
  const hoverableCard = interactive || dismissible;
  const selfButton = dismissible && ariaLabel !== undefined;
  const wrappedLines = wrapText !== null ? wrapCommandLines(wrapText, maxWidthCh) : null;
  const truncated = wrappedLines !== null && wrappedLines.length > maxLines;
  const visibleText = truncated ? wrappedLines!.slice(0, maxLines).join("\n") : wrapText;

  const clearTimer = () => {
    if (showTimerRef.current === null) return;
    window.clearTimeout(showTimerRef.current);
    showTimerRef.current = null;
  };

  const clearHideTimer = () => {
    if (hideTimerRef.current === null) return;
    window.clearTimeout(hideTimerRef.current);
    hideTimerRef.current = null;
  };

  const show = (delay = 180) => {
    if (!active) return;
    if (skipFocusShowRef.current) {
      skipFocusShowRef.current = false;
      return;
    }
    clearTimer();
    clearHideTimer();
    showTimerRef.current = window.setTimeout(() => setOpen(true), delay);
  };

  const hide = () => {
    clearTimer();
    clearHideTimer();
    setCopied(false);
    setPinned(false);
    setOpen(false);
  };

  // tl2563: 按需详情的固定/收起。固定后悬停离开与失焦都不隐藏，只有再按一次
  // 或 Esc 才收起；收起时把焦点交还触发点（Esc 时焦点可能已落在提示里）。
  const togglePin = () => {
    if (!active || !dismissible) return;
    if (pinned) {
      hide();
      return;
    }
    clearTimer();
    clearHideTimer();
    setPinned(true);
    setOpen(true);
  };

  // 任务1033: an interactive card survives the pointer hop from trigger to the
  // card itself (copy button) — leave on the trigger only schedules, entering
  // the card cancels, leaving the card hides.
  const scheduleHide = () => {
    if (pinned) return;
    if (!hoverableCard) {
      hide();
      return;
    }
    clearHideTimer();
    hideTimerRef.current = window.setTimeout(() => {
      hideTimerRef.current = null;
      setCopied(false);
      setOpen(false);
    }, INTERACTIVE_HIDE_MS);
  };

  useEffect(() => () => clearHideTimer(), []);
  useEffect(() => {
    // 点击提示之外的地方收起固定态（与原生弹层一致）；提示内部的点击不算
    if (!pinned) return;
    const onDocPointerDown = (event: PointerEvent) => {
      const tip = tooltipRef.current;
      const trigger = triggerRef.current;
      const target = event.target as Node | null;
      if (tip && target && tip.contains(target)) return;
      if (trigger && target && trigger.contains(target)) return;
      hide();
    };
    document.addEventListener("pointerdown", onDocPointerDown, true);
    return () => document.removeEventListener("pointerdown", onDocPointerDown, true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pinned]);

  // tl2563: Esc 收起固定态并把焦点交还触发器（键盘用户可能已把焦点移到提示卡）。
  const dismissOnEscape = () => {
    if (!dismissible) {
      hide();
      return;
    }
    const wasOpen = open;
    hide();
    const trigger = triggerRef.current;
    if (!wasOpen || !trigger) return;
    skipFocusShowRef.current = true;
    trigger.focus({ preventScroll: true });
    // focus() 同步派发 focusin；元素本就已聚焦时不派发，标记在这里一并清掉
    skipFocusShowRef.current = false;
  };

  const updatePosition = () => {
    const trigger = triggerRef.current;
    const tip = tooltipRef.current;
    if (!trigger || !tip) return;
    const rect = trigger.getBoundingClientRect();
    const tipRect = tip.getBoundingClientRect();
    const space = {
      top: rect.top - EDGE_PAD,
      bottom: window.innerHeight - rect.bottom - EDGE_PAD,
      left: rect.left - EDGE_PAD,
      right: window.innerWidth - rect.right - EDGE_PAD,
    };
    let actualSide = side;
    if ((side === "top" || side === "bottom") && space[side] < tipRect.height + GAP + ARROW_SIZE) {
      const opposite = oppositeSide(side);
      if (space[opposite] > space[side]) actualSide = opposite;
    } else if ((side === "left" || side === "right") && space[side] < tipRect.width + GAP + ARROW_SIZE) {
      const opposite = oppositeSide(side);
      if (space[opposite] > space[side]) actualSide = opposite;
    }

    let left =
      actualSide === "left"
        ? rect.left - tipRect.width - GAP - ARROW_SIZE
        : actualSide === "right"
          ? rect.right + GAP + ARROW_SIZE
          : rect.left + rect.width / 2 - tipRect.width / 2;
    let top =
      actualSide === "top"
        ? rect.top - tipRect.height - GAP - ARROW_SIZE
        : actualSide === "bottom"
          ? rect.bottom + GAP + ARROW_SIZE
          : rect.top + rect.height / 2 - tipRect.height / 2;

    left = clamp(left, EDGE_PAD, window.innerWidth - tipRect.width - EDGE_PAD);
    top = clamp(top, EDGE_PAD, window.innerHeight - tipRect.height - EDGE_PAD);
    const arrowX = clamp(rect.left + rect.width / 2 - left, ARROW_PAD, tipRect.width - ARROW_PAD);
    const arrowY = clamp(rect.top + rect.height / 2 - top, ARROW_PAD, tipRect.height - ARROW_PAD);

    const next = {
      left,
      top,
      side: actualSide,
      arrowX,
      arrowY,
    };
    setPosition((current) => (samePosition(current, next) ? current : next));
  };

  useLayoutEffect(() => {
    if (!open) return;
    updatePosition();
  }, [open, label, side]);

  useEffect(() => {
    if (!open) return;
    window.addEventListener("resize", updatePosition);
    window.addEventListener("scroll", updatePosition, true);
    return () => {
      window.removeEventListener("resize", updatePosition);
      window.removeEventListener("scroll", updatePosition, true);
    };
  }, [open]);

  useEffect(() => () => { clearTimer(); clearHideTimer(); }, []);

  const copyFull = () => {
    if (wrapText === null) return;
    void writeClipboardText(wrapText).then((ok) => {
      if (!ok) return;
      setCopied(true);
      window.setTimeout(() => setCopied(false), COPY_FEEDBACK_MS);
    });
  };

  const triggerClass = `tooltip-trigger${fill ? " tooltip-trigger--fill" : ""}${block ? " tooltip-trigger--block" : ""}${className ? ` ${className}` : ""}`;
  const setTriggerRef = (node: HTMLElement | null) => {
    triggerRef.current = node;
  };
  const triggerProps = {
    className: triggerClass,
    ...(triggerStyle ? { style: triggerStyle } : null),
    "aria-describedby": open ? id : undefined,
    ...(selfButton ? { role: "button", tabIndex: 0, "aria-label": ariaLabel, "aria-expanded": pinned } : null),
    onMouseEnter: () => show(delay),
    onMouseLeave: scheduleHide,
    // tl2563: 可固定模式下按下即固定/收起；默认挂点仍是「按下即隐藏」
    onPointerDownCapture: dismissible ? togglePin : hide,
    onFocus: () => show(0),
    onBlur: () => {
      if (!pinned) hide();
    },
    onKeyDown: (event: ReactKeyboardEvent<HTMLElement>) => {
      if (event.key === "Escape") {
        dismissOnEscape();
        return;
      }
      if (dismissible && (event.key === "Enter" || event.key === " ")) {
        event.preventDefault();
        togglePin();
        return;
      }
      if (event.key === "Enter" || event.key === " ") hide();
    },
  };

  return (
    <>
      {block ? <div ref={setTriggerRef} {...triggerProps}>{children}</div> : <span ref={setTriggerRef} {...triggerProps}>{children}</span>}
      {open &&
        active &&
        createPortal(
          <div
            id={id}
            ref={tooltipRef}
            className={`tooltip tooltip--${position.side}${interactive ? " tooltip--interactive" : ""}${dismissible ? " tooltip--dismissible" : ""}`}
            role="tooltip"
            onMouseEnter={hoverableCard ? clearHideTimer : undefined}
            onMouseLeave={hoverableCard ? scheduleHide : undefined}
            onKeyDown={dismissible ? dismissOnEscape : undefined}
            onClick={interactive ? (event) => event.stopPropagation() : undefined}
            style={{
              left: position.left,
              top: position.top,
              ...(interactive ? { width: `min(${maxWidthCh}ch, 46vw)` } : null),
              "--tooltip-arrow-x": `${position.arrowX}px`,
              "--tooltip-arrow-y": `${position.arrowY}px`,
            } as CSSProperties}
          >
            {interactive ? (
              <>
                <span className="tooltip__text">{visibleText}</span>
                {truncated && (
                  <span className="tooltip__foot">
                    <span className="tooltip__note">{t("tooltip.truncated", { n: wrappedLines!.length })}</span>
                    <button type="button" className="tooltip__copy" onClick={copyFull}>
                      {copied ? <Check size={11} aria-hidden="true" /> : <Copy size={11} aria-hidden="true" />}
                      {copied ? t("tooltip.copied") : t("tooltip.copyFull")}
                    </button>
                  </span>
                )}
                {/* 任务1033 验收⑧: the visible text is capped at 30 lines, so the
                    full command rides along for screen readers only. */}
                {truncated && <span className="tooltip__sr">{wrapText}</span>}
              </>
            ) : (
              label
            )}
          </div>,
          document.body,
        )}
    </>
  );
}
