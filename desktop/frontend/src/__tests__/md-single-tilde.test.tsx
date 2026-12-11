// Run: npx tsx src/__tests__/md-single-tilde.test.tsx
//
// tl2175: GFM 删除线 singleTilde 关闭的破坏即红对偶。
// 背景：GFM 默认 `~text~`（单波浪）也触发删除线，中文时间区间写法
// 「2.0~28.3s vs 15.9~29.6s」里两个 ~ 被配对，中间文本被划掉。
// 处置：reasonixRemarkPlugins 与 TasklistTaskModal 均 remarkGfm({singleTilde:false})。

import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import ReactMarkdown from "react-markdown";
import { reasonixRemarkPlugins } from "../lib/markdownRemarkPlugins";

let passed = 0;
let failed = 0;

function ok(value: unknown, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function render(md: string): string {
  return renderToStaticMarkup(
    createElement(ReactMarkdown, { remarkPlugins: reasonixRemarkPlugins }, md),
  );
}

// 1. 时间区间的裸 ~ 不得触发删除线（本件主诉求，回归即红）
const range = render("但两个活动段重叠（spk1 2.0~28.3s vs spk2 15.9~29.6s）需核查");
ok(!range.includes("<del>"), "时间区间 2.0~28.3s vs 15.9~29.6s 无删除线");
ok(range.includes("2.0~28.3s") && range.includes("15.9~29.6s"), "两个 ~ 原样保留");

// 2. 单波浪 ~text~ 保留原文（singleTilde:false 的定义行为）
const single = render("值 ~approx~ 保留");
ok(!single.includes("<del>") && single.includes("~approx~"), "单波浪 ~approx~ 保留原文");

// 3. 对偶：~~text~~ 双波浪仍是删除线（别把删除线整个弄没）
const dbl = render("这是 ~~删除~~ 保留");
ok(dbl.includes("<del>") && dbl.includes("删除"), "双波浪 ~~删除~~ 仍渲染删除线");

// 4. 真实用户报障原文形态（1:1 复刻 ANC 对话消息段）
const real = render("但两个活动段重叠（spk1 2.0~28.3s vs spk2 15.9~29.6s）需核查。先看图：");
ok(!real.includes("<del>"), "报障原文段零删除线");

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
