# -*- coding: utf-8 -*-
"""verify-http-probe —— HTTP 探针判读断言化（tl2669）。

把「curl/HTTP 探测端点 → 人工看状态码和响应体 → 手写结论」收敛为
「采点落证据 JSON → 脚本内断言 → pass/fail 清单 + 退出码」。采点与判读
分离：采点（--probe）须在有端点/凭据的环境由装机验证者触发；判读
（--evidence）离线可跑、可重复，本件双测全部走判读面。

用法：
    判读：python scripts/verify-http-probe.py --evidence <采点记录.json> \
              --rules <断言清单.json> [--json <清单输出.json>]
    采点：python scripts/verify-http-probe.py --probe --base <http://host:port> \
              --spec <采点清单.json> --out <采点记录.json>
    自测：python scripts/verify-http-probe.py --selftest        # 桩传输层，无网络

采点记录（evidence）JSON：
    {"records": [{"path": "/tabs/tab_x/inbox", "method": "GET", "status": 200,
                  "body": "...", "latency_ms": 2.1, "ts": "2027-01-02T12:00:00"}]}
断言清单（rules）JSON：
    {"title": "包173 C1 租约就绪后投递可用（期望值来源：包173-GC173v2真机复验 §二）",
     "rules": [{"case": "inbox 投递 200", "path_pattern": "/tabs/[^/]+/inbox",
                "method": "GET", "expect_status": [200], "body_contains": "ok",
                "latency_max_ms": 800, "primary": true}]}
    path：精确匹配；path_pattern：正则（二选一）。primary=true 的规则必须有
    命中采点，缺采点即 FAIL。

退出码：0 = 全部 pass；1 = 有 fail（含采点前置不成立）；2 = 用法错。

判读陷阱防呆（判据源：包173-验证经验教训与判据-20270102.md / GC173v2 复验 §二）：
    ① 旁路不作数——网关「POST /tabs/open -> 200」只证明开标签成功，不证明
       inbox 投递可用（复验实测：open 200 后 inbox 连续 13 次 503）。旁路
       路径采点只留档，primary 规则必须由主路径采点满足；
    ② 主路径钉死——清单里的 primary 规则若在证据里无任何命中采点，FAIL 并
       注明「采点只走了旁路」；
    ③ 状态码断言显式列出期望集，禁止「非 5xx 即过」式宽判。
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import time
import urllib.request
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from verify_assert import Check, EXIT_USAGE, load_json  # noqa: E402


# ── 采点（传输层可注入，自测用桩） ──────────────────────────────────────────

def fetch_one(base: str, record_spec: dict, timeout: float = 10.0) -> dict:
    """执行一次 HTTP 请求并落采点记录。record_spec: {path, method?, body?}。"""
    path = str(record_spec.get("path", "/"))
    method = str(record_spec.get("method", "GET")).upper()
    body = record_spec.get("body")
    url = base.rstrip("/") + path
    req = urllib.request.Request(url, method=method,
                                 data=None if body is None else str(body).encode("utf-8"))
    start = time.monotonic()
    status, text = 0, ""
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            status = resp.status
            text = resp.read(65536).decode("utf-8", "replace")
    except urllib.error.HTTPError as exc:  # 4xx/5xx 也要留证
        status = exc.code
        text = exc.read(65536).decode("utf-8", "replace")
    latency_ms = round((time.monotonic() - start) * 1000, 2)
    return {"path": path, "method": method, "status": status, "body": text,
            "latency_ms": latency_ms, "ts": time.strftime("%Y-%m-%dT%H:%M:%S")}


def run_probe(base: str, spec_doc: dict, opener=fetch_one) -> dict:
    records = [opener(base, spec) for spec in spec_doc.get("probe", [])]
    return {"records": records, "base": base,
            "ts": time.strftime("%Y-%m-%dT%H:%M:%S")}


# ── 判读 ────────────────────────────────────────────────────────────────────

def rule_matches(rec: dict, rule: dict) -> bool:
    if "path_pattern" in rule:
        if not re.search(str(rule["path_pattern"]), str(rec.get("path", ""))):
            return False
    elif "path" in rule:
        if rec.get("path") != rule["path"]:
            return False
    else:
        return False
    want_method = str(rule.get("method", "")).upper()
    if want_method and str(rec.get("method", "")).upper() != want_method:
        return False
    return True


def judge(evidence: dict, rules_doc: dict) -> Check:
    ck = Check(tool="verify-http-probe", title=str(rules_doc.get("title", "")))
    records = evidence.get("records")
    if not isinstance(records, list) or not records:
        ck.precondition("evidence-nonempty",
                        f"采点记录为空或缺失 records：无证据不作数（{type(records).__name__}）")
        return ck

    bypass_paths = [str(p) for p in rules_doc.get("bypass_paths", [])]
    bypass_hits = [r for r in records
                   if any(r.get("path") == p for p in bypass_paths)]
    primary_rules = [r for r in rules_doc.get("rules", []) if r.get("primary")]

    for rule in rules_doc.get("rules", []):
        case = str(rule.get("case", "<unnamed>"))
        matched = [r for r in records if rule_matches(r, rule)]
        if not matched:
            if rule.get("primary") and bypass_hits:
                ck.precondition(case,
                                "主路径无采点但存在旁路采点（"
                                + ",".join(sorted({str(r.get('path')) for r in bypass_hits}))
                                + "）：旁路不作数，须钉主路径采点（判据 §一.1/C1 证据链）")
            else:
                ck.precondition(case, "无命中采点记录：采点缺面，判据不作数")
            continue
        want_status = rule.get("expect_status", [])
        want_status = [int(s) for s in want_status]
        body_contains = rule.get("body_contains")
        latency_max = rule.get("latency_max_ms")
        for i, rec in enumerate(matched):
            sub = f"{case}[{i}]" if len(matched) > 1 else case
            ev = (f"{rec.get('method')} {rec.get('path')} status={rec.get('status')} "
                  f"latency={rec.get('latency_ms')}ms")
            if want_status:
                ck.record(sub + ":status", want_status, rec.get("status"),
                          int(rec.get("status", 0)) in want_status, ev)
            if body_contains is not None:
                ck.contains(sub + ":body", haystack=str(rec.get("body", "")),
                            needle=str(body_contains), evidence=ev)
            if latency_max is not None:
                latency = rec.get("latency_ms")
                ok = isinstance(latency, (int, float)) and latency <= float(latency_max)
                ck.record(sub + ":latency", f"≤{latency_max}ms", f"{latency}ms", ok, ev)
    return ck


def _selftest() -> int:
    """桩传输层自测 + 判读面正反双测（离线，无网络无端口）。"""
    ck_all = Check(tool="http-probe-selftest", title="自测")

    # 采点面：桩 opener（不发真实请求）。
    def stub_opener(base: str, spec: dict) -> dict:
        return {"path": spec.get("path", "/"), "method": spec.get("method", "GET"),
                "status": 200, "body": "ok", "latency_ms": 1.0,
                "ts": "stub"}
    ev = run_probe("http://stub:1", {"probe": [{"path": "/x"}, {"path": "/y", "method": "POST"}]},
                   opener=stub_opener)
    ck_all.eq("selftest-probe-records", actual=len(ev["records"]), expected=2)
    ck_all.contains("selftest-probe-method", haystack=json.dumps(ev["records"]),
                    needle="POST")

    # 判读面正测：主路径+旁路并存，判据全过。
    good_ev = {"records": [
        {"path": "/tabs/open", "method": "POST", "status": 200, "body": "", "latency_ms": 324},
        {"path": "/tabs/tab_92961f/inbox", "method": "GET", "status": 200,
         "body": "messages ok", "latency_ms": 12.5},
    ]}
    good = judge(good_ev, {
        "title": "正测：主路径投递可用",
        "bypass_paths": ["/tabs/open"],
        "rules": [{"case": "inbox-200", "path_pattern": r"/tabs/[^/]+/inbox",
                   "method": "GET", "expect_status": [200], "body_contains": "messages",
                   "latency_max_ms": 800, "primary": True}],
    })
    ck_all.eq("selftest-judge-good", actual=good.finalize(), expected=0)

    # 反测 A（防呆①②）：只有旁路采点，主路径规则必 FAIL。
    bypass_only = {"records": [
        {"path": "/tabs/open", "method": "POST", "status": 200, "body": "", "latency_ms": 5},
    ]}
    ck_bypass = judge(bypass_only, {
        "title": "反测A：旁路不作数",
        "bypass_paths": ["/tabs/open"],
        "rules": [{"case": "inbox-200", "path_pattern": r"/tabs/[^/]+/inbox",
                   "method": "GET", "expect_status": [200], "primary": True}],
    })
    ck_all.eq("selftest-bypass-trap", actual=ck_bypass.finalize(), expected=1)
    ck_all.contains("selftest-bypass-note", haystack=ck_bypass.results[0]["evidence"],
                    needle="旁路")

    # 反测 B：主路径有采点但状态越期望（503 模拟租约未就绪）。
    lease_not_ready = {"records": [
        {"path": "/tabs/tab_x/inbox", "method": "GET", "status": 503,
         "body": "target desktop controller is unavailable", "latency_ms": 2},
    ]}
    ck_503 = judge(lease_not_ready, {
        "title": "反测B：503 越期望",
        "rules": [{"case": "inbox-200", "path_pattern": r"/tabs/[^/]+/inbox",
                   "method": "GET", "expect_status": [200], "primary": True}],
    })
    ck_all.eq("selftest-status-violated", actual=ck_503.finalize(), expected=1)
    ck_all.eq("selftest-empty-evidence", actual=judge({}, {"rules": []}).finalize(),
              expected=1)
    print(f"SELFTEST OK {len(ck_all.results)} cases", flush=True)
    return ck_all.finalize()


def main() -> int:
    ap = argparse.ArgumentParser(description="HTTP 探针判读断言化（tl2669）")
    ap.add_argument("--evidence", help="采点记录 JSON（判读模式）")
    ap.add_argument("--rules", help="断言清单 JSON（判读模式）")
    ap.add_argument("--probe", action="store_true", help="采点模式（须有端点的环境跑）")
    ap.add_argument("--base", help="采点 base URL，如 http://127.0.0.1:18789")
    ap.add_argument("--spec", help="采点清单 JSON（采点模式）")
    ap.add_argument("--out", help="采点记录输出路径（采点模式）")
    ap.add_argument("--json", dest="json_out", help="pass/fail 清单 JSON 输出路径")
    ap.add_argument("--selftest", action="store_true", help="桩传输层自测（无网络）")
    args = ap.parse_args()

    if args.selftest:
        return _selftest()
    if args.probe:
        if not (args.base and args.spec and args.out):
            ap.print_help(sys.stderr)
            return EXIT_USAGE
        try:
            spec_doc = load_json(args.spec)
        except (OSError, ValueError) as exc:
            print(f"采点清单读取失败 {args.spec}: {exc}", file=sys.stderr)
            return EXIT_USAGE
        result = run_probe(args.base, spec_doc)
        Path(args.out).parent.mkdir(parents=True, exist_ok=True)
        Path(args.out).write_text(json.dumps(result, ensure_ascii=False, indent=1),
                                  encoding="utf-8")
        print(f"PROBE {len(result['records'])} records -> {args.out}", flush=True)
        return 0
    if not (args.evidence and args.rules):
        ap.print_help(sys.stderr)
        return EXIT_USAGE
    try:
        evidence = load_json(args.evidence)
        rules_doc = load_json(args.rules)
    except (OSError, ValueError) as exc:
        print(f"证据/规则读取失败: {exc}", file=sys.stderr)
        return EXIT_USAGE
    return judge(evidence if isinstance(evidence, dict) else {},
                 rules_doc if isinstance(rules_doc, dict) else {}
                 ).finalize(json_out=args.json_out)


if __name__ == "__main__":
    sys.exit(main())
