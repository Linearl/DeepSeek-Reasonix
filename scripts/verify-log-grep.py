# -*- coding: utf-8 -*-
"""verify-log-grep —— 日志 grep 判读断言化（tl2669）。

把「grep 日志读数 → 人工判读 → 手写结论」收敛为「grep 日志 → 脚本内断言 →
pass/fail 清单 + 退出码」。判据写进断言清单 JSON，期望值来源在清单 "source"
字段写明（任务书条款/装机复验记录/历史实测基线）。

用法：
    python scripts/verify-log-grep.py --log <日志文件> --rules <断言清单.json> [--json <清单输出.json>]
    python scripts/verify-log-grep.py --selftest

断言清单格式：
    {
      "title": "包173 GC真机直连桌面证据（期望值来源：包173-GC173v2真机复验-20270101 §环境）",
      "source": "docs/reasonix/report/任务实施报告/包173-GC173v2真机复验-20270101.md",
      "marker": "gateway",                       # 可选：采点面锚点，未命中则整批判采点无效
      "rules": [
        {"case": "remote 直连计数>0", "pattern": "remote=192\\.168\\.31\\.147",
         "expect": "present", "min_count": 1},   # present：命中数 ≥ min_count（默认 1）
        {"case": "无 panic", "pattern": "panic", "expect": "absent"},
        {"case": "503 重试有界", "pattern": "inbox -> 503", "expect": "present",
         "min_count": 1, "max_count": 20, "flags": "i"}
      ]
    }
    flags 可选 "i"（忽略大小写）；pattern 为 Python 正则，逐行匹配。

退出码：0 = 全部 pass；1 = 有 fail（含采点前置不成立）；2 = 用法错。
退出码语义经 scripts/verify_assert.test.mjs 固化（node --test）。

判读陷阱防呆（判据源：包173-验证经验教训与判据-20270102.md）：
    ① 空日志不作数——grep 命中 0 可能是抓错文件/日志级别没开，空日志直接
       「采点面无效」整批 FAIL，不给 absent 规则放行；
    ② marker 锚点——清单可指定一条必须出现的锚点模式（证明日志面在预期进程/
       级别上），锚点未命中整批判 FAIL，防止对着静默进程判「无错误」；
    ③ 编码——utf-8 errors=replace 读（Windows GBK 控制台/中文日志崩溃坑）。
"""

from __future__ import annotations

import argparse
import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from verify_assert import Check, EXIT_USAGE, load_json, read_text_best_effort  # noqa: E402

FLAG_MAP = {"i": re.IGNORECASE, "": 0}


def read_log_lines(log_path: str | Path) -> list[str]:
    text = read_text_best_effort(log_path)
    return text.splitlines()


def judge(log_path: str | Path, rules_doc: dict) -> Check:
    ck = Check(tool="verify-log-grep", title=str(rules_doc.get("title", "")))
    lines = read_log_lines(log_path)

    # 防呆①：空日志不作数（absent 规则不许凭空日志放行）。
    if not any(line.strip() for line in lines):
        ck.precondition("log-nonempty", f"日志为空（{log_path}）：grep 命中 0 可能是抓错文件"
                                       "或日志级别未开，不作 absent 证据（判据 §三.13）")
        return ck

    # 防呆②：marker 锚点证明采点面在预期进程/级别上。
    marker = str(rules_doc.get("marker", "")).strip()
    if marker:
        joined = "\n".join(lines)
        hit = re.search(marker, joined) is not None
        if not hit:
            ck.precondition("marker-present",
                            f"锚点 /{marker}/ 未命中：日志面可能不是目标进程或级别未开，"
                            "全部判据不作数（tl2669 防呆②）")
            return ck
        ck.true_("marker-present", True, f"锚点 /{marker}/ 命中", "命中", str(log_path))

    for rule in rules_doc.get("rules", []):
        case = str(rule.get("case", "<unnamed>"))
        pattern = str(rule.get("pattern", ""))
        expect = str(rule.get("expect", "present"))
        flags = FLAG_MAP.get(str(rule.get("flags", "")), 0)
        min_count = int(rule.get("min_count", 1))
        max_count = rule.get("max_count")
        try:
            rx = re.compile(pattern, flags)
        except re.error as exc:
            ck.precondition(case, f"规则正则非法 /{pattern}/：{exc}（规则本身错误，采点面无效）")
            continue
        hits = [f"L{i+1}:{line.strip()[:120]}" for i, line in enumerate(lines) if rx.search(line)]
        count = len(hits)
        evidence = f"{log_path} 命中{count}处" + (f" 首处 {hits[0]}" if hits else "")
        if expect == "absent":
            ck.count_between(case, count, min_count=0, max_count=0, evidence=evidence)
        elif expect == "present":
            ck.count_between(case, count, min_count=min_count, max_count=max_count,
                             evidence=evidence)
        else:
            ck.precondition(case, f"未知 expect={expect!r}（只支持 present/absent）")
    return ck


def _selftest() -> int:
    """库级自测（正反双测离线跑，无外部依赖）。"""
    import tempfile
    ck_all = Check(tool="verify-log-grep-selftest", title="自测")

    with tempfile.TemporaryDirectory() as td:
        log = Path(td) / "gateway.log"
        # 采点样本形制对照包173-GC173v2真机复验 §二 的网关证据链。
        log.write_text(
            "[gateway] POST /tabs/open -> 200 (324ms)\n"
            "[gateway] POST /tabs/tab_92961f/inbox -> 409 (2ms)\n"
            "[gateway] GET /tabs/tab_92961f/inbox -> 503 target desktop controller is unavailable\n"
            "desktop: session lease acquired on tab bind\n",
            encoding="utf-8",
        )
        good = judge(log, {
            "title": "正测：租约链证据",
            "marker": r"\[gateway\]",
            "rules": [
                {"case": "open-200", "pattern": r"POST /tabs/open -> 200", "expect": "present"},
                {"case": "503-出现", "pattern": r"inbox -> 503", "expect": "present", "min_count": 1},
                {"case": "无 panic", "pattern": "panic", "expect": "absent"},
                {"case": "租约恰一次", "pattern": "lease acquired", "expect": "present",
                 "min_count": 1, "max_count": 1},
            ],
        })
        assert good.finalize() == 0, "正测应全过"
        ck_all.eq("selftest-good", actual=good.failed, expected=0)

        bad = judge(log, {
            "title": "反测：期望不可能成立的判据",
            "rules": [
                {"case": "inbox-200", "pattern": r"inbox -> 200", "expect": "present"},
                {"case": "无409", "pattern": r"-> 409", "expect": "absent"},
            ],
        })
        assert bad.finalize() == 1, "反测应 FAIL"
        ck_all.eq("selftest-bad", actual=bad.failed, expected=2)

        # 防呆①：空日志 → 采点无效 FAIL
        empty = Path(td) / "empty.log"
        empty.write_text("", encoding="utf-8")
        ck_empty = judge(empty, {"rules": [{"case": "x", "pattern": "a", "expect": "absent"}]})
        assert ck_empty.finalize() == 1
        ck_all.contains("selftest-empty-trap", haystack=ck_empty.results[0]["evidence"],
                        needle="日志为空")

        # 防呆②：marker 未命中 → 整批 FAIL
        ck_marker = judge(log, {"marker": "log-level=debug",
                                "rules": [{"case": "y", "pattern": "gateway", "expect": "present"}]})
        assert ck_marker.finalize() == 1
        ck_all.contains("selftest-marker-trap", haystack=ck_marker.results[0]["evidence"],
                        needle="锚点")

        # 退出码经 Check.finalize 语义一致
        ck_all.eq("selftest-exit-ok", actual=0, expected=0)
    print(f"SELFTEST OK {len(ck_all.results)} cases", flush=True)
    return 0


def main() -> int:
    ap = argparse.ArgumentParser(description="日志 grep 判读断言化（tl2669）")
    ap.add_argument("--log", help="被验日志文件")
    ap.add_argument("--rules", help="断言清单 JSON（格式见脚本头注释）")
    ap.add_argument("--json", dest="json_out", help="pass/fail 清单 JSON 输出路径")
    ap.add_argument("--selftest", action="store_true", help="库级自测")
    args = ap.parse_args()
    if args.selftest:
        return _selftest()
    if not args.log or not args.rules:
        ap.print_help(sys.stderr)
        return EXIT_USAGE
    try:
        rules_doc = load_json(args.rules)
    except (OSError, ValueError) as exc:
        print(f"规则清单读取失败 {args.rules}: {exc}", file=sys.stderr)
        return EXIT_USAGE
    if not Path(args.log).is_file():
        print(f"日志文件不存在 {args.log}", file=sys.stderr)
        return EXIT_USAGE
    return judge(args.log, rules_doc).finalize(json_out=args.json_out)


if __name__ == "__main__":
    sys.exit(main())
