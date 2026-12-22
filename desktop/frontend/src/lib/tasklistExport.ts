// tl2160 第11项 — 任务列表筛选结果导出（csv/md）。
//
// 数据面：调用方先经 queryTasks 循环 offset 拉全量命中（不依赖已加载页，
// 验收「导出文件行数=筛选命中数」）；本模块只负责文本构建与下载。
// CSV 复用 tableExport 的 escapeCsvCell（公式前缀降级 + BOM，Excel 直开
// 不乱码）；MD 复用 escapeMarkdownTableCell（GFM 表格再解析安全）。
// 状态列口径：CSV 用原 key（机器可读，可与 tl.py 口径互导）；MD 用三语
// 标签（人读）。

import { buildCsvTableText, buildMarkdownTableText, type TableExportData } from "./tableExport";
import { tasklistStatusLabel } from "./tasklistStatus";
import type { Translator } from "./i18n";
import type { TasklistTaskRow } from "./bridge";

export type TasklistExportFormat = "csv" | "md";

// tl2420：8→9 列——追加 targetPack（目标版本；0 显示空串=未排期，机器可读口径
// 与 tl.py `tl list` 的数字/空一致）。
const EXPORT_HEADERS = ["num", "status", "priority", "domain", "title", "created", "done", "note", "targetPack"];

function rowCells(row: TasklistTaskRow, statusLabel: (row: TasklistTaskRow) => string): string[] {
  return [
    String(row.num),
    statusLabel(row),
    row.priority || "",
    row.domain || "",
    row.title || "",
    row.createdAt || "",
    row.doneAt || "",
    row.note || "",
    row.targetPack ? String(row.targetPack) : "", // tl2420：可选缺省=未排期空串
  ];
}

export function buildTasklistCsvText(rows: TasklistTaskRow[]): string {
  const data: TableExportData = {
    header: EXPORT_HEADERS,
    rows: rows.map((r) => rowCells(r, (row) => row.status)),
  };
  return buildCsvTableText(data);
}

export function buildTasklistMdText(rows: TasklistTaskRow[], t: Translator, title: string): string {
  const data: TableExportData = {
    header: EXPORT_HEADERS,
    rows: rows.map((r) => rowCells(r, (row) => tasklistStatusLabel(row.status, t))),
  };
  return [`# ${title}`, "", buildMarkdownTableText(data), ""].join("\n");
}

export function tasklistExportFileName(format: TasklistExportFormat): string {
  const d = new Date();
  const pad = (n: number) => String(n).padStart(2, "0");
  return `tasklist-${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}${pad(d.getSeconds())}.${format}`;
}

/** Blob 下载（MarkdownTable downloadCsvFile 同款三级通道，泛化文件名/MIME）。
 *  返回 false = 环境无 Blob/URL（jsdom 降级面，调用方提示导出失败）。 */
export function downloadTasklistExport(content: string, fileName: string, mime: string): boolean {
  if (
    typeof document === "undefined" ||
    typeof Blob === "undefined" ||
    typeof URL === "undefined" ||
    typeof URL.createObjectURL !== "function"
  ) {
    return false;
  }
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = fileName;
  document.body.appendChild(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(url);
  return true;
}
