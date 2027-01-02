# -*- coding: utf-8 -*-
"""verify_assert —— tl2669 共享验证断言工具库。

把验证脚本的「采点后人工判读」收敛为「采点 + 脚本内 assert + 机器可读结论」：
验证脚本采点后调用本库断言原语逐条判定，输出统一 pass/fail 清单，退出码即结论。

输出契约（tl2669 任务书做法 4，沿用 tl2649 实验台架 42/42 全自动判定口径）：
    每条判据一条记录：{case, expected, actual, pass, evidence}
    人读行：  [PASS] <case>  /  [FAIL] <case> | expected=... | actual=... | evidence=...
    机器读：  --json <路径> 落一份汇总 {tool, title, total, passed, failed, results}
    退出码：  0 = 全部 pass；1 = 有 fail（含采点前置不成立）；2 = 用法错

验证脚本接入方式（同目录 import，`python scripts/verify_xxx.py` 时 sys.path[0]
即 scripts/）：
    from verify_assert import Check, read_text_best_effort, load_json
    ck = Check(tool="verify-log-grep", title="包173 网关租约证据链")
    ck.eq("lease-count", actual=13, expected=13, evidence="desktop.log L120")
    ck.contains("no-panic", haystack=log_text, needle="panic", negate=True)
    sys.exit(ck.finalize(json_out=Path("report.json")))

判读陷阱防呆的接入约定：已知误判模式必须写成「采点前置条件」（precondition），
采点面无效时整批判 FAIL 并在 evidence 写明陷阱出处，绝不静默按采点值下结论。
本仓已固化的前置防呆（判据源：docs/reasonix/report/任务实施报告/
包173-验证经验教训与判据-20270102.md）：
    lazy 图片须先 scrollIntoView 再读 naturalWidth（mem-3517fd92）；
    折叠态（turn-collapse）不构建 React 子树，验工具行须先展开或改判据；
    网关旁路（/tabs/open 200）不作 inbox 投递可用的证据，须钉主路径；
    git merge-base 只查对象库（rev-parse --verify 钉对象），不依赖检出/HEAD。
"""

from __future__ import annotations

import json
import re
import sys
from pathlib import Path

# GBK 控制台打印崩溃坑（判据 13）：中文输出一律 utf-8 + replace。
if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    sys.stderr.reconfigure(encoding="utf-8", errors="replace")

EXIT_OK = 0
EXIT_FAIL = 1
EXIT_USAGE = 2

EVIDENCE_MAX = 200  # 单条 evidence 截断长度，防日志行冲爆报告


def _clip(value, limit: int = EVIDENCE_MAX) -> str:
    text = str(value)
    return text if len(text) <= limit else text[:limit] + f"…(截断,共{len(text)}字符)"


class Check:
    """断言收集器：逐条判定，finalize 统一出结论与退出码。"""

    def __init__(self, tool: str, title: str = "") -> None:
        self.tool = tool
        self.title = title
        self.results: list[dict] = []

    # ── 原语 ────────────────────────────────────────────────────────────
    def record(self, case: str, expected, actual, passed: bool, evidence: str = "") -> dict:
        row = {
            "case": case,
            "expected": expected,
            "actual": actual,
            "pass": bool(passed),
            "evidence": _clip(evidence),
        }
        self.results.append(row)
        mark = "PASS" if row["pass"] else "FAIL"
        if row["pass"]:
            print(f"[{mark}] {case}", flush=True)
        else:
            print(
                f"[{mark}] {case} | expected={row['expected']} | "
                f"actual={row['actual']} | evidence={row['evidence']}",
                flush=True,
            )
        return row

    def eq(self, case: str, actual, expected, evidence: str = "") -> dict:
        return self.record(case, expected, actual, actual == expected, evidence)

    def contains(self, case: str, haystack: str, needle: str, negate: bool = False,
                 evidence: str = "") -> dict:
        hit = needle in (haystack or "")
        passed = (not hit) if negate else hit
        return self.record(case, f"{'不' if negate else ''}包含 {needle!r}",
                           f"{'命中' if hit else '未命中'}", passed, evidence)

    def match(self, case: str, text: str, pattern: str, negate: bool = False,
              evidence: str = "", flags: int = 0) -> dict:
        hit = re.search(pattern, text or "", flags) is not None
        passed = (not hit) if negate else hit
        return self.record(case, f"{'不' if negate else ''}匹配 /{pattern}/",
                           f"{'命中' if hit else '未命中'}", passed, evidence)

    def true_(self, case: str, condition: bool, expected: str, actual: str,
              evidence: str = "") -> dict:
        return self.record(case, expected, actual, bool(condition), evidence)

    def precondition(self, case: str, detail: str) -> dict:
        """采点前置不成立：整判 FAIL，evidence 写明陷阱与出处（判读防呆入口）。"""
        return self.record(case, "采点面有效", "采点面无效", False, detail)

    def count_between(self, case: str, count: int, min_count: int = 1,
                      max_count: int | None = None, evidence: str = "") -> dict:
        ok = count >= min_count and (max_count is None or count <= max_count)
        expect = f"计数∈[{min_count}, {max_count if max_count is not None else '∞'}]"
        return self.record(case, expect, f"count={count}", ok, evidence)

    # ── 汇总与退出 ──────────────────────────────────────────────────────
    @property
    def failed(self) -> int:
        return sum(1 for r in self.results if not r["pass"])

    @property
    def passed(self) -> int:
        return len(self.results) - self.failed

    def summary(self) -> dict:
        return {
            "tool": self.tool,
            "title": self.title,
            "total": len(self.results),
            "passed": self.passed,
            "failed": self.failed,
            "results": self.results,
        }

    def finalize(self, json_out: str | Path | None = None) -> int:
        """打印 SUMMARY，可选落 JSON 清单，返回退出码（0 全过 / 1 有 fail）。"""
        s = self.summary()
        print(f"SUMMARY pass={s['passed']}/{s['total']}", flush=True)
        if json_out:
            out = Path(json_out)
            out.parent.mkdir(parents=True, exist_ok=True)
            out.write_text(json.dumps(s, ensure_ascii=False, indent=1), encoding="utf-8")
            print(f"JSON {out}", flush=True)
        return EXIT_OK if s["failed"] == 0 and s["total"] > 0 else EXIT_FAIL


# ── 采点文件读取原语 ────────────────────────────────────────────────────────

def read_text_best_effort(path: str | Path) -> str:
    """日志/证据文本统一按 utf-8 errors=replace 读（GBK 坑，判据 13）。"""
    return Path(path).read_text(encoding="utf-8", errors="replace")


def load_json(path: str | Path):
    """证据 JSON 读取；解析失败抛 ValueError（调用方转 precondition FAIL）。"""
    return json.loads(Path(path).read_text(encoding="utf-8-sig"))


# ── 库自身单测：python scripts/verify_assert.py --selftest ─────────────────

def _selftest() -> int:
    cases = 0

    # eq / contains / match / true_ / count_between 的判定与 evidence
    ck = Check(tool="selftest", title="原语行为")
    r = ck.eq("eq-pass", actual=3, expected=3, evidence="单元")
    assert r["pass"] and r["evidence"] == "单元"
    cases += 1
    r = ck.eq("eq-fail", actual="503", expected=200)
    assert not r["pass"] and r["actual"] == "503"
    cases += 1
    r = ck.contains("contains-hit", haystack="inbox 503 target unavailable", needle="503")
    assert r["pass"]
    cases += 1
    r = ck.contains("absent-pass", haystack="all good", needle="panic", negate=True)
    assert r["pass"]
    cases += 1
    r = ck.contains("absent-fail", haystack="panic: boom", needle="panic", negate=True)
    assert not r["pass"]
    cases += 1
    r = ck.match("match-hit", text="rc=0 at 17:40", pattern=r"rc=(\d+)")
    assert r["pass"]
    cases += 1
    r = ck.match("match-negate", text="rc=1 late", pattern=r"rc=0", negate=True)
    assert r["pass"]
    cases += 1
    r = ck.match("match-i-flag", text="SESSION LEASE ACQUIRED", pattern="lease acquired", flags=re.I)
    assert r["pass"]
    cases += 1
    r = ck.true_("true-pass", True, "展开态", "展开态", evidence="fold header")
    assert r["pass"]
    cases += 1
    r = ck.count_between("count-pass", count=2, min_count=1, max_count=2)
    assert r["pass"]
    cases += 1
    r = ck.count_between("count-over", count=3, min_count=1, max_count=2)
    assert not r["pass"]
    cases += 1
    r = ck.count_between("count-zero", count=0, min_count=1)
    assert not r["pass"]
    cases += 1
    r = ck.precondition("pre-fail", "lazy 图片未 scrollIntoView，读数无效（mem-3517fd92）")
    assert not r["pass"] and "scrollIntoView" in r["evidence"]
    cases += 1

    # 汇总与退出码语义
    assert ck.failed == 5 and ck.passed == 8
    s = ck.summary()
    assert s["total"] == 13 and s["failed"] == 5
    cases += 1
    assert ck.finalize() == EXIT_FAIL
    cases += 1

    ck2 = Check(tool="selftest", title="全过")
    ck2.eq("only", actual=1, expected=1)
    assert ck2.finalize() == EXIT_OK
    cases += 1

    # evidence 截断
    ck3 = Check(tool="selftest", title="截断")
    r = ck3.contains("big", haystack="x" * 500, needle="x")
    assert len(r["evidence"]) <= EVIDENCE_MAX + 30
    cases += 1

    # JSON 落盘与读回
    import tempfile
    with tempfile.TemporaryDirectory() as td:
        out = Path(td) / "rep.json"
        ck4 = Check(tool="selftest", title="json")
        ck4.eq("a", actual=1, expected=2)
        assert ck4.finalize(json_out=out) == EXIT_FAIL
        back = load_json(out)
        assert back["failed"] == 1 and back["results"][0]["case"] == "a"
        cases += 1

        # read_text_best_effort 对坏字节容错（GBK 坑）
        bad = Path(td) / "bad.log"
        bad.write_bytes(b"\xff\xfe ok \xb4\xed\n")
        text = read_text_best_effort(bad)
        assert "ok" in text
        cases += 1

    print(f"SELFTEST OK {cases} cases", flush=True)
    return EXIT_OK


if __name__ == "__main__":
    if len(sys.argv) == 2 and sys.argv[1] == "--selftest":
        sys.exit(_selftest())
    print("用法：python scripts/verify_assert.py --selftest", file=sys.stderr)
    sys.exit(EXIT_USAGE)
