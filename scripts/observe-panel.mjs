#!/usr/bin/env node
// observe-panel.mjs —— tl1980 观测基建二期模块 2：观测面板（离线自包含
// HTML，开发者向聚合视图；任务书 non-goal「面板不进 stable 功能面」——
// 桌面 UI 零触碰，`node scripts/observe-panel.mjs …` 生成一份 HTML 打开即看）。
//
//   node scripts/observe-panel.mjs --metrics <trend.jsonl|目录> \
//        [--telemetry <session.telemetry.json ...>] [--log <desktop.log|目录> ...] \
//        [--serve-log <serve.log|目录> ...] [--turn <trace_id>] [--out observe-panel.html]
//
// 四个区块（全部复用二期/一期脚本导出——SSOT，不另起解析）：
//   1. metrics 趋势：按天表 + 关键计数器 sparkline（内联 SVG）+ 突增标记
//      （复用 metrics-trend.mjs 的 dayBuckets/detectSpikes）；
//   2. 回合计数表：telemetry turnTrace 块（一期落盘；复用 turn-metrics.mjs
//      fromTelemetry/fromLog——与 turn-metrics CLI 读数同源即对账）；
//   3. trace 瀑布：--turn（或自动取最近回合）的五环节+传输 span（复用
//      turn-trace.mjs collectTraces/pairSpans，跨进程双源合并）；
//   4. 关联树：trace_link 边（子代理派发/跨身份关联）。
// 红线：渲染前全部字符串过 redactHtml（Go obsredact 规则的 JS 镜像）——
// 观测出口不得泄漏凭据/用户路径；HTML 自包含（零外链、零脚本依赖）。

import { readFileSync, readdirSync, statSync, writeFileSync } from "node:fs";
import { basename, join } from "node:path";
import { pathToFileURL } from "node:url";
import { TREND_METRICS, buildReport, fail } from "./metrics-trend.mjs";
import { collectTraces, extractLinkLine, pairSpans, tokenizeSlogLine } from "./turn-trace.mjs";
import { fromLog, fromTelemetry } from "./turn-metrics.mjs";

function parseArgs(argv) {
  const args = { metrics: "", telemetry: [], logs: [], serveLogs: [], turn: "", out: "observe-panel.html" };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    const one = () => argv[++i] ?? "";
    if (a === "--metrics") args.metrics = one();
    else if (a === "--telemetry") { const v = one(); if (v) args.telemetry.push(v); }
    else if (a === "--log") { const v = one(); if (v) args.logs.push(v); }
    else if (a === "--serve-log") { const v = one(); if (v) args.serveLogs.push(v); }
    else if (a === "--turn") args.turn = one();
    else if (a === "--out") args.out = one() || args.out;
    else fail(2, `未知参数 ${a}（支持 --metrics/--telemetry/--log/--serve-log/--turn/--out）`);
  }
  if (!args.metrics && args.telemetry.length === 0 && args.logs.length === 0 && args.serveLogs.length === 0) {
    fail(2, "缺少数据源：--metrics/--telemetry/--log/--serve-log 至少给一个");
  }
  return args;
}

function expandAny(inputs, dirPattern) {
  const files = [];
  for (const input of inputs) {
    const st = statSync(input, { throwIfNoEntry: false });
    if (st?.isDirectory()) {
      const names = readdirSync(input).filter((n) => dirPattern.test(n)).sort();
      for (const n of names) files.push(join(input, n));
    } else if (st?.isFile()) {
      files.push(input);
    }
  }
  return files;
}

export function esc(s) {
  return String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
}

// redactHtml 是 Go internal/obsredact 的 JS 渲染侧镜像（凭据形态 + 用户
// 路径账号段）。观测出口的最后一道闸：即便上游字段被污染，HTML 里也不
// 出现裸样本。规则与 Go 侧同表维护（schema 文档 §9）。
export function redactHtml(s) {
  let v = String(s);
  v = v.replace(/\b(?:gh[pousr]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{20,})\b/g, "[redacted-gh-token]");
  v = v.replace(/\bAKIA[0-9A-Z]{16}\b/g, "[redacted-aws-key]");
  v = v.replace(/\bAIza[0-9A-Za-z_-]{30,}\b/g, "[redacted-gcp-key]");
  v = v.replace(/\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b/g, "[redacted-jwt]");
  v = v.replace(/\bsk-[A-Za-z0-9_-]{16,}\b/g, "sk-[redacted]");
  v = v.replace(/\bBearer\s+[A-Za-z0-9._~+/=-]{12,}/gi, "Bearer [redacted]");
  v = v.replace(/([A-Za-z]:\\+Users\\+)[^\\'"\s<>|:*?]+/g, "$1<user>");
  v = v.replace(/((?:\/home|\/Users)\/)[^/\s'":]+/g, "$1<user>");
  return v;
}

const REDACT_NOTE = "渲染前已过脱敏镜像（凭据形态/用户路径账号段替换为占位符）——观测出口不出裸样本。";

// sparkline 生成一条内联 SVG 折线（零依赖；单值序列，值全 0 也渲染基线）。
export function sparkline(values, width = 240, height = 48) {
  const pad = 3;
  const max = Math.max(...values, 1);
  const n = values.length;
  if (n === 0) return "";
  const pts = values.map((v, i) => {
    const x = pad + (i * (width - 2 * pad)) / Math.max(1, n - 1);
    const y = height - pad - (v / max) * (height - 2 * pad);
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  });
  return `<svg class="spark" viewBox="0 0 ${width} ${height}" role="img">${pts.map((p) => `<circle cx="${p.split(",")[0]}" cy="${p.split(",")[1]}" r="1.6"/>`).join("")}<polyline fill="none" points="${pts.join(" ")}"/></svg>`;
}

// renderPanel 生成自包含 HTML。入参全部是已解析的结构化数据（不读文件）。
export function renderPanel({ report, turns, turnSources, traces, links, turnId }) {
  const parts = [];
  parts.push(`<!doctype html><html lang="zh"><head><meta charset="utf-8"><title>Reasonix 观测面板</title><style>
body{font:13px/1.5 system-ui,sans-serif;margin:24px;color:#1a1a1a;max-width:1080px}
h1{font-size:20px} h2{font-size:15px;border-bottom:1px solid #ddd;padding-bottom:4px;margin-top:28px}
table{border-collapse:collapse;margin:8px 0} th,td{border:1px solid #ddd;padding:2px 8px;text-align:right;font-variant-numeric:tabular-nums}
th{background:#f5f5f5} td:first-child,th:first-child{text-align:left}
.spark{width:240px;height:48px} .spark polyline{stroke:#2563eb;stroke-width:1.5} .spark circle{fill:#2563eb}
.spike{color:#b91c1c;font-weight:600}
.wf{position:relative;height:20px;background:#f8fafc;border:1px solid #eee;border-radius:3px}
.wfbar{position:absolute;height:14px;top:3px;background:#60a5fa;border-radius:2px;min-width:2px}
.wfbar.hop{background:#f59e0b}
.wfrow{display:grid;grid-template-columns:180px 1fr 130px;gap:8px;align-items:center;margin:3px 0}
.meta{color:#666;font-size:12px} .src-go{color:#0891b2} .src-fe{color:#7c3aed} .src-serve{color:#b45309}
li{margin:2px 0} code{background:#f5f5f5;padding:0 4px;border-radius:3px}
.note{background:#fffbeb;border:1px solid #fde68a;border-radius:6px;padding:8px 12px;margin:12px 0;font-size:12px}
</style></head><body>`);
  parts.push(`<h1>Reasonix 观测面板</h1><p class="meta">${esc(REDACT_NOTE)}</p>`);

  // 1. metrics 趋势
  if (report) {
    parts.push(`<h2>metrics 趋势（按天增量，来自 trend.jsonl）</h2>`);
    if (report.days.length === 0) {
      parts.push(`<p class="meta">无趋势行。</p>`);
    } else {
      const spikesByDay = new Map(report.spikes.map((s) => [`${s.date}|${s.metric}`, s]));
      parts.push(`<table><tr><th>日期</th>${TREND_METRICS.map((m) => `<th>${esc(m)}</th>`).join("")}</tr>`);
      for (const day of report.days) {
        const tds = TREND_METRICS.map((m) => {
          const spike = spikesByDay.get(`${day.date}|${m}`);
          return `<td${spike ? ' class="spike" title="突增"' : ""}>${day[m]}</td>`;
        });
        parts.push(`<tr><td>${esc(day.date)}</td>${tds.join("")}</tr>`);
      }
      parts.push(`</table>`);
      const keys = ["turns", "fenceDrops", "lockWaits", "gapGe1000", "hydrateCount"];
      parts.push(`<table><tr><th>计数器</th><th>走势</th><th>合计</th></tr>`);
      for (const k of keys) {
        const series = report.days.map((d) => d[k]);
        parts.push(`<tr><td>${esc(k)}</td><td>${sparkline(series)}</td><td>${series.reduce((a, b) => a + b, 0)}</td></tr>`);
      }
      parts.push(`</table>`);
      if (report.spikes.length > 0) {
        parts.push(`<p>突增标记：${report.spikes.map((s) => `<span class="spike">${esc(s.date)} ${esc(s.metric)}=${s.value}(中位 ${s.medianPrev})</span>`).join("、")}</p>`);
      }
      parts.push(`<p class="meta">boot 分段：${report.boots.length} 个（${report.boots.map((b) => `${esc(String(b.boot))}${b.ver ? "@" + esc(b.ver) : ""}`).join("，")}）</p>`);
    }
  }

  // 2. 回合计数表（一期 telemetry 落盘/日志兜底）
  if (turns) {
    parts.push(`<h2>回合计数（telemetry turnTrace 块 + 日志兜底）</h2>`);
    if (turns.length === 0) {
      parts.push(`<p class="meta">无回合记录。</p>`);
    } else {
      parts.push(`<table><tr><th>来源</th><th>turnId</th><th>wire</th><th>bridge</th><th>sub</th><th>commit</th><th>flush</th><th>fenceDrops</th><th>replaySkips</th></tr>`);
      for (const t of turns) {
        const src = turnSources.get(t) ?? "telemetry";
        parts.push(`<tr><td class="${esc(src)}">${esc(src)}</td><td><code>${esc(redactHtml(t.turnId))}</code></td><td>${t.wireDeltas ?? 0}</td><td>${t.bridgeDeltas ?? 0}</td><td>${t.subDeltas ?? 0}</td><td>${t.commitDeltas ?? 0}</td><td>${t.flushCount ?? 0}</td><td>${t.fenceDrops ?? 0}</td><td>${t.replaySkips ?? 0}</td></tr>`);
      }
      parts.push(`</table>`);
    }
  }

  // 3. trace 瀑布
  if (turnId) {
    parts.push(`<h2>trace 瀑布：<code>${esc(redactHtml(turnId))}</code></h2>`);
    if (!traces || traces.spans.length === 0) {
      parts.push(`<p class="meta">该 trace 身份在这些日志里没有 span（跨进程场景记得给 --log 与 --serve-log 两个目录）。</p>`);
    } else {
      const min = Math.min(...traces.spans.map((s) => s.begin.tsMs));
      const max = Math.max(...traces.spans.map((s) => s.end.tsMs));
      const spanMs = Math.max(1, max - min);
      parts.push(`<div>`);
      for (const { span, begin, end } of traces.spans) {
        const left = ((begin.tsMs - min) / spanMs) * 100;
        const width = Math.max(0.4, ((end.tsMs - begin.tsMs) / spanMs) * 100);
        const srcClass = begin.source.includes("serve.log") || end.source.includes("serve.log") ? "src-serve" : begin.source.includes("frontend") ? "src-fe" : "src-go";
        const durMs = Math.max(0, end.tsMs - begin.tsMs);
        parts.push(`<div class="wfrow"><span class="${srcClass}">${esc(span)}</span><div class="wf"><div class="wfbar${span.startsWith("serve-") ? " hop" : ""}" style="left:${left.toFixed(2)}%;width:${width.toFixed(2)}%"></div></div><span class="meta">${durMs}ms · ${esc(redactHtml(begin.source.replace(/^.*[/\\]/, "")))}${begin.source !== end.source ? "…" + esc(redactHtml(end.source.replace(/^.*[/\\]/, ""))) : ""}</span></div>`);
      }
      parts.push(`</div>`);
      if (traces.links.length > 0) {
        parts.push(`<p>关联边：${traces.links.map((l) => `<code>${esc(redactHtml(l.parent || "(root)"))}</code> → <code>${esc(redactHtml(l.trace_id))}</code> (${esc(l.relation)})`).join("；")}</p>`);
      }
    }
  }

  // 4. 关联树（全部 link 行）
  if (links) {
    parts.push(`<h2>关联树（trace_link）</h2>`);
    if (links.length === 0) {
      parts.push(`<p class="meta">日志中无关联边。</p>`);
    } else {
      parts.push(`<ul>${links.map((l) => `<li><code>${esc(redactHtml(l.parent || "(root)"))}</code> → <code>${esc(redactHtml(l.trace_id))}</code> <span class="meta">(${esc(l.relation)})</span></li>`).join("")}</ul>`);
    }
  }

  parts.push(`<p class="note">${esc("面板为离线开发者视图：数据来自本地日志/telemetry/trend 落盘，无网络请求；重新生成请重跑 scripts/observe-panel.mjs。")}</p>`);
  parts.push(`</body></html>`);
  return parts.join("\n");
}

function main() {
  const args = parseArgs(process.argv.slice(2));

  // 趋势面
  let report = null;
  if (args.metrics) {
    const trendFiles = expandAny([args.metrics], /^trend\.jsonl(\.\d+)?$/);
    if (trendFiles.length === 0) fail(2, `--metrics 无匹配文件：${args.metrics}`);
    report = buildReport(loadTrendRows(trendFiles), {});
  }

  // 回合计数面：telemetry 主源 + 日志兜底（turn-metrics 同解析=对账同源）
  const turns = [];
  const turnSources = new Map();
  const telemetryFiles = expandAny(args.telemetry, /\.telemetry\.json$/);
  for (const file of telemetryFiles) {
    let json;
    try {
      json = JSON.parse(readFileSync(file, "utf8"));
    } catch (err) {
      fail(3, `telemetry.json 解析失败 ${file}：${String(err?.message ?? err)}`);
    }
    const src = fromTelemetry(basename(file), json);
    for (const t of src.turns) {
      turns.push(t);
      turnSources.set(t, "telemetry");
    }
  }
  const desktopFiles = expandAny(args.logs, /^desktop\.log(\.\d+)?$/);
  const serveFiles = expandAny(args.serveLogs, /^serve\.log(\.\d+)?$/);
  for (const file of desktopFiles) {
    const src = fromLog(basename(file), readFileSync(file, "utf8"));
    for (const t of src.turns) {
      turns.push(t);
      turnSources.set(t, "log-fallback");
    }
  }

  // 自动挑最近回合（未给 --turn 时）：telemetry 到达序最后一个 turnId
  let turnId = args.turn;
  if (!turnId && turns.length > 0) turnId = turns[turns.length - 1].turnId;

  // 瀑布与关联树（desktop+serve 双源）
  let traces = null;
  const logFiles = [...desktopFiles, ...serveFiles];
  if (turnId && logFiles.length > 0) {
    let collected;
    try {
      collected = collectTraces(logFiles, turnId);
    } catch (err) {
      fail(5, String(err?.message ?? err));
    }
    let spans = [];
    try {
      spans = pairSpans(collected.records);
    } catch (err) {
      fail(7, String(err?.message ?? err));
    }
    traces = { spans, links: collected.links };
  }
  const allLinks = logFiles.length > 0 ? collectAllLinks(logFiles) : [];

  const total = (report ? report.days.length : 0) + turns.length + (turnId ? 1 : 0) + allLinks.length;
  if (total === 0) {
    fail(6, "没有任何可观测数据（trend/telemetry/log 全空）");
  }

  const html = renderPanel({ report, turns, turnSources, traces, links: allLinks, turnId });
  writeFileSync(args.out, html + "\n", "utf8");
  process.stdout.write(`observe-panel: wrote ${args.out}（turns=${turns.length}${turnId ? `, waterfall=${turnId}` : ""}, links=${allLinks.length}）\n`);
}

function loadTrendRows(files) {
  const rows = [];
  for (const file of files) {
    const text = readFileSync(file, "utf8");
    for (const line of text.split(/\r?\n/)) {
      if (line.trim() === "") continue;
      rows.push(JSON.parse(line));
    }
  }
  rows.sort((a, b) => a.boot - b.boot || a.ts - b.ts);
  return rows;
}

// collectAllLinks 扫全部日志的 link 行（关联树区块用）。
function collectAllLinks(files) {
  const links = [];
  const seen = new Set();
  for (const file of files) {
    const text = readFileSync(file, "utf8");
    const lines = text.split(/\r?\n/);
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      if (!line.includes("feature=turn-trace") || !line.includes("turn trace link")) continue;
      const link = extractLinkLine(tokenizeSlogLine(line), `${file}:${i + 1}`);
      if (!link || link.corrupt) continue;
      const key = `${link.trace_id}|${link.relation}|${link.parent}|${link.tsMs}`;
      if (seen.has(key)) continue;
      seen.add(key);
      links.push(link);
    }
  }
  return links;
}

const isMain = Boolean(process.argv[1]) && import.meta.url === pathToFileURL(process.argv[1]).href;
if (isMain || process.env.OBSERVE_PANEL_FORCE_MAIN === "1") {
  main();
}
