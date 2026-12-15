// tl2160 第8项 — 任务详情弹窗 body 目录（TOC）解析器。
//
// 只处理 ATX 标题（# 到 ###，后必须跟空白——CommonMark 规范）；setext
// （===/--- 下划线式）不支持——tl.py 任务书正文惯例是 ATX，保持解析面
// 最小。代码块 fence（``` 或 ~~~）内的 # 行不算标题——fence 跟踪是本
// 解析器的破坏即红钉面（含 ```go 代码注释样例的 body 若被误解析即红）。
//
// 缩进的 ATX（CommonMark 允许最多 3 空格缩进）同样识别；4+ 空格缩进是
// 代码块（缩进式代码块），不识别。

export interface TasklistOutlineEntry {
  level: 1 | 2 | 3;
  text: string;
}

const FENCE_RE = /^\s{0,3}(```+|~~~+)/;
const ATX_RE = /^\s{0,3}(#{1,3})\s+(.+?)\s*#*\s*$/;

export function parseTasklistOutline(body: string): TasklistOutlineEntry[] {
  const entries: TasklistOutlineEntry[] = [];
  let fence: string | null = null; // 当前未闭合 fence 的标记串（``` vs ~~~）
  for (const line of (body ?? "").split(/\r?\n/)) {
    if (fence !== null) {
      // 闭合 fence：同字符且长度 ≥ 开启长度（CommonMark）；行尾可有多余内容（info string 已在开启行消费）。
      if (line.trim().startsWith(fence[0]) && line.trim().length >= fence.length && /^[`~]+\s*$/.test(line.trim())) {
        fence = null;
      }
      continue;
    }
    const opened = line.match(FENCE_RE);
    if (opened) {
      fence = opened[1];
      continue;
    }
    const atx = line.match(ATX_RE);
    if (atx) {
      entries.push({ level: atx[1].length as 1 | 2 | 3, text: atx[2].trim() });
    }
  }
  return entries;
}
