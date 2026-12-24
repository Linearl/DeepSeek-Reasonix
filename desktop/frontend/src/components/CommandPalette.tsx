import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { ReactNode } from "react";
import { Command, Search } from "lucide-react";
import { useT } from "../lib/i18n";
import { useMountTransition } from "../lib/useMountTransition";

// CommandPalette is a ⌘K / Ctrl+K modal that surfaces the desktop app's
// long-tail navigation surface. Tabs through sessions, slash-commands, and
// recent files via a single fuzzy search. The list of items is provided by
// the caller (App) so the palette stays decoupled from the controller — the
// same component will work for skills, MCP servers, and future surfaces
// once a buildItems() helper is added for them.
//
// tl 1101：命令面板升级为「搜索 + 工作台」——保持宫格（图墙）排布但按功能
// 分组；hover 快捷键角标（无键项显示 "—"）；跳转会话保留「展开 ⌄」快路径
// （点它直接进会话图墙，不进输入关键词）。呼出形态为屏幕居中 + 半透明遮罩
//（styles.css 的 .drawer-backdrop:has(> .palette) 已居中；本组件只负责遮罩点击
// 关闭，面板内点击不关闭）。
//
// tl2433：App 打开面板后仍会异步补充列表（会话/扩展动作快照），旧实现把
// 条目数变化当成重新打开（清词、抢焦点、重置高亮）。现在的口径：
//   - 初始化只发生在「关闭 → 打开」边沿（挂载即打开也视为一次边沿）；
//     之后 items 的增补、重排一律不再触碰输入框与高亮（词、光标、选区、
//     中文组词与焦点全保留）。
//   - 键盘选中项按稳定 id 追踪：结果重排后跟随同一项；原项消失时可见地
//     重选第一项（空结果清空）。Enter 执行的就是当前高亮项，空结果不执行
//     也不关闭。
//   - 键盘移动时高亮项 scrollIntoView 就近滚入视野；指针移动与被动重排不抢
//     滚动位置。
//   - 空查询保留宫格并支持按行列移动（方向键按 DOM 实测行列映射）；
//     输入后所有组切换单列列表，长标题带 hint 上下文。
//
// Interaction model:
//   - Input is auto-focused on open; the first item is highlighted.
//   - ↑/↓ move the highlight (clamped at the edges; inside the grid they move
//     by row/column); ←/→ move within a grid row.
//   - Enter runs the highlighted item's action (nothing on empty results).
//   - Esc closes (also handed to the IME first while composing).
//   - Mouse hover sets the highlight; the click itself runs the action.
//
// Fuzzy match is a small case-insensitive substring scorer — every query
// token must appear in the candidate's title or hint, in order, but they
// may overlap (a real fuzzy matcher would be overkill for 50-200 items).
export interface PaletteItem {
  // id is stable and unique within a single open of the palette.
  id: string;
  // title is the primary label.
  title: string;
  // hint is the secondary line (a path, a command's source, etc.).
  hint?: string;
  // meta is right-aligned secondary text (e.g. a timestamp).
  meta?: string;
  // badge is a right-aligned counter or label (e.g. turn count).
  badge?: string;
  // icon overrides the default Command icon shown on the left.
  icon?: ReactNode;
  // compact renders the item as a grid chip (icon + title, no hint/meta)
  // while the query is empty; typing switches it to the single-column row.
  compact?: boolean;
  // group is the section header this item belongs to.
  group: string;
  // keywords add to the searchable text (e.g. slash-command aliases).
  keywords?: string[];
  // shortcutLabel is the hover badge text for this item (e.g. "Ctrl+P");
  // undefined renders "—" per the workbench spec.
  shortcutLabel?: string;
  // expandable adds a trailing ⌄ affordance on the chip (跳转会话 快路径);
  // clicking it runs expand instead of run, without closing the palette.
  expandable?: boolean;
  // expand is the ⌄ 快路径 handler (跳转会话 → 直接进会话图墙).
  expand?: () => void;
  // run closes the palette and dispatches the action.
  run: () => void | Promise<void>;
}

export function CommandPalette({
  open,
  onClose,
  items,
  placeholder,
  emptyText,
}: {
  open: boolean;
  onClose: () => void;
  items: PaletteItem[];
  placeholder: string;
  emptyText: string;
}) {
  const t = useT();
  const [query, setQuery] = useState("");
  // tl2433: 键盘选中项按稳定 id 追踪（而非线性下标）。null = 无高亮。
  const [activeId, setActiveId] = useState<string | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const isOpenRef = useRef(false);
  isOpenRef.current = open;
  // tl2306③：Esc 关闭时把焦点还给呼出面板前的元素（验收「Esc 关闭并回焦点」）。
  // 与 ConfirmDialog 的 restoreFocusRef 同模式：open 时抓 activeElement。
  const returnFocusRef = useRef<HTMLElement | null>(null);
  // activeId 的同步镜像：快速连按方向键的批处理尚未提交时，Enter 也能读到
  // 「用户此刻看到的高亮」——执行标识与所见一致（tl2433 验收矩阵第 2 行）。
  const activeIdRef = useRef<string | null>(null);
  // 最近一次高亮变更是否来自键盘导航：只有它才触发滚动跟随；
  // 指针移动与被动重排不抢滚动位置。
  const keyboardNavRef = useRef(false);
  // tl2433:「关闭 → 打开」边沿检测（挂载即打开也视为一次边沿）。
  const prevOpenRef = useRef(false);
  // Keep the palette mounted through its exit animation after `open` flips
  // false; `status` drives the enter/exit keyframes via data-state.
  const { mounted, status } = useMountTransition(open, 200);

  // Callback ref: when the input element mounts while the palette is open,
  // focus it immediately. This handles the case where the DOM element
  // becomes available after the useLayoutEffect already ran.
  const inputCallbackRef = useCallback(
    (el: HTMLInputElement | null) => {
      inputRef.current = el;
      if (el && isOpenRef.current) el.focus();
    },
    [],
  );

  // score is the fuzzy match: every space-separated query token must
  // appear (case-insensitively) in the candidate's haystack, in the order
  // given. The score is the sum of the inverse lengths of the matching
  // substrings (smaller span → higher rank) so a tight prefix match wins
  // over a spread match.
  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return items;
    const tokens = q.split(/\s+/);
    const scored: { item: PaletteItem; score: number }[] = [];
    for (const it of items) {
      const hay = [it.title, it.hint ?? "", ...(it.keywords ?? [])].join("\n").toLowerCase();
      let cursor = 0;
      let score = 0;
      let ok = true;
      for (const tok of tokens) {
        const at = hay.indexOf(tok, cursor);
        if (at < 0) {
          ok = false;
          break;
        }
        // Reward tight matches (smaller span) and matches early in the string.
        score += 1000 - (at - cursor) - at;
        cursor = at + tok.length;
      }
      if (ok) scored.push({ item: it, score });
    }
    scored.sort((a, b) => b.score - a.score);
    return scored.map((s) => s.item);
  }, [query, items]);

  // Group the filtered items by their `group` field, preserving the order
  // the groups first appear (so a "Sessions" group with a hit is shown
  // before a "Commands" group with a hit, even if the commands' raw
  // scores would outrank it). This matches the user's mental model:
  // sessions are the most frequent target.
  const grouped = useMemo(() => {
    const out: { group: string; items: PaletteItem[] }[] = [];
    const indexOf = (g: string) => out.findIndex((o) => o.group === g);
    for (const it of filtered) {
      const at = indexOf(it.group);
      if (at < 0) out.push({ group: it.group, items: [it] });
      else out[at].items.push(it);
    }
    return out;
  }, [filtered]);

  // Flat list -> grouped item lookup. The keyboard handler and the id
  // tracker only need the linear order, so we keep a parallel array to
  // avoid a quadratic walk on every keypress.
  const flat = useMemo(() => grouped.flatMap((g) => g.items), [grouped]);

  // tl2433: 稳定 id → 线性下标反查（Enter 执行、行列移动都要下标）。
  const flatIndex = useMemo(() => {
    const m = new Map<string, number>();
    flat.forEach((it, i) => m.set(it.id, i));
    return m;
  }, [flat]);

  // tl2433: 初始化只发生在「关闭 → 打开」边沿（挂载即打开也视为一次边沿）。
  // 依赖含 flat 以便打开瞬间就能高亮首项；items.length 变化引发的 flat 更新
  // 会被 prevOpenRef 门拦下，不再重新初始化（不再清词/抢焦点/重置高亮）。
  // 声明在 flat 之后（依赖数组需在渲染期读 flat）。
  useLayoutEffect(() => {
    if (open && !prevOpenRef.current) {
      // tl2306③：开边沿照旧抓呼出前焦点元素（Esc 关闭回焦点语义不变）。
      returnFocusRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      setQuery("");
      const first = flat.length > 0 ? flat[0].id : null;
      activeIdRef.current = first;
      setActiveId(first);
      keyboardNavRef.current = false;
      inputRef.current?.focus();
    }
    prevOpenRef.current = open;
  }, [open, flat]);

  // tl2433: 结果集变化时按稳定 id 跟随高亮项；原项消失则可见地重选第一项
  //（可见 = 同一轮提交即以 aria-selected + 高亮样式呈现），空结果清空。这同时
  // 取代了旧实现「query 变化一律重置到 0」的行为：输入只过滤时旧高亮项仍保留。
  // 实现采用渲染期派生（React 官方 derived-state 模式）：activeId 失效时在
  // 渲染期同步修正 state——不经 effect，避免「effect 排队 → setState → 再渲染」
  // 的两段延迟（Enter/hover 与断言读到的就是本轮可见高亮）。
  let activeResolved = activeId !== null && flatIndex.has(activeId) ? activeId : flat.length > 0 ? flat[0].id : null;
  if (activeResolved !== activeId) {
    setActiveId(activeResolved);
  }
  activeIdRef.current = activeResolved;

  // tl2433: 键盘导航后的滚动跟随——就近滚入视野（nearest），指针与被动重排
  // 不抢滚动位置（keyboardNavRef 门控）。
  useLayoutEffect(() => {
    if (!keyboardNavRef.current) return;
    const el = listRef.current?.querySelector<HTMLElement>('[data-palette-active="true"]');
    el?.scrollIntoView?.({ block: "nearest" });
  }, [activeId, flat]);

  // tl2433: 宫格行列映射——按 DOM 实测 offsetTop 分行（grid 组内多列同行），
  // 单列项每项一行。每次按键现测（条目 <200，开销可忽略），天然响应重排、
  // 过滤与窗口列数变化；jsdom/无布局环境下退化为全同行（行为同线性 clamp）。
  const measureRows = useCallback((): number[][] => {
    const list = listRef.current;
    if (!list) return [];
    const rows: number[][] = [];
    let curRow: number[] = [];
    let curTop: number | null = null;
    let curGrid: Element | null = null;
    const els = list.querySelectorAll<HTMLElement>("[data-palette-idx]");
    els.forEach((el) => {
      const idx = Number(el.dataset.paletteIdx);
      const grid = el.closest(".palette__grid");
      if (grid === null) {
        // 单列项自成一行。
        if (curRow.length > 0) {
          rows.push(curRow);
          curRow = [];
          curTop = null;
        }
        curGrid = null;
        rows.push([idx]);
        return;
      }
      // 宫格 chip：同一 grid 内按 offsetTop 分行（多列同行）。
      if (grid !== curGrid) {
        if (curRow.length > 0) {
          rows.push(curRow);
          curRow = [];
          curTop = null;
        }
        curGrid = grid;
      }
      const top = el.offsetTop;
      if (curTop === null || Math.abs(top - curTop) <= 1) {
        if (curTop === null) curTop = top;
        curRow.push(idx);
      } else {
        rows.push(curRow);
        curRow = [idx];
        curTop = top;
      }
    });
    if (curRow.length > 0) rows.push(curRow);
    return rows;
  }, []);

  const applyActiveId = useCallback((id: string | null) => {
    activeIdRef.current = id;
    setActiveId(id);
  }, []);

  // tl2433 行列移动：宫格行内 ←→（行末折到下一行首）、↑↓ 按列跨行（列超界
  // 时钳制到目标行末项）；单列行 ←→ 不动、↑↓ 线性。越界一律钳制，不回绕
  //（旧实现 ↑↓ 回绕会让「连按到末项再 Enter」越过可视末项，见验收矩阵第 2 行）。
  const moveActive = useCallback(
    (dir: "down" | "up" | "left" | "right") => {
      const rows = measureRows();
      if (rows.length === 0) {
        applyActiveId(null);
        return;
      }
      const curId = activeIdRef.current;
      const curIdx = curId !== null ? flatIndex.get(curId) ?? -1 : -1;
      const locate = (idx: number): [number, number] | null => {
        for (let r = 0; r < rows.length; r += 1) {
          const c = rows[r].indexOf(idx);
          if (c >= 0) return [r, c];
        }
        return null;
      };
      const pos = curIdx >= 0 ? locate(curIdx) : null;
      if (!pos) {
        // 无高亮：↓/←/→ 选首项，↑ 选末项（对齐旧线性首末语义）。
        const target = dir === "up" ? rows[rows.length - 1][rows[rows.length - 1].length - 1] : rows[0][0];
        applyActiveId(flat[target]?.id ?? null);
        return;
      }
      const [r, c] = pos;
      const clampTo = (nr: number) => {
        const row = rows[nr];
        applyActiveId(flat[row[Math.min(c, row.length - 1)]]?.id ?? null);
      };
      if (dir === "down") {
        if (r + 1 < rows.length) clampTo(r + 1);
        return; // 末行：钳制不动
      }
      if (dir === "up") {
        if (r - 1 >= 0) clampTo(r - 1);
        return; // 首行：钳制不动
      }
      const row = rows[r];
      if (row.length <= 1) return; // 单列行：←→ 不动
      if (dir === "right") {
        if (c + 1 < row.length) applyActiveId(flat[row[c + 1]]?.id ?? null);
        else if (r + 1 < rows.length) applyActiveId(flat[rows[r + 1][0]]?.id ?? null); // 行末折到下一行首
        return; // 末行末：钳制不动
      }
      // left
      if (c - 1 >= 0) applyActiveId(flat[row[c - 1]]?.id ?? null);
      else if (r - 1 >= 0) {
        const prev = rows[r - 1];
        applyActiveId(flat[prev[prev.length - 1]]?.id ?? null); // 行首折到上一行末
      }
      // 首行首：钳制不动
    },
    [flat, flatIndex, applyActiveId, measureRows],
  );

  // Esc closes; ↑/↓/←/→ move the highlight (grid-aware); Enter runs. We use a
  // document-level listener so the palette is responsive even when focus
  // drifts (e.g. the user clicks a result row, then presses ↑).
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      // tl2306④：输入法合成态（拼音选字/预编辑）的键盘事件全部归 IME——面板
      // 键盘导航不抢。候选确认的回车不触发命令、合成态 Esc 取消合成不关面板。
      // isComposing 是标准属性；keyCode 229 兜底不暴露 isComposing 的旧
      // webview（合成 keystroke 恒 229）。tl2433 验收矩阵第 1 行同款守护。
      if (e.isComposing || e.keyCode === 229) return;
      const closeButtonHasFocus = e.target instanceof HTMLElement && Boolean(e.target.closest("[data-palette-close]"));
      if (closeButtonHasFocus && (e.key === "Enter" || e.key === " ")) return;
      if (e.key === "Escape") {
        e.preventDefault();
        onClose();
        // tl2306③：Esc 关闭回焦点（呼出面板前的元素仍在文档里才恢复）。
        if (returnFocusRef.current?.isConnected) returnFocusRef.current.focus();
        return;
      }
      if (e.key === "ArrowDown" || e.key === "ArrowUp" || e.key === "ArrowLeft" || e.key === "ArrowRight") {
        e.preventDefault();
        keyboardNavRef.current = true;
        moveActive(
          e.key === "ArrowDown" ? "down" : e.key === "ArrowUp" ? "up" : e.key === "ArrowLeft" ? "left" : "right",
        );
        return;
      }
      if (e.key === "Enter") {
        e.preventDefault();
        // tl2433: 空结果禁止执行，也不关闭面板（用户可直接改词或 Esc）；
        // tl2306④ 零命中回车原地语义不变，改按稳定 id 反查下标。
        const curId = activeIdRef.current;
        const idx = curId !== null ? flatIndex.get(curId) ?? -1 : -1;
        const it = idx >= 0 ? flat[idx] : undefined;
        if (!it) return;
        void it.run();
        onClose();
        return;
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open, flat, flatIndex, onClose, moveActive]);

  if (!mounted) return null;

  // The running counter maps a flat-index back to its group header so we
  // can render the section dividers in order.
  let running = 0;

  // tl2433: 空查询保留宫格；输入后所有组优先单列（长标题带 hint 上下文）。
  const gridActive = query.trim() === "";

  return (
    <div
      className="drawer-backdrop"
      data-state={status}
      onClick={onClose}
      role="presentation"
    >
      <div className="palette" data-state={status} onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true" aria-label={placeholder}>
        <div className="palette__inputrow">
          <Search className="palette__search-icon" size={18} aria-hidden="true" />
          <input
            ref={inputCallbackRef}
            className="palette__input"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={placeholder}
            spellCheck={false}
            autoComplete="off"
          />
          <button
            className="palette__esc"
            type="button"
            onClick={onClose}
            aria-label={t("common.close")}
            title={t("common.close")}
            data-palette-close
          >
            esc
          </button>
        </div>
        <div className="palette__list" role="listbox" aria-activedescendant={activeId !== null ? `palette-opt-${activeId}` : undefined} ref={listRef}>
          {flat.length === 0 ? (
            <div className="palette__empty">{emptyText}</div>
          ) : (
            grouped.map((g) => {
              // tl2433: 只有空查询才进宫格形态；输入后 compact 组也渲染单列。
              const isGrid = gridActive && g.items[0]?.compact === true;
              return (
              <div className={`palette__group ${isGrid ? "palette__group--grid" : ""}`} key={g.group}>
                <div className="palette__group-title">{g.group}</div>
                {isGrid ? (
                  <div className="palette__grid">
                  {g.items.map((it) => {
                    const idx = running++;
                    const on = it.id === activeId;
                    return (
                      <button
                        type="button"
                        role="option"
                        aria-selected={on}
                        key={it.id}
                        id={`palette-opt-${it.id}`}
                        data-palette-id={it.id}
                        data-palette-idx={idx}
                        data-palette-active={on ? "true" : undefined}
                        className={`palette__chip ${on ? "palette__chip--on" : ""}`}
                        onMouseEnter={() => {
                          keyboardNavRef.current = false;
                          applyActiveId(it.id);
                        }}
                        onClick={() => {
                          void it.run();
                          onClose();
                        }}
                      >
                        {it.shortcutLabel !== undefined && (
                          <span className="palette__chip-kbd" aria-hidden="true">{it.shortcutLabel || "—"}</span>
                        )}
                        {it.expandable && (
                          <span
                            className="palette__chip-expand"
                            role="button"
                            tabIndex={-1}
                            aria-label={t("palette.expand")}
                            title={t("palette.expand")}
                            onClick={(event) => {
                              event.stopPropagation();
                              it.expand?.();
                            }}
                          >
                            ⌄
                          </span>
                        )}
                        <span className="palette__chip-icon" aria-hidden="true">
                          {it.icon ?? <Command size={15} />}
                        </span>
                        <span className="palette__chip-label">{it.title}</span>
                      </button>
                    );
                  })}
                  </div>
                ) : (
                  g.items.map((it) => {
                    const idx = running++;
                    const on = it.id === activeId;
                    return (
                      <button
                        type="button"
                        role="option"
                        aria-selected={on}
                        key={it.id}
                        id={`palette-opt-${it.id}`}
                        data-palette-id={it.id}
                        data-palette-idx={idx}
                        data-palette-active={on ? "true" : undefined}
                        className={`palette__item ${on ? "palette__item--on" : ""}`}
                        onMouseEnter={() => {
                          keyboardNavRef.current = false;
                          applyActiveId(it.id);
                        }}
                        onClick={() => {
                          void it.run();
                          onClose();
                        }}
                      >
                        <span className="palette__item-icon" aria-hidden="true">
                          {it.icon ?? <Command size={15} />}
                        </span>
                        <span className="palette__body">
                          <span className="palette__title">{it.title}</span>
                          {(it.hint || it.meta || it.badge) && (
                            <span className="palette__hint">
                              {it.hint && <span className="palette__hint-text">{it.hint}</span>}
                              {it.meta && <span className="palette__meta">{it.meta}</span>}
                              {it.badge && <span className="palette__badge">{it.badge}</span>}
                            </span>
                          )}
                        </span>
                      </button>
                    );
                  })
                )}
              </div>
              );
            })
          )}
        </div>
        {/* tl2306③：底栏随界面语言（旧硬编码英文与中文界面相悖）。 */}
        <div className="palette__foot">
          <span>
            <kbd>↑</kbd>
            <kbd>↓</kbd> {t("palette.foot.navigate")}
          </span>
          <span>
            <kbd>↵</kbd> {t("palette.foot.run")}
          </span>
          <span>
            <kbd>esc</kbd> {t("palette.foot.close")}
          </span>
        </div>
      </div>
    </div>
  );
}
