// tl2654 — 任务面板筛选行四个自定义下拉（SettingsSelect）的选项装配单点。
// 选项数组从 TasklistPanel 抽出：repolint file-size 对该文件 pin 在 1887 行
// 恰等基线（800 行天花板 + 1087 行已知债），净增即红；本件换自定义下拉的
// 装配逻辑落 lib 单点，面板内只留触发器接线。
//
// 形态沿用原生 select 时代的选项序与文案：
//   - 首项恒为「全部…」（value ""）；
//   - 状态按 TASKLIST_STATUS_KEYS 8 态固定序，走 tasklistStatusLabel 三语单点；
//   - 优先级/领域 label 用原始键（与原 <option>{key}</option> 一致）；
//   - 目标版本 0=全部 / -1=未排期 / 包号升序，released 追加「· 已出包」后缀
//     （与 tl2420 原 option 文案一致）。

import type { TasklistVersion } from "./bridge";
import type { Translator } from "./i18n";
import { TASKLIST_STATUS_KEYS, tasklistStatusLabel } from "./tasklistStatus";

export type TasklistFilterOption = { value: string; label: string };

/** 状态筛选：全部 + 8 态固定序（tl2159 字典口径）。 */
export function tasklistStatusFilterOptions(t: Translator): TasklistFilterOption[] {
  return [
    { value: "", label: t("tasklist.list.allStatuses") },
    ...TASKLIST_STATUS_KEYS.map((key) => ({ value: key, label: tasklistStatusLabel(key, t) })),
  ];
}

/** 优先级/领域筛选：全部 + 原始键序（overview 分布原序，含面板回填兜底键）。 */
export function tasklistKeyedFilterOptions(keys: string[], allLabel: string): TasklistFilterOption[] {
  return [{ value: "", label: allLabel }, ...keys.map((key) => ({ value: key, label: key }))];
}

/** 目标版本筛选：0=全部 / -1=未排期 / 包号升序（tl2420 口径）。 */
export function tasklistTargetFilterOptions(versions: TasklistVersion[], t: Translator): TasklistFilterOption[] {
  return [
    { value: "0", label: t("tasklist.list.allTargets") },
    { value: "-1", label: t("tasklist.list.targetNone") },
    ...versions.map((v) => ({
      value: String(v.pack),
      label: `${t("tasklist.cell.targetPack", { pack: v.pack })}${v.status === "released" ? ` · ${t("tasklist.cell.released")}` : ""}`,
    })),
  ];
}
