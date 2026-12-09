// tl2142: 检索历史「宿主接线层」通用 hook——第三个接入点（任务面板）出现时
// 项目栏/设置两处手写接线已复制两份，本件抽成六件套抽象，三处统一：
//   ① 历史状态（挂载时从持久层读回 = 重启路径）；
//   ② 开合状态（onFocus 开 / onBlur 关 / Escape 收 / 选中后收）；
//   ③ 可见性门（聚焦且无查询词且历史非空——默认视图零改动）；
//   ④ 记录（Enter 提交当前词 / 选中历史词置顶去重，commit() 供宿主额外提交
//      时机复用，如设置面板点导航项）；
//   ⑤ 回填（选中历史词写回宿主查询框）；
//   ⑥ 单删 / 一键清空（写穿持久层）。
// 渲染层不变：宿主拿 menuProps 直接展开到 <SearchHistoryMenu>（纯展示组件，
// tl1282 API 未动），inputProps 直接展开到既有 <input>——宿主布局零改动。
//
// 分域：storageKey 缺省 = search:history（项目栏与设置面板维持共用一份，
// 存量行为零变化）；任务面板传 search:history:tasklist（tl 编号/标题词，
// 与项目/会话名历史互不串写）。持久化语义全部在 lib/searchHistory（LRU
// 10 条、trim+小写去重、脏数据回退），本 hook 只做宿主接线编排。

import { useCallback, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent } from "react";
import {
  SEARCH_HISTORY_STORAGE_KEY,
  clearSearchHistory,
  readSearchHistory,
  recordSearchTerm,
  removeSearchTerm,
} from "./searchHistory";

export function useSearchHistoryField(options: {
  /** 历史分域键；缺省 = 共用键 search:history（与存量两处一致）。 */
  storageKey?: string;
  /** 宿主查询词（受控值，回填可见性门都读它）。 */
  query: string;
  /** 回填通道：选中历史词时写回宿主查询框（项目栏/设置 = setQuery，
   *  任务面板 = updateFilter({ search })，各宿主自己的状态通道不变）。 */
  setQuery: (term: string) => void;
}): {
  /** 当前历史条目（新→旧）。 */
  history: string[];
  /** 下拉可见性：聚焦且无查询词且历史非空。 */
  visible: boolean;
  /** 记录一次检索（缺省记当前 query，可显式传词）；供宿主额外提交时机复用。 */
  commit: (term?: string) => void;
  /** 展开到宿主检索 <input>：onFocus/onBlur/onKeyDown。 */
  inputProps: {
    onFocus: () => void;
    onBlur: () => void;
    onKeyDown: (event: ReactKeyboardEvent<HTMLInputElement>) => void;
  };
  /** 展开到 <SearchHistoryMenu>：entries/onSelect/onRemove/onClear。 */
  menuProps: {
    entries: string[];
    onSelect: (term: string) => void;
    onRemove: (term: string) => void;
    onClear: () => void;
  };
} {
  const { query, setQuery } = options;
  const storageKey = options.storageKey ?? SEARCH_HISTORY_STORAGE_KEY;
  // 惰性初始化 = 重启路径：挂载即读持久层（与 tl1282 两处 useState(readSearchHistory) 同语义）。
  const [history, setHistory] = useState<string[]>(() => readSearchHistory(storageKey));
  const [open, setOpen] = useState(false);
  const visible = open && query.trim() === "" && history.length > 0;

  const commit = useCallback((term?: string) => {
    const raw = (term ?? query).trim();
    if (!raw) return;
    setHistory(recordSearchTerm(raw, storageKey));
  }, [query, storageKey]);

  const inputProps = {
    onFocus: () => setOpen(true),
    onBlur: () => setOpen(false),
    onKeyDown: (event: ReactKeyboardEvent<HTMLInputElement>) => {
      if (event.key === "Enter") commit();
      if (event.key === "Escape") setOpen(false);
    },
  };

  const menuProps = {
    entries: history,
    onSelect: (term: string) => {
      setQuery(term);
      commit(term);
      setOpen(false);
    },
    onRemove: (term: string) => setHistory(removeSearchTerm(term, storageKey)),
    onClear: () => {
      setHistory(clearSearchHistory(storageKey));
      setOpen(false);
    },
  };

  return { history, visible, commit, inputProps, menuProps };
}
