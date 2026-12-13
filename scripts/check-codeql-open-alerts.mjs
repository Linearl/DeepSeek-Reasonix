#!/usr/bin/env node
// tl2210 P3：CodeQL open 告警登记门（tl2202 §三 P3 提案落地）。
//
// Why: #370「已销案但未 closed」漂移（to-main.md 文档态销案 vs gh 实测 open，
// ≥6 轮重扫未兑现）——open 面没有 in-repo 真相源。本门把「告警状态认知漂移」
// 变成机器裁决态：远端 open 告警必须逐条在 scripts/codeql-open-alerts.json
// 登记（reason+expires，govulncheck 纪律：不许永久静默），未登记 open=红；
// 登记条目已 fixed=提示 shrink 退役（棘轮向下）；API 不可达=红不=绿
// （fail-closed，check-govulncheck.mjs :1048-1051 同款）。#370 若有此门，
// 12-12 重扫后即红，不会拖到调研才发现。
//
// 判例（创门依据，_meta.founding_precedent 同记）：#370 go/allocation-size-overflow
// internal/serve/history_delta.go —— tl2186 钳制形态销案后被实证无效，
// 2026-12-13 15:19Z 由 tl2207（cf4a5b7b54 cap-hint 真修）转 fixed；
// 首版登记表 entries 为空（origin 实测 open=0，gh api 2026-12-14 核对）。
//
// Scope 明示：**仅对账 origin**（Linearl/DeepSeek-Reasonix；CI 内
// GITHUB_REPOSITORY 即 origin）。mirror 仓 Linearl/reasonix 的 203 条 open
// 是第二告警面，不在本门 scope（候拍板单独处置，tl2202 §四4）。
//
// 形态先例（同族复用，不新造编排）：check-govulncheck.mjs（工具输出→清单
// 裁决+--from-file 注入+fail-closed）+ check-known-failures.mjs（例外清单
// +到期回阻断+shrink 提示）双范本。
//
// Usage:
//   node scripts/check-codeql-open-alerts.mjs                     # live 对账（gh api）
//   node scripts/check-codeql-open-alerts.mjs --repo owner/name   # 覆盖 repo
//   node scripts/check-codeql-open-alerts.mjs --from-file f.json  # 注入合成 open 清单（自测/对拍）
// Exit 0 = clean; exit 1 = unregistered open / expired / registry invalid / API unreachable.

import { readFileSync } from "node:fs";
import { spawnSync } from "node:child_process";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const ROOT = process.cwd();
const REGISTRY_FILE = "scripts/codeql-open-alerts.json";
const PER_PAGE = 100;

// gh api paginated open-alert fetch. Returns { alerts } or { error }.
// An empty stdout / non-JSON / non-array is an ERROR (fail-closed) — pulling
// nothing must never read as "no alerts".
export function fetchOpenAlerts(repo) {
  const alerts = [];
  for (let page = 1; ; page += 1) {
    const run = spawnSync(
      "gh",
      ["api", `repos/${repo}/code-scanning/alerts?state=open&per_page=${PER_PAGE}&page=${page}`],
      { encoding: "utf8", maxBuffer: 64 * 1024 * 1024 },
    );
    if (run.error) return { error: `gh failed: ${run.error.message}` };
    if (run.status !== 0) return { error: `gh api exited ${run.status}: ${(run.stderr || "").trim().slice(0, 400)}` };
    let batch;
    try {
      batch = parseAlertsOutput(run.stdout);
    } catch (err) {
      return { error: `gh api page ${page}: ${err.message}` };
    }
    alerts.push(...batch);
    if (batch.length < PER_PAGE) return { alerts };
  }
}

export function parseAlertsOutput(stdout) {
  const text = (stdout ?? "").trim();
  if (text.length === 0) throw new Error("empty output — refusing to read as 'no alerts' (fail-closed)");
  const parsed = JSON.parse(text);
  if (!Array.isArray(parsed)) throw new Error("response is not an alert array");
  return parsed;
}

export function loadRegistry(root) {
  let raw;
  try {
    raw = readFileSync(resolve(root, REGISTRY_FILE), "utf8");
  } catch {
    return { error: `${REGISTRY_FILE} missing — the open-alert registry is load-bearing (fail-closed)` };
  }
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch (err) {
    return { error: `${REGISTRY_FILE} is not valid JSON: ${err.message}` };
  }
  if (!Array.isArray(parsed.entries)) {
    return { error: `${REGISTRY_FILE}: entries array missing` };
  }
  for (const e of parsed.entries) {
    for (const field of ["number", "rule", "path", "reason", "expires"]) {
      if (e[field] === undefined || e[field] === null || e[field] === "") {
        return { error: `${REGISTRY_FILE}: entry #${e.number ?? "?"} missing ${field} (reason+expires are mandatory — no permanent silences)` };
      }
    }
    if (!/^\d{4}-\d{2}-\d{2}$/.test(String(e.expires))) {
      return { error: `${REGISTRY_FILE}: entry #${e.number} expires must be YYYY-MM-DD` };
    }
  }
  const byNumber = parsed.entries.map((e) => e.number);
  for (let i = 1; i < byNumber.length; i++) {
    if (byNumber[i - 1] >= byNumber[i]) {
      return { error: `${REGISTRY_FILE}: entries not in ascending alert-number order — keep the registry reviewed` };
    }
  }
  return { registry: parsed };
}

// Core adjudication: registry entries vs the fetched open-alert list.
export function adjudicate(registry, alerts, today) {
  const lines = [];
  let ok = true;
  const byNumber = new Map(alerts.map((a) => [a.number, a]));
  const registered = new Set(registry.entries.map((e) => e.number));

  for (const alert of alerts) {
    const entry = registry.entries.find((e) => e.number === alert.number);
    if (!entry) {
      ok = false;
      const rule = alert.rule?.id ?? "?";
      const path = alert.most_recent_instance?.location?.path ?? "?";
      lines.push(
        `[codeql-open-alerts] UNREGISTERED OPEN: alert #${alert.number} ${rule} ${path}\n` +
          `  fix for real, or register in ${REGISTRY_FILE} with reason+expires (max 90 days) — document-only closure does not count (#370 precedent)`,
      );
      continue;
    }
    const rule = alert.rule?.id ?? "?";
    const path = alert.most_recent_instance?.location?.path ?? "?";
    if (entry.rule !== rule || entry.path !== path) {
      ok = false;
      lines.push(`[codeql-open-alerts] REGISTRY MISMATCH: alert #${alert.number} now ${rule} ${path}, registered as ${entry.rule} ${entry.path}`);
      continue;
    }
    if (String(entry.expires) < today) {
      ok = false;
      lines.push(`[codeql-open-alerts] EXPIRED: alert #${alert.number} (${rule} ${path}) exemption lapsed ${entry.expires} — fix or renew with justification`);
      continue;
    }
    lines.push(`[codeql-open-alerts] registered open: #${alert.number} ${rule} ${path} — ${entry.reason} (expires ${entry.expires})`);
  }

  for (const entry of registry.entries) {
    if (!byNumber.has(entry.number)) {
      lines.push(`[codeql-open-alerts] RECOVERED: #${entry.number} (${entry.rule} ${entry.path}) no longer open — shrink the registry entry (ratchet down)`);
    }
  }

  if (ok) {
    lines.push(
      `[codeql-open-alerts] clean: ${alerts.length} open alert(s) on origin, all registered with reason+expires; registry ${registry.entries.length} entr(ies)`,
    );
  }
  return { ok, lines };
}

export function runChecks(root, { alerts = null, fetchError = null, today = null } = {}) {
  const loaded = loadRegistry(root);
  if (loaded.error) {
    return { ok: false, lines: [`[codeql-open-alerts] ${loaded.error}`] };
  }
  const day = today ?? new Date().toISOString().slice(0, 10);
  if (fetchError) {
    return { ok: false, lines: [`[codeql-open-alerts] FETCH FAILED: ${fetchError} — fail-closed, never read as "no alerts"`] };
  }
  if (alerts === null) {
    return { ok: false, lines: ["[codeql-open-alerts] no alert source provided (live fetch or --from-file)"] };
  }
  return adjudicate(loaded.registry, alerts, day);
}

function resolveRepo(args) {
  const flagIdx = args.indexOf("--repo");
  if (flagIdx !== -1 && args[flagIdx + 1]) return args[flagIdx + 1];
  if (process.env.GITHUB_REPOSITORY) return process.env.GITHUB_REPOSITORY;
  const run = spawnSync("git", ["remote", "get-url", "origin"], { encoding: "utf8" });
  const url = (run.stdout || "").trim();
  const m = url.match(/github\.com[/:](.+?)(?:\.git)?$/);
  if (m) return m[1];
  throw new Error("cannot resolve repo (pass --repo owner/name or set GITHUB_REPOSITORY)");
}

function main() {
  const root = resolve(process.cwd(), join(fileURLToPath(import.meta.url), "..", ".."));
  const args = process.argv.slice(2);
  let alerts;
  const fromIdx = args.indexOf("--from-file");
  if (fromIdx !== -1) {
    try {
      alerts = parseAlertsOutput(readFileSync(args[fromIdx + 1], "utf8"));
    } catch (err) {
      console.log(`[codeql-open-alerts] --from-file: ${err.message}`);
      process.exitCode = 1;
      return;
    }
  } else {
    let repo;
    try {
      repo = resolveRepo(args);
    } catch (err) {
      console.log(`[codeql-open-alerts] ${err.message}`);
      process.exitCode = 1;
      return;
    }
    const fetched = fetchOpenAlerts(repo);
    if (fetched.error) {
      console.log(`[codeql-open-alerts] FETCH FAILED: ${fetched.error} — fail-closed, never read as "no alerts"`);
      process.exitCode = 1;
      return;
    }
    alerts = fetched.alerts;
  }
  const { ok, lines } = runChecks(root, { alerts });
  for (const line of lines) console.log(line);
  process.exitCode = ok ? 0 : 1;
}

if (process.argv[1] && fileURLToPath(import.meta.url) === resolve(process.argv[1])) {
  main();
}
