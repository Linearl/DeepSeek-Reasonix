// check-govulncheck 单测与端到端 CLI 验收（node --test scripts/check-govulncheck.test.mjs）。
// 覆盖验收矩阵（每项均含破坏即红对偶用例）：
//   1. 高危/关键（HIGH/CRITICAL）漏洞存在 → CI 阻断（exit 1）
//   2. 例外清单内漏洞在有效期内（含到期当日）→ 放行（exit 0）；到期次日（today > expires）→ 自动失效回阻断（exit 1）
//   3. 中/低危（MEDIUM/MODERATE/LOW）→ 仅提示不阻断（exit 0）；升级为 HIGH 立即转红
//   4. 无法定级（UNKNOWN）→ fail-closed 阻断（exit 1），不静默降级
//   5. 仅包/模块级未调用命中（scan_level=symbol）→ 仅提示不阻断；提升为 symbol 级调用即阻断
//   6. 例外清单 schema 防腐校验（缺 reason/expires/source、非法日期 2026-02-30、expires < registered、超 90 天上限、乱序、count 错配）+ shrink 收缩通道
//   7. 损坏/空 govulncheck JSON 流 fail-closed（exit 2）
//   8. FIRST CVSS v3.1 向量定级 + 多源查询（OSV / GitHub Advisory / NVD）取最高严重度
//   9. 仓内 scripts/govulncheck-allowlist.json 结构与防腐自检

import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import {
  DEFAULT_ALLOWLIST,
  EXIT_BLOCKED,
  EXIT_OK,
  EXIT_USAGE,
  aggregateFindings,
  applyShrink,
  classifyVulnerabilities,
  extractSeverityFromOsvEntry,
  loadAllowlist,
  parseGovulncheckJSON,
  parseISODate,
  resolveVulnerabilitySeverity,
  scoreCvssV3Vector,
  validateAllowlist,
} from "./check-govulncheck.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));
const CLI_PATH = join(HERE, "check-govulncheck.mjs");

function buildGovulncheckStream({ scanLevel = "symbol", osvs = [], findings = [] } = {}) {
  const msgs = [
    {
      config: {
        protocol_version: "v1.0.0",
        scanner_name: "govulncheck",
        scanner_version: "v1.10.0",
        db: "https://vuln.go.dev",
        go_version: "go1.26.11",
        scan_level: scanLevel,
        scan_mode: "source",
      },
    },
    ...osvs.map((osv) => ({ osv })),
    ...findings.map((finding) => ({ finding })),
  ];
  // 还原真实 govulncheck -json 的多行缩进拼接 JSON 格式
  return `${msgs.map((m) => JSON.stringify(m, null, 2)).join("\n")}\n`;
}

function writeTempAllowlist(entries = {}, metaExtra = {}) {
  const dir = mkdtempSync(join(tmpdir(), "govuln-allow-"));
  const path = join(dir, "allowlist.json");
  const sortedEntries = {};
  for (const k of Object.keys(entries).sort()) sortedEntries[k] = entries[k];
  const payload = {
    _meta: {
      note: "test allowlist",
      generated: "2026-12-02",
      task: "tl1945",
      policy: { max_exemption_days: 90 },
      count: Object.keys(sortedEntries).length,
      history: [],
      ...metaExtra,
    },
    entries: sortedEntries,
  };
  writeFileSync(path, `${JSON.stringify(payload, null, 2)}\n`, "utf8");
  return { dir, path };
}

function runCli(args) {
  return spawnSync(process.execPath, [CLI_PATH, ...args], { encoding: "utf8" });
}

// ---------------------------------------------------------------------------
// 1. 验收①：高危/关键漏洞存在 → 阻断生效（破坏即红）
// ---------------------------------------------------------------------------

test("验收①（CLI 端到端）：未豁免 HIGH / CRITICAL 符号级漏洞触发阻断（exit 1）", () => {
  const { dir, path: allowPath } = writeTempAllowlist({});
  const streamFile = join(dir, "high.json");
  writeFileSync(
    streamFile,
    buildGovulncheckStream({
      osvs: [
        {
          id: "GO-2026-9001",
          aliases: ["CVE-2026-99001", "GHSA-aaaa-bbbb-cccc"],
          summary: "Remote code execution in example/vuln",
          severity: [{ type: "CVSS_V3", score: "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H" }],
        },
        {
          id: "GO-2026-9002",
          aliases: ["CVE-2026-99002"],
          summary: "Privilege escalation in example/auth",
          database_specific: { severity: "HIGH" },
        },
      ],
      findings: [
        {
          osv: "GO-2026-9001",
          fixed_version: "v1.2.3",
          trace: [{ module: "example.com/vuln", version: "v1.2.0", package: "example.com/vuln", function: "Exec" }],
        },
        {
          osv: "GO-2026-9002",
          fixed_version: "v2.0.1",
          trace: [{ module: "example.com/auth", version: "v2.0.0", package: "example.com/auth", function: "Check" }],
        },
      ],
    }),
    "utf8",
  );

  const res = runCli(["--from-file", streamFile, "--allowlist", allowPath, "--today", "2026-12-02", "--no-lookup"]);
  assert.equal(res.status, EXIT_BLOCKED, `stdout=${res.stdout}\nstderr=${res.stderr}`);
  assert.match(res.stderr, /BLOCKED\s+GO-2026-9001 \[CRITICAL/);
  assert.match(res.stderr, /BLOCKED\s+GO-2026-9002 \[HIGH/);
  assert.match(res.stdout, /blocked=2 expired_blocked=0 exempted=0/);
});

// ---------------------------------------------------------------------------
// 2. 验收②：例外清单内漏洞 → 放行，且到期后自动失效回阻断（破坏即红）
// ---------------------------------------------------------------------------

test("验收②（CLI 端到端）：例外清单内高危漏洞在有效期内放行（含到期当日），到期次日自动回阻断", () => {
  const { dir, path: allowPath } = writeTempAllowlist({
    "GO-2026-9100": {
      reason: "等待上游 Go 1.26.12 补丁发布；本仓仅在受控本地环回调用",
      registered: "2026-12-01",
      expires: "2026-12-15",
      source: "tl1945",
      severity: "high",
      module: "stdlib",
    },
  });
  const streamFile = join(dir, "exempt.json");
  writeFileSync(
    streamFile,
    buildGovulncheckStream({
      osvs: [
        {
          id: "GO-2026-9100",
          aliases: ["CVE-2026-99100"],
          summary: "High severity stdlib issue",
          severity: [{ type: "CVSS_V3", score: "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:N/A:N" }],
        },
      ],
      findings: [
        {
          osv: "GO-2026-9100",
          fixed_version: "v1.26.12",
          trace: [{ module: "stdlib", version: "v1.26.11", package: "net/http", function: "Serve" }],
        },
      ],
    }),
    "utf8",
  );

  // 到期前：放行（exit 0）
  const before = runCli(["--from-file", streamFile, "--allowlist", allowPath, "--today", "2026-12-10", "--no-lookup"]);
  assert.equal(before.status, EXIT_OK, `stderr=${before.stderr}`);
  assert.match(before.stdout, /EXEMPTED \(expires=2026-12-15, 5d left\)\s+GO-2026-9100/);

  // 到期当日（含边界）：仍放行（0d left）
  const onDay = runCli(["--from-file", streamFile, "--allowlist", allowPath, "--today", "2026-12-15", "--no-lookup"]);
  assert.equal(onDay.status, EXIT_OK, `stderr=${onDay.stderr}`);
  assert.match(onDay.stdout, /EXEMPTED \(expires=2026-12-15, 0d left\)\s+GO-2026-9100/);

  // 破坏即红：到期次日（today > expires）→ 自动失效回阻断（exit 1）
  const expired = runCli(["--from-file", streamFile, "--allowlist", allowPath, "--today", "2026-12-16", "--no-lookup"]);
  assert.equal(expired.status, EXIT_BLOCKED, `stdout=${expired.stdout}\nstderr=${expired.stderr}`);
  assert.match(expired.stderr, /EXPIRED_EXEMPTION \(BLOCKING, overdue 1d since 2026-12-15\)\s+GO-2026-9100/);
  assert.match(expired.stdout, /blocked=0 expired_blocked=1 exempted=0/);
});

// ---------------------------------------------------------------------------
// 3. 验收③：中/低危 → 提示不阻断（破坏即红：升级为高危立即阻断）
// ---------------------------------------------------------------------------

test("验收③（CLI 端到端）：MEDIUM / LOW 漏洞提示不阻断（exit 0）；对偶升级 HIGH 即红（exit 1）", () => {
  const { dir, path: allowPath } = writeTempAllowlist({});
  const streamFile = join(dir, "lowmed.json");
  writeFileSync(
    streamFile,
    buildGovulncheckStream({
      osvs: [
        {
          id: "GO-2026-6278",
          aliases: ["GHSA-w67g-5rqw-f597"],
          summary: "Gorilla WebSocket Uses Cryptographically Weak PRNG",
          database_specific: { severity: "MODERATE" },
        },
        {
          id: "GO-2026-9200",
          aliases: ["CVE-2026-99200"],
          summary: "Minor info disclosure",
          severity: [{ type: "CVSS_V3", score: "CVSS:3.1/AV:L/AC:H/PR:H/UI:R/S:U/C:L/I:N/A:N" }],
        },
      ],
      findings: [
        {
          osv: "GO-2026-6278",
          fixed_version: "v1.5.4-0.20240701034025-d67f41855da4",
          trace: [{ module: "github.com/gorilla/websocket", version: "v1.5.3", package: "github.com/gorilla/websocket", function: "DialContext" }],
        },
        {
          osv: "GO-2026-9200",
          fixed_version: "v0.2.0",
          trace: [{ module: "example.com/minor", version: "v0.1.0", package: "example.com/minor", function: "Read" }],
        },
      ],
    }),
    "utf8",
  );

  const okRes = runCli(["--from-file", streamFile, "--allowlist", allowPath, "--today", "2026-12-02", "--no-lookup"]);
  assert.equal(okRes.status, EXIT_OK, `stderr=${okRes.stderr}`);
  assert.match(okRes.stdout, /WARN \(non-blocking\)\s+GO-2026-6278 \[MEDIUM/);
  assert.match(okRes.stdout, /WARN \(non-blocking\)\s+GO-2026-9200 \[LOW/);
  assert.match(okRes.stdout, /blocked=0 expired_blocked=0 exempted=0 warnings=2/);
  assert.equal(okRes.stderr, "");

  // 对偶（破坏即红）：同一漏洞通过 severity-map 升格为 HIGH → 立即阻断
  const sevMapPath = join(dir, "sev-high.json");
  writeFileSync(sevMapPath, JSON.stringify({ "GO-2026-6278": "high" }), "utf8");
  const redRes = runCli([
    "--from-file",
    streamFile,
    "--allowlist",
    allowPath,
    "--severity-map",
    sevMapPath,
    "--today",
    "2026-12-02",
    "--no-lookup",
  ]);
  assert.equal(redRes.status, EXIT_BLOCKED);
  assert.match(redRes.stderr, /BLOCKED\s+GO-2026-6278 \[HIGH/);
});

// ---------------------------------------------------------------------------
// 4. fail-closed 边界：未知严重度默认阻断；未调用包/模块级不阻断
// ---------------------------------------------------------------------------

test("fail-closed：无法解析严重度的可调用漏洞（UNKNOWN）默认阻断，不静默放行", () => {
  const { dir, path: allowPath } = writeTempAllowlist({});
  const streamFile = join(dir, "unknown.json");
  writeFileSync(
    streamFile,
    buildGovulncheckStream({
      osvs: [{ id: "GO-2026-9300", aliases: ["CVE-2026-99300"], summary: "Unscored advisory" }],
      findings: [
        {
          osv: "GO-2026-9300",
          fixed_version: "v1.0.1",
          trace: [{ module: "example.com/unscored", version: "v1.0.0", package: "example.com/unscored", function: "Run" }],
        },
      ],
    }),
    "utf8",
  );

  const res = runCli(["--from-file", streamFile, "--allowlist", allowPath, "--today", "2026-12-02", "--no-lookup"]);
  assert.equal(res.status, EXIT_BLOCKED);
  assert.match(res.stderr, /BLOCKED\s+GO-2026-9300 \[UNKNOWN/);
});

test("scan_level=symbol 下仅 package/module 级未调用命中不阻断；提升为 symbol 调用即阻断", () => {
  const uncalledParsed = parseGovulncheckJSON(
    buildGovulncheckStream({
      scanLevel: "symbol",
      osvs: [{ id: "GO-2026-9400", summary: "Uncalled stdlib vuln", database_specific: { severity: "CRITICAL" } }],
      findings: [
        { osv: "GO-2026-9400", fixed_version: "v1.26.12", trace: [{ module: "stdlib", version: "v1.26.11" }] },
        { osv: "GO-2026-9400", fixed_version: "v1.26.12", trace: [{ module: "stdlib", version: "v1.26.11", package: "os" }] },
      ],
    }),
  );
  const agg = aggregateFindings(uncalledParsed);
  assert.equal(agg.active.length, 0);
  assert.equal(agg.uncalled.length, 1);

  const { path: allowPath } = writeTempAllowlist({});
  const allowlist = loadAllowlist(allowPath);
  const verdict = classifyVulnerabilities([], agg.uncalled, allowlist, { today: "2026-12-02" });
  assert.equal(verdict.shouldBlock, false);

  // 对偶：增加 symbol 级 trace → 进入 active 并阻断
  const calledParsed = parseGovulncheckJSON(
    buildGovulncheckStream({
      scanLevel: "symbol",
      osvs: [{ id: "GO-2026-9400", summary: "Called stdlib vuln", database_specific: { severity: "CRITICAL" } }],
      findings: [
        {
          osv: "GO-2026-9400",
          fixed_version: "v1.26.12",
          trace: [{ module: "stdlib", version: "v1.26.11", package: "os", function: "OpenRoot" }],
        },
      ],
    }),
  );
  const aggCalled = aggregateFindings(calledParsed);
  assert.equal(aggCalled.active.length, 1);
  const enriched = aggCalled.active.map((v) => ({
    ...v,
    ...extractSeverityFromOsvEntry(v.osv),
    severitySource: "inline",
  }));
  const verdictCalled = classifyVulnerabilities(enriched, [], allowlist, { today: "2026-12-02" });
  assert.equal(verdictCalled.shouldBlock, true);
  assert.equal(verdictCalled.blocked.length, 1);
});

// ---------------------------------------------------------------------------
// 5. 例外清单防腐校验 + shrink 收缩通道（参考 runtime-test-baseline 判例）
// ---------------------------------------------------------------------------

test("例外清单 fail-closed：缺 expires / 缺 reason / 伪造日期 / 超 90 天上限 / 非法 ID 全部拒绝", () => {
  const dir = mkdtempSync(join(tmpdir(), "govuln-bad-allow-"));
  const writeRaw = (name, obj) => {
    const p = join(dir, name);
    writeFileSync(p, JSON.stringify(obj), "utf8");
    return p;
  };
  const baseMeta = { count: 1, policy: { max_exemption_days: 90 }, history: [] };

  // 缺 expires（防永久豁免）
  assert.throws(
    () =>
      loadAllowlist(
        writeRaw("no-expires.json", {
          _meta: baseMeta,
          entries: { "GO-2026-9501": { reason: "r", registered: "2026-12-01", source: "tl1945" } },
        }),
      ),
    /missing valid YYYY-MM-DD "expires"/,
  );

  // 缺 reason（防无理由豁免）
  assert.throws(
    () =>
      loadAllowlist(
        writeRaw("no-reason.json", {
          _meta: baseMeta,
          entries: { "GO-2026-9501": { reason: "   ", registered: "2026-12-01", expires: "2026-12-20", source: "tl1945" } },
        }),
      ),
    /missing non-empty "reason"/,
  );

  // 非法公历日期（2026-02-30）
  assert.equal(parseISODate("2026-02-30"), null);
  assert.throws(
    () =>
      loadAllowlist(
        writeRaw("bad-date.json", {
          _meta: baseMeta,
          entries: { "GO-2026-9501": { reason: "r", registered: "2026-02-01", expires: "2026-02-30", source: "tl1945" } },
        }),
      ),
    /missing valid YYYY-MM-DD "expires"/,
  );

  // 到期日早于登记日
  assert.throws(
    () =>
      loadAllowlist(
        writeRaw("backwards.json", {
          _meta: baseMeta,
          entries: { "GO-2026-9501": { reason: "r", registered: "2026-12-10", expires: "2026-12-05", source: "tl1945" } },
        }),
      ),
    /earlier than registered/,
  );

  // 超 90 天上限（防填 2099-12-31 绕过到期制）
  assert.throws(
    () =>
      loadAllowlist(
        writeRaw("too-long.json", {
          _meta: baseMeta,
          entries: { "GO-2026-9501": { reason: "r", registered: "2026-12-01", expires: "2099-12-31", source: "tl1945" } },
        }),
      ),
    /exceeds max_exemption_days/,
  );

  // 非 GO-* 键名
  assert.throws(
    () =>
      loadAllowlist(
        writeRaw("bad-id.json", {
          _meta: baseMeta,
          entries: { "*": { reason: "r", registered: "2026-12-01", expires: "2026-12-20", source: "tl1945" } },
        }),
      ),
    /invalid vuln ID/,
  );

  // validateAllowlist 拦 count 错配与 --fail-on-expired
  const wrongCount = loadAllowlist(
    writeRaw("wrong-count.json", {
      _meta: { count: 99, policy: { max_exemption_days: 90 }, history: [] },
      entries: { "GO-2026-9501": { reason: "r", registered: "2026-12-01", expires: "2026-12-10", source: "tl1945" } },
    }),
  );
  const val = validateAllowlist(wrongCount, { today: "2026-12-20", failOnExpired: true });
  assert.equal(val.ok, false);
  assert.equal(val.issues.length, 2);
});

test("shrink 收缩通道：已修复/到期条目提示 RECOVERED/EXPIRED_STALE，shrink 只减不增并记录 _meta.history", () => {
  const { path: allowPath } = writeTempAllowlist({
    "GO-2026-9601": {
      reason: "fixed upstream",
      registered: "2026-11-01",
      expires: "2026-12-20",
      source: "tl1945",
    },
    "GO-2026-9602": {
      reason: "old expired entry",
      registered: "2026-10-01",
      expires: "2026-11-15",
      source: "tl1945",
    },
  });

  const allow = loadAllowlist(allowPath);
  const verdict = classifyVulnerabilities([], [], allow, { today: "2026-12-02" });
  assert.equal(verdict.shouldBlock, false);
  assert.deepEqual(verdict.recovered.map((r) => r.id), ["GO-2026-9601"]);
  assert.deepEqual(verdict.expiredStale.map((r) => r.id), ["GO-2026-9602"]);

  // CLI shrink 收缩其中一条
  const shrinkRes = runCli([
    "shrink",
    "GO-2026-9602",
    "--allowlist",
    allowPath,
    "--task",
    "tl1945",
    "--date",
    "2026-12-02",
    "--note",
    "清理已过期条目",
  ]);
  assert.equal(shrinkRes.status, EXIT_OK, `stderr=${shrinkRes.stderr}`);
  const after = JSON.parse(readFileSync(allowPath, "utf8"));
  assert.equal(after._meta.count, 1);
  assert.deepEqual(Object.keys(after.entries), ["GO-2026-9601"]);
  assert.equal(after._meta.history.length, 1);
  assert.deepEqual(after._meta.history[0].ids, ["GO-2026-9602"]);

  // 破坏即红：shrink 不存在的 ID 必抛错
  assert.throws(() => applyShrink(after, ["GO-2026-9999"]), /cannot shrink unregistered/);
});

// ---------------------------------------------------------------------------
// 6. 解析器 fail-closed + CVSS v3.1 定级 + 多源在线查询 mock
// ---------------------------------------------------------------------------

test("parseGovulncheckJSON 对空输出 / 截断 JSON / 缺失 config 头均 fail-closed", () => {
  assert.throws(() => parseGovulncheckJSON(""), /empty/);
  assert.throws(() => parseGovulncheckJSON('{"config":{"protocol_version":"v1.0.0"}'), /truncated/);
  assert.throws(() => parseGovulncheckJSON('{"progress":{"message":"hi"}}'), /missing required config/);

  const dir = mkdtempSync(join(tmpdir(), "govuln-empty-"));
  const emptyFile = join(dir, "empty.json");
  writeFileSync(emptyFile, "", "utf8");
  const res = runCli(["--from-file", emptyFile, "--allowlist", DEFAULT_ALLOWLIST, "--no-lookup"]);
  assert.equal(res.status, EXIT_USAGE);
});

test("CVSS v3.1 向量计算与官方标准向量一致", () => {
  assert.deepEqual(scoreCvssV3Vector("CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"), { score: 9.8, severity: "critical" });
  assert.deepEqual(scoreCvssV3Vector("CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:N/A:N"), { score: 7.5, severity: "high" });
  assert.deepEqual(scoreCvssV3Vector("CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:N/I:N/A:L"), { score: 5.3, severity: "medium" });
  assert.deepEqual(scoreCvssV3Vector("CVSS:3.1/AV:L/AC:H/PR:H/UI:R/S:U/C:L/I:N/A:N"), { score: 1.8, severity: "low" });
  assert.equal(scoreCvssV3Vector("not-a-vector"), null);
});

test("resolveVulnerabilitySeverity：OSV → GitHub Advisory → NVD 级联查询，多源取最高严重度", async () => {
  const mockFetch = async (url) => {
    // tl1972 (CodeQL js/incomplete-url-substring-sanitization #345)：mock 路由
    // 从子串匹配改为 URL 解析后的 host + path + 参数精确匹配——子串命中允许
    // 「host 前后夹带任意内容」，精确路由对 host 相同但 path/参数不同的 URL
    // 不再误命中，也是查询认得的完整校验形状（同文件 496/499 行为同机制
    // 未被点名，一并改齐防重挂）。
    const u = new URL(url);
    if (u.hostname === "api.osv.dev" && u.pathname === "/v1/vulns/GHSA-low-only") {
      return { ok: true, json: async () => ({ database_specific: { severity: "LOW" } }) };
    }
    if (u.hostname === "api.osv.dev" && u.pathname === "/v1/vulns/CVE-2026-88888") {
      return {
        ok: true,
        json: async () => ({
          severity: [{ type: "CVSS_V3", score: "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:N/A:N" }],
        }),
      };
    }
    if (u.hostname === "services.nvd.nist.gov" && u.pathname === "/rest/json/cves/2.0" && u.searchParams.get("cveId") === "CVE-2026-77777") {
      return {
        ok: true,
        json: async () => ({
          vulnerabilities: [
            {
              cve: {
                metrics: {
                  cvssMetricV31: [{ cvssData: { baseScore: 9.1, baseSeverity: "CRITICAL", vectorString: "CVSS:3.1/..." } }],
                },
              },
            },
          ],
        }),
      };
    }
    return { ok: false, json: async () => ({}) };
  };

  // 多 alias 取最高：GHSA=LOW + CVE=HIGH(7.5) → 必须判 HIGH
  const multi = await resolveVulnerabilitySeverity(
    { id: "GO-2026-8001", aliases: ["GHSA-low-only", "CVE-2026-88888"], osv: { id: "GO-2026-8001" } },
    { fetchImpl: mockFetch },
  );
  assert.equal(multi.severity, "high");
  assert.equal(multi.score, 7.5);

  // OSV 与 GitHub 均无记录时，兜底命中 NVD → CRITICAL
  const nvdFallback = await resolveVulnerabilitySeverity(
    { id: "GO-2026-8002", aliases: ["CVE-2026-77777"], osv: { id: "GO-2026-8002" } },
    { fetchImpl: mockFetch },
  );
  assert.equal(nvdFallback.severity, "critical");
  assert.equal(nvdFallback.score, 9.1);
  assert.match(nvdFallback.source, /^nvd:/);

  // 全源均不可达 → unknown（将由 classifyVulnerabilities 触发 fail-closed 阻断）
  const failed = await resolveVulnerabilitySeverity(
    { id: "GO-2026-8003", aliases: ["CVE-2026-00000"], osv: { id: "GO-2026-8003" } },
    { fetchImpl: async () => { throw new Error("network down"); } },
  );
  assert.equal(failed.severity, "unknown");
});

// ---------------------------------------------------------------------------
// 7. 仓内权威清单自检（scripts/govulncheck-allowlist.json）
// ---------------------------------------------------------------------------

test("in-repo scripts/govulncheck-allowlist.json 结构合法、键有序、count 一致且无已过期滞留条目", () => {
  const allowlist = loadAllowlist(DEFAULT_ALLOWLIST);
  const check = validateAllowlist(allowlist, { failOnExpired: true });
  assert.equal(check.ok, true, check.issues.map((i) => `${i.id ?? "(root)"}: ${i.reason}`).join("\n"));
});
