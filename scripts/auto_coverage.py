# -*- coding: utf-8 -*-
"""auto_coverage —— tl2683 自动验证覆盖率自动生产（纯读 TL 库，不写库）。

`--pack <包号>` 一条命令产出该包逐件判定形态 + 覆盖率的机器可读 JSON。
判定形态分类口径对齐 tl2669 清单（docs/reasonix/report/任务实施报告/
tl2669-自动验证判定率清单-20270102.md §一）：
    auto ：机器直接出 pass/fail——claims 构建点核验、单测面、门禁脚本、
           verify-* 判读脚本、实验台架计数面；
    semi ：半自动——证据自动产出但判读靠人工（CDP print DOM 人工判读、
           adb/真机实测人工看、HTTP 探针读数人工判、对照实验报告人工对账）；
    none ：未登记验证证据（证据文本为空，或只有排期/观察起算类登记）。

分类实现=启发式（证据文本关键词，来源字段=commit_ref + leftover），支持
--override <json> 人工覆写表（键=tl 号，覆写优先于启发式）。数字必须可复算：
输出每件的分类依据（命中规则名 + 命中字段 + 依据文本截断）。

输出契约：
    stdout：机器可读 JSON（{tool, pack, items[], summary{total,auto,semi,none,
            coverage_rate, ...}}）；--out 时 stdout 改打 SUMMARY 人读行；
    stderr：逐件人读行 [auto|semi|none] tl<num> <命中规则> ← <字段>；
    退出码：0 = 正常产出；2 = 用法错/坏库/空包/坏覆写表（stderr 给可解释原因）。

红线：本脚本对 TL 库只读（SQLite `mode=ro` URI 打开），无任何写库路径。
库路径默认 <工作区根>/.reasonix/tasklist/tasklist.db（工作区根=本仓根上两级），
可用 --db 或环境变量 TL_DB 覆盖。

用法：
    python scripts/auto_coverage.py --pack 174
    python scripts/auto_coverage.py --pack 174 --override override.json --out report.json
    python scripts/auto_coverage.py --nums tl2485 tl2498 tl2515
    python scripts/auto_coverage.py --selftest
"""

from __future__ import annotations

import argparse
import json
import os
import re
import sqlite3
import sys
from datetime import datetime
from pathlib import Path

# GBK 控制台打印崩溃坑（判据 13，沿 verify_assert 惯例）：中文输出一律 utf-8 + replace。
if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    sys.stderr.reconfigure(encoding="utf-8", errors="replace")

EXIT_OK = 0
EXIT_USAGE = 2

TOOL = "auto_coverage"
EVIDENCE_MAX = 300  # 逐件依据文本截断长度，防超长 commit_ref 冲爆报告

# ── 启发式规则表 ─────────────────────────────────────────────────────────────
# 命中即归类；auto 表先于 semi 表（同一件同时命中两面时按最高自动化程度归类，
# 口径对齐 tl2669「机器直接出 pass/fail ≈15 件」的机器面优先计数）。
# 每条规则注明判定面出处，供逐件可解释。

AUTO_RULES = [
    # verify-* 判读脚本（tl2669 §二：断言化判读，脚本直接出 pass/fail）
    ("verify-judge-script",
     r"verify[-_](assert|claims[-_]buildpoint|log[-_]grep|http[-_]probe|ui[-_]dump|pkg_ui)\b"),
    # claims 构建点逐支核验（tl2669 §一：改造后全自动面）
    ("claims-buildpoint", r"claims[_ ]?check|claims 核验|构建点核验|逐支核验"),
    # 实验台架样本计数（tl2649 样板：42/42 全自动判定口径）
    ("experiment-lab-count", r"实验台架|\d+\s*/\s*\d+\s*全?自动判定"),
    # 单测/门禁/静态检查面（tl2669 §一：文档门禁/单测面=全自动）
    ("go-test", r"go (test|vet)\b"),
    ("node-test", r"node --test"),
    ("repo-gate", r"repolint|check-docs-links|tl\.py doctor"),
    # 单测断言面（定向绿/计数绿/单测断言，如「PlanUsageTest 4/4 绿」「定向 10/0」）
    ("unit-assert", r"单测断言|单测全绿|单元测试[^\n。]{0,12}绿|测试断言|行为级断言|断言齐"),
    ("directed-count", r"定向\s*\d+\s*/\s*\d+"),
    ("count-green", r"\d+\s*/\s*\d+\s*(绿|pass|通过|全过)"),
    # 全量测试计数面（rerun-tasks 799/0/0/0、全量 580/0/0/0、smoke 套件 42/42 failures=[]）
    ("rerun-suite-count",
     r"rerun-tasks\s+\d+\s*/\s*\d+|全量\s+\d+\s*/\s*\d+|套件\s*\d+\s*/\s*\d+\s*全过|failures=\[\]"),
    # 破坏即红（写回归测试并验证其先红后绿，机器判定面；本仓验证判据固有用语）
    ("destruct-red", r"破坏即红"),
]

SEMI_RULES = [
    # CDP 采点 print DOM 人工判读（tl2669 §一：装机面 CDP 采点判读=半自动）
    ("cdp-probe", r"\bcdp\b"),
    # adb/uiautomator 真机 dump 人工看
    ("adb-uiautomator", r"uiautomator|\badb\b|gc_ui_dump"),
    # 装机面/真机实测人工看（复验观察=观察面登记，人工判读）
    ("install-manual", r"装机面|装机复验|复验观察|装机验证|真机|走查|实测"),
    # HTTP 探针读数人工判状态码（-> 200 / 409 / 503 / 探针）
    ("http-probe-read", r"-> ?\d{3}|409|503|HTTP 探针|探针|curl"),
    # 对照实验/评估报告：机器采点（N 样本 fail=0）但结论人工对账
    # （tl2669 §三.6：性能对照保持人工口径，不建议全自动判）
    ("report-manual",
     r"\d+ 样本|fail=0|对照实验|评估报告|核实通过|核实|对账|人工判读|DOM 读数|调研报告|行号链"),
    # 场景正反例人工构造与判定
    ("scenario-manual", r"正例|反例|场景过|人工构造"),
]

# 候/待验证登记（验证计划而非已执行证据；扫描位置见 classify 内注释）
PENDING_RULES = [
    ("pending-verification",
     r"候装机验证|待装机验证|候装机复验|候复验|待复验|待验证|候验证|候装机走查"),
]

VALID_VERDICTS = ("auto", "semi", "none")


class CoverageError(Exception):
    """用法/数据错误：main 捕获后转 stderr 可解释消息 + 退出码 2。"""


# ── 库访问（纯读） ───────────────────────────────────────────────────────────

def default_db() -> Path:
    """库路径：--db / TL_DB 优先；否则从本脚本所在仓根逐级向上找第一个
    .reasonix/tasklist/tasklist.db（工作区根；worktree 与主线仓深度不同，逐级探测通用）。"""
    env = os.environ.get("TL_DB", "")
    if env:
        return Path(env)
    repo_root = Path(__file__).resolve().parents[1]   # RX 仓根（主线或任一 worktree）
    for base in (repo_root, *repo_root.parents):
        cand = base / ".reasonix" / "tasklist" / "tasklist.db"
        if cand.is_file():
            return cand
    return repo_root / ".reasonix" / "tasklist" / "tasklist.db"  # 兜底：报错时消息里带此路径


def connect_ro(db_path: Path) -> sqlite3.Connection:
    """只读打开 TL 库；不存在/不可读抛 CoverageError（坏库可解释报错）。"""
    if not db_path.is_file():
        raise CoverageError(f"TL 库不存在：{db_path}（可用 --db 指定路径）")
    try:
        conn = sqlite3.connect(f"file:{db_path.as_posix()}?mode=ro", uri=True)
        conn.execute("SELECT 1 FROM tasks LIMIT 1")
        return conn
    except sqlite3.Error as exc:
        raise CoverageError(f"TL 库不可读（{db_path}）：{exc}") from exc


def fetch_tasks(conn: sqlite3.Connection, pack: int | None,
                nums: list[int] | None) -> list[dict]:
    """按包号或逐件号取任务（num/title/status/commit_ref/leftover/target_pack）。"""
    cur = conn.cursor()
    if pack is not None:
        cur.execute(
            "SELECT num, title, status, commit_ref, leftover, target_pack "
            "FROM tasks WHERE target_pack=? ORDER BY num", (pack,))
    else:
        marks = ",".join("?" * len(nums))
        cur.execute(
            "SELECT num, title, status, commit_ref, leftover, target_pack "
            f"FROM tasks WHERE num IN ({marks}) ORDER BY num", tuple(nums))
    cols = ["num", "title", "status", "commit_ref", "leftover", "target_pack"]
    return [dict(zip(cols, row)) for row in cur.fetchall()]


# ── 分类 ─────────────────────────────────────────────────────────────────────

def _hit(rules: list[tuple[str, str]], text: str) -> tuple[str, str] | None:
    """返回 (规则名, 命中子串)；无命中返回 None。"""
    for name, pattern in rules:
        m = re.search(pattern, text, re.IGNORECASE)
        if m:
            return name, m.group(0)
    return None


def classify(commit_ref: str, leftover: str) -> dict:
    """启发式逐件分类。返回 {verdict, source, evidence_field, evidence_hit}。"""
    fields = [("commit_ref", (commit_ref or "").strip()),
              ("leftover", (leftover or "").strip())]
    joined = "\n".join(t for _, t in fields if t)
    if not joined:
        return {"verdict": "none", "source": "heuristic",
                "evidence_field": None, "evidence_hit": "证据文本为空（commit_ref/leftover 均空）"}
    # auto 面（最高自动化程度优先，与候/待验证登记共现时 auto 仍优先）
    for field, text in fields:
        hit = _hit(AUTO_RULES, text)
        if hit:
            return {"verdict": "auto", "source": "heuristic",
                    "evidence_field": field, "evidence_hit": f"{hit[0]}:{hit[1]}"}
    # 候/待验证登记：只登记了验证计划、无已执行验证读数 → 如实 none。
    # 位置在 auto 之后 semi 之前：「候/待」前缀比裸「装机验证」特异，
    # 先于 semi 挡住「候装机验证」这类计划登记误入 semi。
    pending = _hit(PENDING_RULES, joined)
    if pending:
        return {"verdict": "none", "source": "heuristic", "evidence_field": None,
                "evidence_hit": f"{pending[0]}:{pending[1]}（候/待验证登记，无已执行验证读数）"}
    for field, text in fields:
        hit = _hit(SEMI_RULES, text)
        if hit:
            return {"verdict": "semi", "source": "heuristic",
                    "evidence_field": field, "evidence_hit": f"{hit[0]}:{hit[1]}"}
    return {"verdict": "none", "source": "heuristic",
            "evidence_field": None,
            "evidence_hit": "无 auto/semi 关键词命中（排期/观察登记或非验证文本）"}


def parse_override(path: Path | None) -> dict[int, dict]:
    """读人工覆写表。格式：{\"2485\": \"none\" | {\"verdict\": ..., \"reason\": ...}}。
    键支持 tl2485 / 2485 两种写法；值非法即 CoverageError（坏表可解释报错）。"""
    if path is None:
        return {}
    if not path.is_file():
        raise CoverageError(f"覆写表不存在：{path}")
    try:
        raw = json.loads(path.read_text(encoding="utf-8-sig"))
    except (OSError, ValueError) as exc:
        raise CoverageError(f"覆写表不可读/非 JSON（{path}）：{exc}") from exc
    if not isinstance(raw, dict):
        raise CoverageError(f"覆写表须为 JSON 对象（键=tl 号），实际 {type(raw).__name__}")
    table: dict[int, dict] = {}
    for key, val in raw.items():
        m = re.fullmatch(r"(?i)(?:tl)?(\d+)", str(key).strip())
        if not m:
            raise CoverageError(f"覆写表键非法：{key!r}（应为 tl 号，如 \"2485\"/\"tl2485\"）")
        num = int(m.group(1))
        if isinstance(val, str):
            entry = {"verdict": val, "reason": ""}
        elif isinstance(val, dict):
            entry = {"verdict": val.get("verdict", ""), "reason": str(val.get("reason", ""))}
        else:
            raise CoverageError(f"覆写表 tl{num} 值非法：{val!r}（应为形态串或 {{verdict, reason}}）")
        if entry["verdict"] not in VALID_VERDICTS:
            raise CoverageError(
                f"覆写表 tl{num} verdict 非法：{entry['verdict']!r}（允许 {'/'.join(VALID_VERDICTS)}）")
        table[num] = entry
    return table


def evaluate(tasks: list[dict], overrides: dict[int, dict]) -> list[dict]:
    """逐件判定：覆写优先于启发式。输出 items 列表（JSON 契约）。"""
    items = []
    for t in tasks:
        res = classify(t["commit_ref"], t["leftover"])
        row = {
            "num": t["num"],
            "title": (t["title"] or "").strip(),
            "status": t["status"],
            "target_pack": t["target_pack"],
            "verdict": res["verdict"],
            "source": res["source"],
            "evidence_field": res["evidence_field"],
            "evidence_hit": res["evidence_hit"],
            "override_reason": None,
            "evidence_text": _clip((t["commit_ref"] or "") + "\n" + (t["leftover"] or "")),
        }
        ov = overrides.get(t["num"])
        if ov:
            row["verdict"] = ov["verdict"]
            row["source"] = "override"
            row["override_reason"] = ov["reason"] or "(未附理由)"
        items.append(row)
    return items


def summarize(items: list[dict], pack: int | None, nums: list[int] | None) -> dict:
    """汇总：total/auto/semi/none + 覆盖率（机器可判定 auto/总件数）。"""
    counts = {v: sum(1 for r in items if r["verdict"] == v) for v in VALID_VERDICTS}
    total = len(items)
    summary = {
        "total": total,
        "auto": counts["auto"],
        "semi": counts["semi"],
        "none": counts["none"],
        "coverage_definition": "覆盖率 = auto（机器可判定件数）/ total",
        "coverage_rate": round(counts["auto"] / total, 4) if total else None,
        "coverage_pct": f"{counts['auto']}/{total}={counts['auto'] / total * 100:.1f}%" if total else "n/a（0 件）",
        "evidence_rate": round((counts["auto"] + counts["semi"]) / total, 4) if total else None,
        "evidence_pct": (f"{counts['auto'] + counts['semi']}/{total}="
                         f"{(counts['auto'] + counts['semi']) / total * 100:.1f}%") if total else "n/a（0 件）",
    }
    return summary


def _clip(text: str, limit: int = EVIDENCE_MAX) -> str:
    text = (text or "").strip()
    return text if len(text) <= limit else text[:limit] + f"…(截断,共{len(text)}字符)"


def parse_nums(values: list[str] | None) -> list[int]:
    """解析 --nums：接受 tl2485 / 2485 / 逗号分隔混写。"""
    nums: list[int] = []
    for chunk in values or []:
        for piece in re.split(r"[,，\s]+", chunk.strip()):
            if not piece:
                continue
            m = re.fullmatch(r"(?i)(?:tl)?(\d+)", piece)
            if not m:
                raise CoverageError(f"--nums 项非法：{piece!r}（应为 tl 号，如 tl2485/2485）")
            nums.append(int(m.group(1)))
    if len(set(nums)) != len(nums):
        raise CoverageError("--nums 含重复件号")
    return nums


# ── CLI ──────────────────────────────────────────────────────────────────────

def build_parser() -> argparse.ArgumentParser:
    ap = argparse.ArgumentParser(
        prog="auto_coverage",
        description="tl2683 自动验证覆盖率自动生产：--pack/--nums 产出逐件判定形态+覆盖率 JSON（纯读 TL 库）")
    ap.add_argument("--pack", type=int, help="按包号取任务（tasks.target_pack）")
    ap.add_argument("--nums", nargs="+", metavar="TL号",
                    help="按件号清单取任务（如 tl2485 2498 或 tl2485,tl2498）")
    ap.add_argument("--override", metavar="JSON路径",
                    help="人工覆写表（键=tl 号，值=形态或 {verdict, reason}），覆写优先于启发式")
    ap.add_argument("--db", metavar="DB路径", help="TL 库路径（默认工作区根 .reasonix/tasklist/tasklist.db）")
    ap.add_argument("--out", metavar="JSON路径", help="结果 JSON 落盘路径（可选；缺省打 stdout）")
    ap.add_argument("--quiet", action="store_true", help="不向 stderr 打逐件人读行")
    return ap


def run(args: argparse.Namespace) -> int:
    if bool(args.pack is None) == bool(args.nums is None):
        raise CoverageError("须且只须指定 --pack <包号> 或 --nums <件号清单> 其一")
    nums = parse_nums(args.nums) if args.nums else None
    if nums is not None and not nums:
        raise CoverageError("--nums 解析后为空清单")
    overrides = parse_override(Path(args.override) if args.override else None)

    db_path = Path(args.db) if args.db else default_db()
    conn = connect_ro(db_path)
    try:
        tasks = fetch_tasks(conn, args.pack, nums)
    finally:
        conn.close()

    if not tasks:
        target = f"包 {args.pack}" if args.pack is not None else f"件号清单 {nums}"
        raise CoverageError(
            f"{target} 在 TL 库（{db_path}）中无任务：核对 target_pack/件号是否正确（空包不产报告）")

    items = evaluate(tasks, overrides)
    summary = summarize(items, args.pack, nums)
    report = {
        "tool": TOOL,
        "generated_at": datetime.now().strftime("%Y-%m-%d %H:%M:%S"),
        "db": str(db_path),
        "pack": args.pack,
        "nums": nums,
        "items": items,
        "summary": summary,
    }
    payload = json.dumps(report, ensure_ascii=False, indent=1)

    if not args.quiet:
        for r in items:
            mark = r["evidence_hit"] if r["source"] == "heuristic" else f"覆写←{r['override_reason']}"
            field = r["evidence_field"] or "-"
            print(f"[{r['verdict']}] tl{r['num']} {mark} ← {field}", file=sys.stderr)

    if args.out:
        out = Path(args.out)
        out.parent.mkdir(parents=True, exist_ok=True)
        out.write_text(payload, encoding="utf-8")
        print(f"SUMMARY pack={args.pack} nums={len(nums) if nums else '-'} "
              f"total={summary['total']} auto={summary['auto']} semi={summary['semi']} "
              f"none={summary['none']} coverage={summary['coverage_pct']}")
        print(f"JSON {out}")
    else:
        print(payload)
    return EXIT_OK


# ── 自测：python scripts/auto_coverage.py --selftest ────────────────────────

def _make_tmp_db(root: Path) -> Path:
    """自测 fixture：临时 TL 库（边界件 4 + 空证据件 1）。"""
    db = root / "tasklist.db"
    conn = sqlite3.connect(str(db))
    conn.execute(
        "CREATE TABLE tasks (num INTEGER PRIMARY KEY, title TEXT, status TEXT, "
        "commit_ref TEXT, leftover TEXT, target_pack INTEGER)")
    rows = [
        (3001, "单测绿件", "done", "交付 f00d：PlanUsageTest 4/4 绿+repolint clean", "", 901),
        (3002, "CDP 采点件", "watching", "装机面验证通过（CDP 0756，tmp/scripts/cdp_x_probe.py）"
         "：发送按钮 bbox 30x30", "", 901),
        (3003, "HTTP 探针件", "watching", "POST /inbox -> 200 in 41ms（修复前 409）", "", 901),
        (3004, "排期登记件", "watching", "包901装机分流 起算20270109", "", 901),
        (3005, "空证据件", "done", "", "", 901),
        (3006, "跨包件", "done", "go test 全绿", "", 902),
    ]
    conn.executemany("INSERT INTO tasks VALUES (?,?,?,?,?,?)", rows)
    conn.commit()
    conn.close()
    return db


def _selftest() -> int:
    import tempfile
    cases = 0

    # 1) 分类边界：auto 面
    r = classify("交付 f00d：PlanUsageTest 4/4 绿+repolint clean", "")
    assert r["verdict"] == "auto" and r["evidence_field"] == "commit_ref", r
    cases += 1
    r = classify("", "TL2683 定向 25/25 绿+新增家族单测全绿")
    assert r["verdict"] == "auto" and r["evidence_field"] == "leftover", r
    cases += 1
    r = classify("代码面单测断言已含六态 bbox 一致", "")
    assert r["verdict"] == "auto", r
    cases += 1
    r = classify("claims 核验 45/45 构建点通过", "")
    assert r["verdict"] == "auto", r
    cases += 1
    r = classify("实验台架 42/42 全自动判定", "")
    assert r["verdict"] == "auto", r
    cases += 1
    r = classify("模拟器台架重放三路径：smoke 套件 42/42 全过 failures=[]", "")
    assert r["verdict"] == "auto", r  # tl2649 形态：套件计数全过
    cases += 1
    r = classify("合一后全量 rerun-tasks 799/0/0/0；验收清单十钉全绿", "")
    assert r["verdict"] == "auto", r  # tl2650/2651 形态：rerun-tasks 全量计数
    cases += 1
    # 日期/非计数不误判 auto：「3s/6s」「起算20270109」非计数绿
    r = classify("CatalogRetryPolicy(3s/6s) 报告对账", "")
    assert r["verdict"] == "semi", r  # 「对账」落 semi，未落 auto
    cases += 1

    # 2) 分类边界：semi 面
    r = classify("装机面复验通过：POST /inbox -> 200 in 41ms（修复前 409）", "")
    assert r["verdict"] == "semi", r
    cases += 1
    r = classify("四场景过三（strict 反例×2/lenient 反例/lenient 正例 v4）", "")
    assert r["verdict"] == "semi", r
    cases += 1
    r = classify("280 样本 fail=0 与 note 结论一致", "")
    assert r["verdict"] == "semi", r  # 对照实验口径=人工对账，fail=0 不入 auto
    cases += 1
    r = classify("uiautomator dump XML 人工看", "")
    assert r["verdict"] == "semi", r
    cases += 1

    # 3) 分类边界：none 面（排期登记/空证据/无关键词）
    r = classify("包901装机分流 起算20270109", "")
    assert r["verdict"] == "none", r  # 「装机分流」非「装机验证/装机面」
    cases += 1
    r = classify("", "")
    assert r["verdict"] == "none" and "为空" in r["evidence_hit"], r
    cases += 1
    r = classify("候装机验证：空会话发首条", "")
    assert r["verdict"] == "none", r  # 候验证无读数
    cases += 1

    # 4) auto 优先于 semi（同件两面按最高自动化程度）
    r = classify("compileStandardDebugKotlin 过+PlanUsageTest 4/4 绿；装机真机走查留协调线复验面", "")
    assert r["verdict"] == "auto", r
    cases += 1
    # auto 与候/待复验登记共现 → auto 优先（tl2498 形态：定向绿+真机表现候装机复验）
    r = classify("合流树 repolint clean+定向绿；真机表现候装机复验", "")
    assert r["verdict"] == "auto", r
    cases += 1
    # 候/待验证登记先于 semi 裸词（tl2658 形态：候装机验证 无已执行读数）
    r = classify("随 GC release 包装机；候装机验证：空会话发首条", "")
    assert r["verdict"] == "none" and "pending" in r["evidence_hit"], r
    cases += 1

    # 5) 覆写优先 + 坏表可解释报错
    with tempfile.TemporaryDirectory() as td:
        root = Path(td)
        db = _make_tmp_db(root)
        ov_path = root / "ov.json"
        ov_path.write_text(json.dumps({
            "3001": {"verdict": "none", "reason": "人工复核：单测面不算装机验证证据"},
            "tl3002": "auto",
        }, ensure_ascii=False), encoding="utf-8")
        overrides = parse_override(ov_path)
        assert overrides[3001]["verdict"] == "none" and overrides[3002]["verdict"] == "auto"
        cases += 1

        conn = connect_ro(db)
        tasks = fetch_tasks(conn, 901, None)
        conn.close()
        assert len(tasks) == 5, len(tasks)
        items = evaluate(tasks, overrides)
        by_num = {r["num"]: r for r in items}
        # 覆写优先：3001 启发式 auto → 覆写 none；3002 启发式 semi → 覆写 auto
        assert by_num[3001]["verdict"] == "none" and by_num[3001]["source"] == "override"
        assert by_num[3001]["override_reason"].startswith("人工复核")
        assert by_num[3002]["verdict"] == "auto" and by_num[3002]["source"] == "override"
        # 未覆写件走启发式
        assert by_num[3003]["verdict"] == "semi" and by_num[3003]["source"] == "heuristic"
        assert by_num[3004]["verdict"] == "none" and by_num[3004]["source"] == "heuristic"
        assert by_num[3005]["verdict"] == "none"
        cases += 1

        summary = summarize(items, 901, None)
        assert summary["total"] == 5 and summary["auto"] == 1 and summary["semi"] == 1
        assert summary["none"] == 3 and summary["coverage_rate"] == 0.2
        assert summary["coverage_pct"] == "1/5=20.0%"
        cases += 1

        # 坏覆写表三种：缺文件 / 非法形态值 / 非 JSON
        (root / "ov2.json").write_text('{"3001": "broken"}', encoding="utf-8")
        (root / "ov3.json").write_text("not json{", encoding="utf-8")
        for bad, frag in ((root / "nope.json", "不存在"),
                          (root / "ov2.json", "verdict 非法"),
                          (root / "ov3.json", "JSON")):
            try:
                parse_override(bad)
                raise AssertionError(f"应报错：{bad}")
            except CoverageError as exc:
                assert frag in str(exc), (frag, str(exc))
        cases += 3

        # 6) 空包与坏库可解释报错（空包=fetch 空列表，run 层转「无任务」ERROR）
        conn = connect_ro(db)
        try:
            assert fetch_tasks(conn, 999, None) == []
        finally:
            conn.close()
        cases += 1
        try:
            connect_ro(root / "missing.db")
            raise AssertionError("坏库应抛 CoverageError")
        except CoverageError as exc:
            assert "不存在" in str(exc)
        cases += 1
        conn2 = connect_ro(db)
        try:
            assert fetch_tasks(conn2, None, [424242]) == []  # 未命中号返回空列表，run 层转「无任务」报错
        finally:
            conn2.close()
        cases += 1

        # 7) --nums 解析：混写与非法项
        assert parse_nums(["tl2485", "2498", "tl2515,2599"]) == [2485, 2498, 2515, 2599]
        cases += 1
        try:
            parse_nums(["abc"])
            raise AssertionError("非法项应报错")
        except CoverageError as exc:
            assert "非法" in str(exc)
        cases += 1

    print(f"SELFTEST OK {cases} cases", flush=True)
    return EXIT_OK


def main(argv: list[str] | None = None) -> int:
    if argv is not None and argv == ["--selftest"]:
        return _selftest()
    ap = build_parser()
    args = ap.parse_args(argv)
    try:
        return run(args)
    except CoverageError as exc:
        print(f"ERROR {exc}", file=sys.stderr)
        return EXIT_USAGE


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
