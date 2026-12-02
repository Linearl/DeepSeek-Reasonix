#!/usr/bin/env node
// check-govulncheck.mjs — tl1945 govulncheck 分级阻断门禁与例外清单治理。
//
// 形态对齐仓内两族既有门禁（同族复用，不新造编排框架）：
//   1. scripts/check-known-failures.mjs + scripts/known-failures.json（tl1819 / tl1909）：
//      读取工具 JSON 输出落盘文件（--from-file），fail-closed 校验输入与清单，按规则
//      裁决阻断/放行/退役提示。
//   2. desktop/frontend/scripts/runtime-test-baseline.mjs + scripts/desktop-slowtest-baseline.json
//      （tl1909 / tl1944）：JSON 采用 `_meta`（含 count/history 谱系）+ 严格字母序 `entries`；
//      无自动增项通道，支持 `shrink` 收缩退役与 `--self-test`。
//
// 分级阻断策略（只针对当前 scan_level 实际命中的漏洞；默认 symbol 级即代码实际调用）：
//   - CRITICAL / HIGH      → CI 阻断（exit 1），除非在 scripts/govulncheck-allowlist.json
//                            内有未过期豁免条目（today <= expires）
//   - UNKNOWN（无法定级）  → 默认 fail-closed 阻断（exit 1），防网络/查表故障变相放行高危；
//                            确需临时放行同样必须带原因与到期日入例外清单
//   - MEDIUM / LOW         → 仅告警提示，不阻断（exit 0），无需入例外清单
//   - 例外到期（today > expires）→ 自动失效回阻断（exit 1），防例外清单反向腐烂
//
// 用法：
//   node scripts/check-govulncheck.mjs --from-file govulncheck.json [options]
//     --allowlist <path>     例外清单路径（默认 scripts/govulncheck-allowlist.json）
//     --today <YYYY-MM-DD>   指定判定日期（默认 UTC 当日，便于确定性验收到期边界）
//     --severity-map <path>  本地严重度映射 JSON（离线测试/覆盖，键为 GO/GHSA/CVE ID）
//     --no-lookup            禁用在线严重度查询（OSV / GitHub Advisory / NVD）
//     --json                 同时输出机器可读 JSON 判定结果
//   node scripts/check-govulncheck.mjs --validate [--allowlist <path>] [--today <YYYY-MM-DD>] [--fail-on-expired]
//   node scripts/check-govulncheck.mjs shrink <GO-ID...> [--allowlist <path>] [--task <id>] [--note <text>] [--date <YYYY-MM-DD>] [--dry-run]
//   node scripts/check-govulncheck.mjs --self-test

import { spawnSync } from "node:child_process";
import { readFileSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
export const DEFAULT_ALLOWLIST = resolve(HERE, "govulncheck-allowlist.json");
export const DEFAULT_MAX_EXEMPTION_DAYS = 90;

export const EXIT_OK = 0;
export const EXIT_BLOCKED = 1;
export const EXIT_USAGE = 2;

export const BLOCKING_SEVERITIES = new Set(["critical", "high", "unknown"]);
export const WARNING_SEVERITIES = new Set(["medium", "low"]);
export const VALID_SEVERITIES = new Set(["critical", "high", "medium", "low", "unknown"]);
export const VULN_ID_PATTERN = /^GO-\d{4}-\d{4,}$/;

const ISO_DATE_PATTERN = /^(\d{4})-(\d{2})-(\d{2})$/;
const SEVERITY_RANK = { unknown: 0, low: 1, medium: 2, high: 3, critical: 4 };
const HTTP_TIMEOUT_MS = 8000;

function compareLex(a, b) {
  return a < b ? -1 : a > b ? 1 : 0;
}

/** 严格校验 YYYY-MM-DD 且为真实公历日期（拦截 2026-02-30 等非法日期），返回 UTC 毫秒戳。 */
export function parseISODate(dateStr) {
  if (typeof dateStr !== "string") return null;
  const m = ISO_DATE_PATTERN.exec(dateStr.trim());
  if (!m) return null;
  const year = Number(m[1]);
  const month = Number(m[2]);
  const day = Number(m[3]);
  const ts = Date.UTC(year, month - 1, day);
  const dt = new Date(ts);
  if (dt.getUTCFullYear() !== year || dt.getUTCMonth() !== month - 1 || dt.getUTCDate() !== day) {
    return null;
  }
  return ts;
}

export function daysBetween(startDateStr, endDateStr) {
  const start = parseISODate(startDateStr);
  const end = parseISODate(endDateStr);
  if (start === null || end === null) return null;
  return Math.round((end - start) / 86_400_000);
}

export function normalizeSeverity(raw) {
  if (typeof raw !== "string") return null;
  const v = raw.trim().toLowerCase();
  if (v === "critical") return "critical";
  if (v === "high") return "high";
  if (v === "moderate" || v === "medium") return "medium";
  if (v === "low" || v === "none") return "low";
  return null;
}

export function severityFromCvssScore(score) {
  if (typeof score !== "number" || !Number.isFinite(score) || score < 0 || score > 10) return null;
  if (score >= 9.0) return "critical";
  if (score >= 7.0) return "high";
  if (score >= 4.0) return "medium";
  return "low";
}

export function maxSeverity(a, b) {
  const ra = SEVERITY_RANK[a] ?? 0;
  const rb = SEVERITY_RANK[b] ?? 0;
  if (ra === 0 && rb === 0) return "unknown";
  return ra >= rb ? a : b;
}

/**
 * FIRST CVSS v3.0 / v3.1 Base Score 计算（零外部依赖）。
 * OSV 仅返回 CVSS:3.x 向量字符串、不含数字分值或文字等级时直接定级。
 */
function cvssRoundup(input) {
  const intInput = Math.round(input * 100000);
  if (intInput % 10000 === 0) return intInput / 100000;
  return (Math.floor(intInput / 10000) + 1) / 10;
}

export function scoreCvssV3Vector(vector) {
  if (typeof vector !== "string" || !/^CVSS:3\.[01]\//.test(vector.trim())) return null;
  const parts = vector.trim().split("/").slice(1);
  const metrics = {};
  for (const part of parts) {
    const idx = part.indexOf(":");
    if (idx <= 0) continue;
    metrics[part.slice(0, idx)] = part.slice(idx + 1);
  }
  const AV = { N: 0.85, A: 0.62, L: 0.55, P: 0.2 }[metrics.AV];
  const AC = { L: 0.77, H: 0.44 }[metrics.AC];
  const S = metrics.S;
  const PR =
    S === "C"
      ? { N: 0.85, L: 0.68, H: 0.5 }[metrics.PR]
      : S === "U"
        ? { N: 0.85, L: 0.62, H: 0.27 }[metrics.PR]
        : undefined;
  const UI = { N: 0.85, R: 0.62 }[metrics.UI];
  const C = { H: 0.56, L: 0.22, N: 0 }[metrics.C];
  const I = { H: 0.56, L: 0.22, N: 0 }[metrics.I];
  const A = { H: 0.56, L: 0.22, N: 0 }[metrics.A];
  if ([AV, AC, PR, UI, C, I, A].some((v) => v === undefined)) return null;

  const iss = 1 - (1 - C) * (1 - I) * (1 - A);
  const impact = S === "U" ? 6.42 * iss : 7.52 * (iss - 0.029) - 3.25 * Math.pow(iss - 0.02, 15);
  const exploitability = 8.22 * AV * AC * PR * UI;
  const score =
    impact <= 0
      ? 0
      : S === "U"
        ? cvssRoundup(Math.min(impact + exploitability, 10))
        : cvssRoundup(Math.min(1.08 * (impact + exploitability), 10));
  return { score, severity: severityFromCvssScore(score) };
}

/** 从 OSV 对象提取内联严重度（支持 database_specific.severity、CVSS_V3 向量及数值分值）。 */
export function extractSeverityFromOsvEntry(osv, sourceLabel = "osv-inline") {
  if (!osv || typeof osv !== "object") return null;
  let bestSeverity = "unknown";
  let bestScore = null;
  let bestVector = null;

  const dbSev = normalizeSeverity(osv.database_specific?.severity);
  if (dbSev) {
    bestSeverity = maxSeverity(bestSeverity, dbSev);
  }

  if (Array.isArray(osv.severity)) {
    for (const item of osv.severity) {
      if (!item || typeof item !== "object") continue;
      const rawScore = item.score;
      if (typeof rawScore === "number") {
        const sev = severityFromCvssScore(rawScore);
        if (sev) {
          if (SEVERITY_RANK[sev] >= SEVERITY_RANK[bestSeverity]) {
            bestSeverity = sev;
            bestScore = rawScore;
          }
        }
      } else if (typeof rawScore === "string") {
        const numeric = Number(rawScore);
        if (Number.isFinite(numeric) && rawScore.trim() !== "") {
          const sev = severityFromCvssScore(numeric);
          if (sev && SEVERITY_RANK[sev] >= SEVERITY_RANK[bestSeverity]) {
            bestSeverity = sev;
            bestScore = numeric;
          }
        } else {
          const v3 = scoreCvssV3Vector(rawScore);
          if (v3 && v3.severity) {
            if (SEVERITY_RANK[v3.severity] >= SEVERITY_RANK[bestSeverity]) {
              bestSeverity = v3.severity;
              bestScore = v3.score;
              bestVector = rawScore;
            }
          } else if (!bestVector && /^CVSS:/i.test(rawScore)) {
            bestVector = rawScore;
          }
        }
      }
    }
  }

  if (bestSeverity === "unknown") return null;
  return {
    severity: bestSeverity,
    score: bestScore,
    vector: bestVector,
    source: sourceLabel,
  };
}

/**
 * 解析 `govulncheck -json` 流式输出（多行缩进拼接 JSON 对象，非单行 NDJSON）。
 * 空输出 / 语法损坏 / 缺失 config 头均 fail-closed 抛错。
 */
export function parseGovulncheckJSON(text) {
  if (typeof text !== "string" || !text.trim()) {
    throw new Error("govulncheck JSON output is empty (fail-closed)");
  }
  const messages = [];
  let depth = 0;
  let start = -1;
  let inString = false;
  let escaped = false;

  for (let i = 0; i < text.length; i += 1) {
    const ch = text[i];
    if (inString) {
      if (escaped) escaped = false;
      else if (ch === "\\") escaped = true;
      else if (ch === '"') inString = false;
      continue;
    }
    if (ch === '"') {
      if (depth === 0) {
        throw new Error(`unexpected token '"' outside JSON object at offset ${i}`);
      }
      inString = true;
      continue;
    }
    if (ch === "{") {
      if (depth === 0) start = i;
      depth += 1;
    } else if (ch === "}") {
      if (depth === 0) {
        throw new Error(`unexpected closing '}' at offset ${i}`);
      }
      depth -= 1;
      if (depth === 0 && start >= 0) {
        const slice = text.slice(start, i + 1);
        let obj;
        try {
          obj = JSON.parse(slice);
        } catch (err) {
          throw new Error(`invalid JSON object in govulncheck stream at offset ${start}: ${err.message}`);
        }
        messages.push(obj);
        start = -1;
      }
    } else if (depth === 0 && !/\s/.test(ch)) {
      throw new Error(`unexpected non-JSON character "${ch}" at offset ${i}`);
    }
  }

  if (depth !== 0 || inString) {
    throw new Error("truncated/unterminated JSON object in govulncheck stream (fail-closed)");
  }

  let config = null;
  let sbom = null;
  const osvs = new Map();
  const findings = [];

  for (const msg of messages) {
    if (!msg || typeof msg !== "object") continue;
    if (msg.config) config = msg.config;
    if (msg.SBOM) sbom = msg.SBOM;
    if (msg.osv && typeof msg.osv.id === "string") osvs.set(msg.osv.id, msg.osv);
    if (msg.finding && typeof msg.finding.osv === "string") findings.push(msg.finding);
  }

  if (!config || typeof config.protocol_version !== "string") {
    throw new Error("govulncheck JSON stream missing required config header (fail-closed)");
  }

  return { config, sbom, osvs, findings, messageCount: messages.length };
}

function findingLevel(finding) {
  const first = Array.isArray(finding.trace) && finding.trace.length > 0 ? finding.trace[0] : null;
  if (!first) return "module";
  if (typeof first.function === "string" && first.function.length > 0) return "symbol";
  if (typeof first.package === "string" && first.package.length > 0) return "package";
  return "module";
}

function isFindingActiveForScanLevel(levels, scanLevel) {
  const lvl = scanLevel || "symbol";
  if (lvl === "symbol") return levels.has("symbol");
  if (lvl === "package") return levels.has("symbol") || levels.has("package");
  return levels.size > 0;
}

/**
 * 按 OSV ID 聚合 finding，严格复用 govulncheck 自身 scan_level 判定口径：
 *   - scan_level=symbol（默认）：仅 trace[0].function 非空者计入 active（代码实际调用）
 *   - scan_level=package：symbol 或 package 级命中计入 active
 *   - scan_level=module：所有 finding 计入 active
 */
export function aggregateFindings(parsed) {
  const scanLevel = parsed.config?.scan_level || "symbol";
  const byId = new Map();

  for (const f of parsed.findings) {
    const id = f.osv;
    const level = findingLevel(f);
    const first = Array.isArray(f.trace) && f.trace.length > 0 ? f.trace[0] : {};
    let record = byId.get(id);
    if (!record) {
      const osv = parsed.osvs.get(id) || { id, aliases: [], summary: "" };
      record = {
        id,
        osv,
        aliases: Array.isArray(osv.aliases) ? [...osv.aliases] : [],
        summary: osv.summary || "",
        url: osv.database_specific?.url || `https://pkg.go.dev/vuln/${id}`,
        module: first.module || "",
        version: first.version || "",
        fixedVersion: f.fixed_version || "",
        levels: new Set(),
        traces: [],
      };
      byId.set(id, record);
    }
    record.levels.add(level);
    if (!record.fixedVersion && f.fixed_version) record.fixedVersion = f.fixed_version;
    if (!record.module && first.module) record.module = first.module;
    if (!record.version && first.version) record.version = first.version;
    if (level === "symbol" && Array.isArray(f.trace)) {
      record.traces.push(f.trace);
    }
  }

  const active = [];
  const uncalled = [];
  for (const id of [...byId.keys()].sort(compareLex)) {
    const rec = byId.get(id);
    const normalized = {
      ...rec,
      levels: [...rec.levels],
    };
    if (isFindingActiveForScanLevel(rec.levels, scanLevel)) {
      active.push(normalized);
    } else {
      uncalled.push(normalized);
    }
  }

  return { scanLevel, active, uncalled };
}

/**
 * 加载例外清单：缺文件 / 坏 JSON / 缺字段 / 非法日期 / 无到期日 / 超出最长豁免期
 * 一律 fail-closed 抛错，杜绝无理由或永久豁免混入。
 */
export function loadAllowlist(allowlistPath = DEFAULT_ALLOWLIST) {
  const resolvedPath = resolve(allowlistPath);
  let raw;
  try {
    raw = readFileSync(resolvedPath, "utf8");
  } catch (err) {
    throw new Error(`govulncheck allowlist unreadable: ${resolvedPath} (${err.message})`);
  }
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch (err) {
    throw new Error(`govulncheck allowlist is not valid JSON: ${resolvedPath} (${err.message})`);
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error(`govulncheck allowlist root must be a JSON object: ${resolvedPath}`);
  }
  if (!parsed._meta || typeof parsed._meta !== "object" || Array.isArray(parsed._meta)) {
    throw new Error(`govulncheck allowlist missing "_meta" object: ${resolvedPath}`);
  }
  if (!parsed.entries || typeof parsed.entries !== "object" || Array.isArray(parsed.entries)) {
    throw new Error(`govulncheck allowlist missing "entries" object: ${resolvedPath}`);
  }

  const maxDays =
    typeof parsed._meta.policy?.max_exemption_days === "number" && parsed._meta.policy.max_exemption_days > 0
      ? parsed._meta.policy.max_exemption_days
      : DEFAULT_MAX_EXEMPTION_DAYS;

  for (const [id, entry] of Object.entries(parsed.entries)) {
    if (!VULN_ID_PATTERN.test(id)) {
      throw new Error(`govulncheck allowlist invalid vuln ID "${id}" (expected GO-YYYY-NNNN)`);
    }
    if (!entry || typeof entry !== "object" || Array.isArray(entry)) {
      throw new Error(`govulncheck allowlist entry "${id}" must be an object`);
    }
    if (typeof entry.reason !== "string" || !entry.reason.trim()) {
      throw new Error(`govulncheck allowlist entry "${id}" missing non-empty "reason"`);
    }
    if (typeof entry.source !== "string" || !entry.source.trim()) {
      throw new Error(`govulncheck allowlist entry "${id}" missing non-empty "source"`);
    }
    if (typeof entry.registered !== "string" || parseISODate(entry.registered) === null) {
      throw new Error(`govulncheck allowlist entry "${id}" missing valid YYYY-MM-DD "registered"`);
    }
    if (typeof entry.expires !== "string" || parseISODate(entry.expires) === null) {
      throw new Error(`govulncheck allowlist entry "${id}" missing valid YYYY-MM-DD "expires" (every exemption must expire)`);
    }
    const span = daysBetween(entry.registered, entry.expires);
    if (span < 0) {
      throw new Error(`govulncheck allowlist entry "${id}" has expires (${entry.expires}) earlier than registered (${entry.registered})`);
    }
    if (span > maxDays) {
      throw new Error(
        `govulncheck allowlist entry "${id}" exemption span (${span}d) exceeds max_exemption_days (${maxDays}d)`,
      );
    }
    if (entry.severity !== undefined) {
      if (typeof entry.severity !== "string" || !VALID_SEVERITIES.has(entry.severity.toLowerCase())) {
        throw new Error(`govulncheck allowlist entry "${id}" has invalid "severity": ${entry.severity}`);
      }
    }
  }

  return {
    path: resolvedPath,
    data: parsed,
    entries: parsed.entries,
    maxExemptionDays: maxDays,
  };
}

/** 结构与防腐校验（对齐 runtime-test-baseline validateBaseline）。 */
export function validateAllowlist(allowlist, options = {}) {
  const issues = [];
  const keys = Object.keys(allowlist.entries);
  const today = options.today ?? new Date().toISOString().slice(0, 10);
  if (parseISODate(today) === null) {
    throw new Error(`invalid --today date "${today}" (expected YYYY-MM-DD)`);
  }

  if (typeof allowlist.data._meta.count !== "number" || allowlist.data._meta.count !== keys.length) {
    issues.push({
      id: null,
      reason: `_meta.count (${allowlist.data._meta.count}) does not match entries length (${keys.length})`,
    });
  }

  for (let i = 1; i < keys.length; i += 1) {
    if (compareLex(keys[i - 1], keys[i]) >= 0) {
      issues.push({
        id: keys[i],
        reason: `entries keys are not strictly sorted (${keys[i - 1]} >= ${keys[i]})`,
      });
    }
  }

  const expired = [];
  for (const id of keys) {
    const entry = allowlist.entries[id];
    const remaining = daysBetween(today, entry.expires);
    if (remaining < 0) {
      expired.push({ id, expires: entry.expires, overdueDays: -remaining, entry });
      if (options.failOnExpired) {
        issues.push({
          id,
          reason: `exemption expired on ${entry.expires} (${-remaining} day(s) overdue as of ${today})`,
        });
      }
    }
  }

  return { ok: issues.length === 0, issues, expired, count: keys.length, today };
}

/** 纯函数收缩（只减不增，同步更新 _meta.count 与 _meta.history，对齐 runtime-test-baseline）。 */
export function applyShrink(allowlistData, targetIds, options = {}) {
  const currentKeys = Object.keys(allowlistData.entries);
  const removeSet = new Set();
  for (const rawId of targetIds) {
    const id = String(rawId ?? "").trim();
    if (!id) continue;
    if (!Object.prototype.hasOwnProperty.call(allowlistData.entries, id)) {
      throw new Error(`cannot shrink unregistered vuln ID: ${id}`);
    }
    removeSet.add(id);
  }
  if (removeSet.size === 0) {
    throw new Error("shrink requires at least one registered vuln ID");
  }

  const removed = [...removeSet].sort(compareLex);
  const remainingKeys = currentKeys.filter((k) => !removeSet.has(k)).sort(compareLex);
  const nextEntries = {};
  for (const key of remainingKeys) nextEntries[key] = allowlistData.entries[key];

  const today = options.date ?? new Date().toISOString().slice(0, 10);
  if (parseISODate(today) === null) {
    throw new Error(`invalid shrink date "${today}" (expected YYYY-MM-DD)`);
  }

  const historyRecord = {
    date: today,
    task: options.task || "tl1945",
    action: "shrink",
    removed: removed.length,
    remaining: remainingKeys.length,
    ids: removed,
    note: options.note || `收缩已修复/到期漏洞豁免 ${removed.length} 条`,
  };

  const prevHistory = Array.isArray(allowlistData._meta.history) ? allowlistData._meta.history : [];
  const nextData = {
    _meta: {
      ...allowlistData._meta,
      count: remainingKeys.length,
      history: [...prevHistory, historyRecord],
    },
    entries: nextEntries,
  };

  return {
    nextData,
    removed,
    previousCount: currentKeys.length,
    remainingCount: remainingKeys.length,
  };
}

export function formatAllowlistJSON(data) {
  return `${JSON.stringify(data, null, 2)}\n`;
}

// ---------------------------------------------------------------------------
// 在线严重度查询（OSV → GitHub Advisory → NVD），仅对 active 命中漏洞按需调用
// ---------------------------------------------------------------------------

async function fetchJSON(url, { fetchImpl = globalThis.fetch, headers = {}, timeoutMs = HTTP_TIMEOUT_MS } = {}) {
  if (typeof fetchImpl !== "function") return null;
  try {
    const res = await fetchImpl(url, {
      headers: { Accept: "application/json", "User-Agent": "reasonix-govulncheck-gate", ...headers },
      signal: typeof AbortSignal?.timeout === "function" ? AbortSignal.timeout(timeoutMs) : undefined,
    });
    if (!res || !res.ok) return null;
    return await res.json();
  } catch {
    return null;
  }
}

function extractSeverityFromGitHubAdvisory(adv, sourceLabel) {
  if (!adv || typeof adv !== "object") return null;
  let bestSeverity = normalizeSeverity(adv.severity) || "unknown";
  let bestScore = null;
  let bestVector = null;

  const candidates = [
    adv.cvss_severities?.cvss_v4,
    adv.cvss_severities?.cvss_v3,
    adv.cvss,
  ].filter(Boolean);

  for (const c of candidates) {
    if (typeof c.score === "number" && c.score > 0) {
      const sev = severityFromCvssScore(c.score);
      if (sev && SEVERITY_RANK[sev] >= SEVERITY_RANK[bestSeverity]) {
        bestSeverity = sev;
        bestScore = c.score;
        bestVector = c.vector_string || bestVector;
      }
    } else if (typeof c.vector_string === "string" && !bestVector) {
      const v3 = scoreCvssV3Vector(c.vector_string);
      if (v3 && v3.severity && SEVERITY_RANK[v3.severity] >= SEVERITY_RANK[bestSeverity]) {
        bestSeverity = v3.severity;
        bestScore = v3.score;
        bestVector = c.vector_string;
      } else {
        bestVector = c.vector_string;
      }
    }
  }

  if (bestSeverity === "unknown") return null;
  return { severity: bestSeverity, score: bestScore, vector: bestVector, source: sourceLabel };
}

function extractSeverityFromNvdResponse(payload, sourceLabel) {
  const cve = payload?.vulnerabilities?.[0]?.cve;
  const metrics = cve?.metrics;
  if (!metrics || typeof metrics !== "object") return null;

  let bestSeverity = "unknown";
  let bestScore = null;
  let bestVector = null;

  const metricArrays = [
    metrics.cvssMetricV40,
    metrics.cvssMetricV31,
    metrics.cvssMetricV30,
    metrics.cvssMetricV2,
  ].filter(Array.isArray);

  for (const arr of metricArrays) {
    for (const item of arr) {
      const data = item?.cvssData;
      const sev = normalizeSeverity(data?.baseSeverity ?? item?.baseSeverity) || severityFromCvssScore(data?.baseScore);
      if (sev && SEVERITY_RANK[sev] >= SEVERITY_RANK[bestSeverity]) {
        bestSeverity = sev;
        bestScore = typeof data?.baseScore === "number" ? data.baseScore : bestScore;
        bestVector = data?.vectorString || bestVector;
      }
    }
  }

  if (bestSeverity === "unknown") return null;
  return { severity: bestSeverity, score: bestScore, vector: bestVector, source: sourceLabel };
}

function pickHigherResolution(current, candidate) {
  if (!candidate || candidate.severity === "unknown") return current;
  if (!current || current.severity === "unknown") return candidate;
  const curRank = SEVERITY_RANK[current.severity] ?? 0;
  const candRank = SEVERITY_RANK[candidate.severity] ?? 0;
  if (candRank > curRank) return candidate;
  if (candRank === curRank && current.score === null && candidate.score !== null) return candidate;
  return current;
}

/**
 * 解析单条命中漏洞的严重度：
 *   1. 本地覆盖映射（--severity-map，支持 GO/GHSA/CVE 任意 ID 命中）
 *   2. govulncheck JSON 内联 osv.severity / database_specific.severity
 *   3. 在线查询（除非 --no-lookup）：OSV API → GitHub Advisory API → NVD 2.0 API
 * 多源并存取最高严重度（fail-closed）；全源无结果返回 unknown（触发 fail-closed 阻断）。
 */
export async function resolveVulnerabilitySeverity(vuln, options = {}) {
  const { severityMap = null, noLookup = false, fetchImpl = globalThis.fetch, githubToken = process.env.GITHUB_TOKEN } = options;
  const allIds = [vuln.id, ...(vuln.aliases || [])];
  let best = null;

  if (severityMap && typeof severityMap === "object") {
    for (const id of allIds) {
      const mapped = severityMap[id];
      if (!mapped) continue;
      if (typeof mapped === "string") {
        const sev = normalizeSeverity(mapped);
        if (sev) best = pickHigherResolution(best, { severity: sev, score: null, vector: null, source: `severity-map:${id}` });
        else {
          const v3 = scoreCvssV3Vector(mapped);
          if (v3) best = pickHigherResolution(best, { severity: v3.severity, score: v3.score, vector: mapped, source: `severity-map:${id}` });
        }
      } else if (typeof mapped === "number") {
        const sev = severityFromCvssScore(mapped);
        if (sev) best = pickHigherResolution(best, { severity: sev, score: mapped, vector: null, source: `severity-map:${id}` });
      } else if (typeof mapped === "object") {
        const sev = normalizeSeverity(mapped.severity) || severityFromCvssScore(mapped.score);
        if (sev) {
          best = pickHigherResolution(best, {
            severity: sev,
            score: typeof mapped.score === "number" ? mapped.score : null,
            vector: mapped.vector || null,
            source: `severity-map:${id}`,
          });
        }
      }
    }
    if (best) return best;
  }

  best = pickHigherResolution(best, extractSeverityFromOsvEntry(vuln.osv, `inline:${vuln.id}`));
  if (best || noLookup) {
    return best || { severity: "unknown", score: null, vector: null, source: noLookup ? "offline-unresolved" : "unresolved" };
  }

  const ghsaIds = allIds.filter((id) => /^GHSA-/i.test(id));
  const cveIds = allIds.filter((id) => /^CVE-/i.test(id));
  const lookupOrder = [...ghsaIds, ...cveIds, vuln.id];

  for (const id of lookupOrder) {
    const data = await fetchJSON(`https://api.osv.dev/v1/vulns/${encodeURIComponent(id)}`, { fetchImpl });
    const resolved = extractSeverityFromOsvEntry(data, `osv:${id}`);
    best = pickHigherResolution(best, resolved);
  }

  // 若 OSV 已给等级但缺数字分值（如仅 CVSS_V4 向量）或尚未定级，查 GitHub Advisory 补全/兜底
  const ghHeaders = githubToken ? { Authorization: `Bearer ${githubToken}` } : {};
  if (!best || best.score === null) {
    for (const ghsa of ghsaIds) {
      const adv = await fetchJSON(`https://api.github.com/advisories/${encodeURIComponent(ghsa)}`, {
        fetchImpl,
        headers: ghHeaders,
      });
      best = pickHigherResolution(best, extractSeverityFromGitHubAdvisory(adv, `github:${ghsa}`));
    }
  }
  if (!best) {
    for (const cve of cveIds) {
      const list = await fetchJSON(`https://api.github.com/advisories?cve_id=${encodeURIComponent(cve)}&per_page=5`, {
        fetchImpl,
        headers: ghHeaders,
      });
      if (Array.isArray(list)) {
        for (const adv of list) {
          best = pickHigherResolution(best, extractSeverityFromGitHubAdvisory(adv, `github:${cve}`));
        }
      }
    }
  }

  if (!best) {
    for (const cve of cveIds) {
      const nvd = await fetchJSON(`https://services.nvd.nist.gov/rest/json/cves/2.0?cveId=${encodeURIComponent(cve)}`, {
        fetchImpl,
      });
      best = pickHigherResolution(best, extractSeverityFromNvdResponse(nvd, `nvd:${cve}`));
    }
  }

  return best || { severity: "unknown", score: null, vector: null, source: "unresolved" };
}

/**
 * 核心分级裁决：
 *   - blocked:        高危/关键/未知且未豁免 → exit 1
 *   - expiredBlocked: 高危/关键/未知，虽在清单但已过期（today > expires）→ 自动失效回阻断 exit 1
 *   - exempted:       高危/关键/未知，清单内且未过期（today <= expires）→ 放行并标明剩余天数
 *   - warnings:       中危/低危 → 提示不阻断
 *   - recovered:      清单内未过期条目，但本轮扫描未再命中 → 提示收缩退役
 *   - expiredStale:   清单内已过期条目，且本轮扫描未命中 → 提示立即清理
 */
export function classifyVulnerabilities(enrichedActive, uncalled, allowlist, options = {}) {
  const today = options.today ?? new Date().toISOString().slice(0, 10);
  if (parseISODate(today) === null) {
    throw new Error(`invalid today date "${today}" (expected YYYY-MM-DD)`);
  }

  const blocked = [];
  const expiredBlocked = [];
  const exempted = [];
  const warnings = [];
  const activeIds = new Set();

  for (const vuln of enrichedActive) {
    activeIds.add(vuln.id);
    const sev = vuln.severity || "unknown";

    if (WARNING_SEVERITIES.has(sev)) {
      warnings.push(vuln);
      continue;
    }

    const entry = allowlist.entries[vuln.id];
    if (!entry) {
      blocked.push(vuln);
      continue;
    }

    const daysRemaining = daysBetween(today, entry.expires);
    if (daysRemaining < 0) {
      expiredBlocked.push({ ...vuln, exemption: entry, overdueDays: -daysRemaining });
    } else {
      exempted.push({ ...vuln, exemption: entry, daysRemaining });
    }
  }

  const recovered = [];
  const expiredStale = [];
  for (const id of Object.keys(allowlist.entries).sort(compareLex)) {
    if (activeIds.has(id)) continue;
    const entry = allowlist.entries[id];
    const daysRemaining = daysBetween(today, entry.expires);
    if (daysRemaining < 0) {
      expiredStale.push({ id, entry, overdueDays: -daysRemaining });
    } else {
      recovered.push({ id, entry, daysRemaining });
    }
  }

  return {
    today,
    blocked,
    expiredBlocked,
    exempted,
    warnings,
    uncalled,
    recovered,
    expiredStale,
    shouldBlock: blocked.length > 0 || expiredBlocked.length > 0,
  };
}

function formatVulnLine(v) {
  const mod = v.version ? `${v.module}@${v.version}` : v.module || "(unknown-module)";
  const fixed = v.fixedVersion ? ` fixed=${v.fixedVersion}` : " fixed=(none)";
  const scorePart = v.score !== null && v.score !== undefined ? ` cvss=${v.score}` : "";
  const aliases = v.aliases?.length ? ` aliases=[${v.aliases.join(",")}]` : "";
  return `${v.id} [${v.severity.toUpperCase()}${scorePart}, via=${v.severitySource}] ${mod}${fixed}${aliases} — ${v.summary}`;
}

export function formatReport(result, parsed) {
  const out = [];
  const err = [];
  const meta = parsed?.config
    ? `go=${parsed.config.go_version || "?"} scanner=${parsed.config.scanner_name || "govulncheck"}@${parsed.config.scanner_version || "?"} scan_level=${parsed.config.scan_level || "symbol"} today=${result.today}`
    : `today=${result.today}`;
  out.push(`check-govulncheck: ${meta}`);

  for (const v of result.warnings) {
    out.push(`  WARN (non-blocking)  ${formatVulnLine(v)}`);
  }
  for (const v of result.exempted) {
    out.push(
      `  EXEMPTED (expires=${v.exemption.expires}, ${v.daysRemaining}d left)  ${formatVulnLine(v)} | reason=${v.exemption.reason}`,
    );
  }
  for (const item of result.recovered) {
    out.push(
      `  RECOVERED (shrink candidate)  ${item.id} registered=${item.entry.registered} expires=${item.entry.expires} source=${item.entry.source}`,
    );
  }
  for (const item of result.expiredStale) {
    out.push(
      `  EXPIRED_STALE (shrink overdue ${item.overdueDays}d)  ${item.id} expires=${item.entry.expires} source=${item.entry.source}`,
    );
  }
  if (result.uncalled.length > 0) {
    out.push(`  (informational: ${result.uncalled.length} uncalled package/module-level finding(s) outside scan_level)`);
  }

  for (const v of result.blocked) {
    err.push(`  BLOCKED  ${formatVulnLine(v)}`);
  }
  for (const v of result.expiredBlocked) {
    err.push(
      `  EXPIRED_EXEMPTION (BLOCKING, overdue ${v.overdueDays}d since ${v.exemption.expires})  ${formatVulnLine(v)}`,
    );
  }

  out.push(
    `  summary: blocked=${result.blocked.length} expired_blocked=${result.expiredBlocked.length} exempted=${result.exempted.length} warnings=${result.warnings.length} uncalled=${result.uncalled.length} recovered=${result.recovered.length}`,
  );
  if (result.recovered.length > 0 || result.expiredStale.length > 0) {
    const shrinkIds = [...result.recovered.map((r) => r.id), ...result.expiredStale.map((r) => r.id)].join(" ");
    out.push(`  shrink hint: node scripts/check-govulncheck.mjs shrink ${shrinkIds} --task=<tl> --note="..."`);
  }
  if (result.shouldBlock) {
    err.push(
      "  fail: blocking vulnerability finding(s) present (high/critical/unknown or expired exemption) — upgrade affected dependency/Go toolchain or register a time-bounded exemption in scripts/govulncheck-allowlist.json",
    );
  }

  return { stdout: `${out.join("\n")}\n`, stderr: err.length ? `${err.join("\n")}\n` : "" };
}

function parseCliArgs(argv) {
  const args = {
    cmd: "check",
    fromFile: null,
    allowlist: DEFAULT_ALLOWLIST,
    today: null,
    severityMap: null,
    noLookup: false,
    json: false,
    validate: false,
    failOnExpired: false,
    selfTest: false,
    task: null,
    note: null,
    date: null,
    dryRun: false,
    positional: [],
  };

  let i = 0;
  if (argv[0] === "shrink") {
    args.cmd = "shrink";
    i = 1;
  }

  for (; i < argv.length; i += 1) {
    const a = argv[i];
    if (a === "--from-file") args.fromFile = argv[++i] ?? null;
    else if (a === "--allowlist") args.allowlist = argv[++i] ?? null;
    else if (a === "--today") args.today = argv[++i] ?? null;
    else if (a === "--severity-map") args.severityMap = argv[++i] ?? null;
    else if (a === "--no-lookup") args.noLookup = true;
    else if (a === "--json") args.json = true;
    else if (a === "--validate") args.validate = true;
    else if (a === "--fail-on-expired") args.failOnExpired = true;
    else if (a === "--self-test") args.selfTest = true;
    else if (a === "--task") args.task = argv[++i] ?? null;
    else if (a === "--note") args.note = argv[++i] ?? null;
    else if (a === "--date") args.date = argv[++i] ?? null;
    else if (a === "--dry-run") args.dryRun = true;
    else if (!a.startsWith("--") && args.cmd === "shrink") args.positional.push(a);
    else {
      throw new Error(`unknown argument: ${a}`);
    }
  }
  return args;
}

async function main(argv) {
  let args;
  try {
    args = parseCliArgs(argv);
  } catch (err) {
    process.stderr.write(`check-govulncheck: ${err.message}\n`);
    process.exitCode = EXIT_USAGE;
    return;
  }

  if (args.selfTest) {
    const res = spawnSync(process.execPath, ["--test", join(HERE, "check-govulncheck.test.mjs")], {
      stdio: "inherit",
    });
    process.exitCode = res.status ?? EXIT_BLOCKED;
    return;
  }

  if (!args.allowlist) {
    process.stderr.write("check-govulncheck: missing value for --allowlist\n");
    process.exitCode = EXIT_USAGE;
    return;
  }

  let allowlist;
  try {
    allowlist = loadAllowlist(args.allowlist);
  } catch (err) {
    process.stderr.write(`check-govulncheck: ${err.message}\n`);
    process.exitCode = EXIT_USAGE;
    return;
  }

  if (args.cmd === "shrink") {
    try {
      const shrunk = applyShrink(allowlist.data, args.positional, {
        task: args.task || "tl1945",
        note: args.note || undefined,
        date: args.date || undefined,
      });
      const formatted = formatAllowlistJSON(shrunk.nextData);
      if (args.dryRun) {
        process.stdout.write(
          `check-govulncheck: [dry-run] would shrink ${shrunk.removed.length} entry(ies) (${shrunk.previousCount} -> ${shrunk.remainingCount}): ${shrunk.removed.join(", ")}\n`,
        );
        return;
      }
      writeFileSync(allowlist.path, formatted, "utf8");
      process.stdout.write(
        `check-govulncheck: shrunk ${shrunk.removed.length} entry(ies) (${shrunk.previousCount} -> ${shrunk.remainingCount}) in ${allowlist.path}\n`,
      );
    } catch (err) {
      process.stderr.write(`check-govulncheck: ${err.message}\n`);
      process.exitCode = EXIT_USAGE;
    }
    return;
  }

  let validation;
  try {
    validation = validateAllowlist(allowlist, {
      today: args.today || undefined,
      failOnExpired: args.failOnExpired,
    });
  } catch (err) {
    process.stderr.write(`check-govulncheck: ${err.message}\n`);
    process.exitCode = EXIT_USAGE;
    return;
  }

  if (!validation.ok) {
    for (const issue of validation.issues) {
      process.stderr.write(`  INVALID_ALLOWLIST  ${issue.id ?? "(allowlist)"}: ${issue.reason}\n`);
    }
    process.stderr.write(`check-govulncheck: allowlist validation failed (${validation.issues.length} issue(s))\n`);
    process.exitCode = EXIT_BLOCKED;
    return;
  }

  if (args.validate) {
    const expiredNote = validation.expired.length ? `, expired=${validation.expired.length}` : "";
    process.stdout.write(
      `check-govulncheck: allowlist valid (${validation.count} entries${expiredNote}, today=${validation.today})\n`,
    );
    return;
  }

  if (!args.fromFile) {
    process.stderr.write("check-govulncheck: missing required --from-file <govulncheck.json>\n");
    process.exitCode = EXIT_USAGE;
    return;
  }

  let severityMap = null;
  if (args.severityMap) {
    try {
      severityMap = JSON.parse(readFileSync(resolve(args.severityMap), "utf8"));
    } catch (err) {
      process.stderr.write(`check-govulncheck: invalid --severity-map: ${err.message}\n`);
      process.exitCode = EXIT_USAGE;
      return;
    }
  }

  let rawText;
  try {
    rawText = readFileSync(resolve(args.fromFile), "utf8");
  } catch (err) {
    process.stderr.write(`check-govulncheck: cannot read --from-file: ${err.message}\n`);
    process.exitCode = EXIT_USAGE;
    return;
  }

  let parsed;
  try {
    parsed = parseGovulncheckJSON(rawText);
  } catch (err) {
    process.stderr.write(`check-govulncheck: ${err.message}\n`);
    process.exitCode = EXIT_USAGE;
    return;
  }

  const { active, uncalled } = aggregateFindings(parsed);
  const enrichedActive = [];
  for (const vuln of active) {
    const resolved = await resolveVulnerabilitySeverity(vuln, {
      severityMap,
      noLookup: args.noLookup,
    });
    enrichedActive.push({
      ...vuln,
      severity: resolved.severity,
      score: resolved.score,
      vector: resolved.vector,
      severitySource: resolved.source,
    });
  }

  const result = classifyVulnerabilities(enrichedActive, uncalled, allowlist, {
    today: args.today || undefined,
  });

  if (args.json) {
    process.stdout.write(
      `${JSON.stringify(
        {
          today: result.today,
          shouldBlock: result.shouldBlock,
          blocked: result.blocked.map((v) => ({ id: v.id, severity: v.severity, score: v.score, module: v.module, fixedVersion: v.fixedVersion })),
          expiredBlocked: result.expiredBlocked.map((v) => ({ id: v.id, severity: v.severity, expires: v.exemption.expires, overdueDays: v.overdueDays })),
          exempted: result.exempted.map((v) => ({ id: v.id, severity: v.severity, expires: v.exemption.expires, daysRemaining: v.daysRemaining })),
          warnings: result.warnings.map((v) => ({ id: v.id, severity: v.severity, score: v.score, module: v.module, fixedVersion: v.fixedVersion })),
          uncalled: result.uncalled.map((v) => ({ id: v.id, levels: v.levels })),
          recovered: result.recovered.map((r) => r.id),
          expiredStale: result.expiredStale.map((r) => r.id),
        },
        null,
        2,
      )}\n`,
    );
  } else {
    const report = formatReport(result, parsed);
    process.stdout.write(report.stdout);
    if (report.stderr) process.stderr.write(report.stderr);
  }

  if (result.shouldBlock) {
    process.exitCode = EXIT_BLOCKED;
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  await main(process.argv.slice(2));
}
