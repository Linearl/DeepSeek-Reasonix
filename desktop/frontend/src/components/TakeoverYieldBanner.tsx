// tl2189: 接管让渡通知横幅。展开态是会话区顶部的 in-flow banner（挂载点在
// App.tsx chat-pane 内、topicbar 之后——结构性不可能遮 tab 标签条；禁止改回
// fixed 顶层浮层，scripts/check-takeover-yield-banner.mjs 契约会红）。
//
// 折叠态：无交互 30s 后收起为悬浮呼吸 chip（CSS 呼吸动效提示未读），点击
// chip 展开全文并重置折叠计时；chip 可拖拽，位置钳制在视口内并持久化到
// localStorage（reasonix.takeoverYieldChip.v1）。
//
// 生命周期分工：notice 的出现/终清（terminal 类 60s、yielding sticky 到状态
// 机落幕）归 App（takeoverYieldNotice state）；本组件只管展示相位（折叠/
// 展开）。onExpand 在用户点击 chip 展开时回调，App 借此重置 lifetime 计时。

import { useCallback, useEffect, useRef, useState } from "react";
import type { PointerEvent as ReactPointerEvent } from "react";
import { BellRing } from "lucide-react";
import { useT } from "../lib/i18n";

export interface TakeoverYieldNoticeData {
  kind: string;
  path: string;
  detail: string;
  at: number;
}

// 用户拍板建议 30s（20261212），常量收口在此；测试经 foldMs 注入短时限。
const FOLD_MS = 30_000;
const CHIP_STORAGE_KEY = "reasonix.takeoverYieldChip.v1";
const CHIP_SIZE = 36;
const CHIP_EDGEInset = 8;
// 位移小于该阈值视为点击（展开）而非拖拽——抖动容差。
const DRAG_THRESHOLD_PX = 4;

interface ChipPos {
  x: number;
  y: number;
}

function readChipPos(): ChipPos | null {
  if (typeof window === "undefined") return null;
  try {
    const raw = window.localStorage.getItem(CHIP_STORAGE_KEY);
    if (!raw) return null;
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object") return null;
    const rec = parsed as Record<string, unknown>;
    const x = rec.x;
    const y = rec.y;
    if (typeof x !== "number" || typeof y !== "number" || !Number.isFinite(x) || !Number.isFinite(y)) return null;
    return clampChipPos({ x, y });
  } catch {
    return null;
  }
}

function writeChipPos(pos: ChipPos): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(CHIP_STORAGE_KEY, JSON.stringify(pos));
  } catch {
    // 私密模式/配额满：位置记忆失败不阻塞拖拽本身（会话内仍生效）。
  }
}

// 首用默认位：右缘、tab 条+topicbar 之下（转录区右上角）——明确避开 tab 条
// 区域与右下角 ask toast 堆叠区；拖拽后以用户位置为准。
function defaultChipPos(): ChipPos {
  const w = typeof window !== "undefined" ? window.innerWidth : 1024;
  return clampChipPos({ x: w - CHIP_SIZE - CHIP_EDGEInset - 12, y: 88 });
}

function clampChipPos(pos: ChipPos): ChipPos {
  const w = typeof window !== "undefined" ? window.innerWidth : 1024;
  const h = typeof window !== "undefined" ? window.innerHeight : 768;
  const maxX = Math.max(CHIP_EDGEInset, w - CHIP_SIZE - CHIP_EDGEInset);
  const maxY = Math.max(CHIP_EDGEInset, h - CHIP_SIZE - CHIP_EDGEInset);
  return {
    x: Math.min(Math.max(CHIP_EDGEInset, pos.x), maxX),
    y: Math.min(Math.max(CHIP_EDGEInset, pos.y), maxY),
  };
}

export function TakeoverYieldBanner({
  notice,
  onExpand,
  foldMs = FOLD_MS,
}: {
  notice: TakeoverYieldNoticeData;
  onExpand?: () => void;
  /** 测试注入用短时限；生产默认 30s（用户拍板值）。 */
  foldMs?: number;
}) {
  const t = useT();
  const [folded, setFolded] = useState(false);
  const [chipPos, setChipPos] = useState<ChipPos>(() => readChipPos() ?? defaultChipPos());
  const chipPosRef = useRef<ChipPos>(chipPos);
  const dragRef = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    baseX: number;
    baseY: number;
    moved: boolean;
  } | null>(null);

  // 折叠计时：展开态起算；点击 chip 展开（folded=false）后 effect 重跑即重置。
  useEffect(() => {
    if (folded) return;
    const timer = window.setTimeout(() => setFolded(true), Math.max(0, foldMs));
    return () => window.clearTimeout(timer);
  }, [folded, foldMs]);

  const expand = useCallback(() => {
    setFolded(false);
    onExpand?.();
  }, [onExpand]);

  const onChipPointerDown = useCallback((e: ReactPointerEvent<HTMLButtonElement>) => {
    if (e.button !== 0) return;
    dragRef.current = {
      pointerId: e.pointerId,
      startX: e.clientX,
      startY: e.clientY,
      baseX: chipPosRef.current.x,
      baseY: chipPosRef.current.y,
      moved: false,
    };
    // jsdom 无 setPointerCapture；真实浏览器捕获保证拖出按钮仍收 move 事件。
    e.currentTarget.setPointerCapture?.(e.pointerId);
  }, []);

  const onChipPointerMove = useCallback((e: ReactPointerEvent<HTMLButtonElement>) => {
    const drag = dragRef.current;
    if (!drag || drag.pointerId !== e.pointerId) return;
    const dx = e.clientX - drag.startX;
    const dy = e.clientY - drag.startY;
    if (!drag.moved && Math.hypot(dx, dy) < DRAG_THRESHOLD_PX) return;
    drag.moved = true;
    // 事件时刻同步推进 ref：pointerup 的持久化不得依赖 effect 回填时机
    // （连续 pointermove 与快速 pointerup 之间 React 可能尚未提交渲染）。
    const next = clampChipPos({ x: drag.baseX + dx, y: drag.baseY + dy });
    chipPosRef.current = next;
    setChipPos(next);
  }, []);

  const onChipPointerUp = useCallback((e: ReactPointerEvent<HTMLButtonElement>) => {
    const drag = dragRef.current;
    dragRef.current = null;
    if (!drag || drag.pointerId !== e.pointerId) return;
    if (!drag.moved) {
      // 未过阈值的指针序列 = 点击：展开全文并重置折叠计时。
      expand();
      return;
    }
    writeChipPos(chipPosRef.current);
  }, [expand]);

  if (folded) {
    return (
      <button
        type="button"
        className="takeover-yield-chip takeover-yield-chip--breath"
        data-takeover-yield-chip=""
        style={{ left: chipPos.x, top: chipPos.y }}
        aria-label={t("takeover.yield.expandHint")}
        title={t("takeover.yield.expandHint")}
        onPointerDown={onChipPointerDown}
        onPointerMove={onChipPointerMove}
        onPointerUp={onChipPointerUp}
      >
        <BellRing size={16} aria-hidden="true" />
      </button>
    );
  }

  // 文案迁移自 App.tsx 旧内联浮层（tl2189：三语缺口修复，key 归 takeover.* 族）。
  const detail = notice.detail;
  let message: string;
  switch (notice.kind) {
    case "yielding":
      message = t("takeover.yield.yielding");
      break;
    case "yielded":
      message = t("takeover.yield.yielded");
      break;
    case "rollback":
      message = detail ? t("takeover.yield.rollbackDetail", { detail }) : t("takeover.yield.rollbackPlain");
      break;
    case "forced":
      message = detail ? t("takeover.yield.forcedDetail", { detail }) : t("takeover.yield.forcedPlain");
      break;
    default:
      // 未知 kind：旧行为渲染空横幅；这里至少保留 detail 透传，不造新语义。
      message = detail;
      break;
  }

  return (
    <div className="banner banner--info takeover-yield-banner" data-takeover-yield-banner="" role="status">
      <span className="banner__msg">{message}</span>
    </div>
  );
}
