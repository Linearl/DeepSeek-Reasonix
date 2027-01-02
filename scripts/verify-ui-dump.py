# -*- coding: utf-8 -*-
"""verify-ui-dump —— 装机面 UI 采点判读断言化（tl2669，覆盖 CDP 与 adb/uiautomator）。

把「CDP eval / adb uiautomator dump 采点 → 人工判读 DOM/控件 → 手写结论」
收敛为「采点落证据文件 → 脚本内断言 → pass/fail 清单 + 退出码」。采点
（CDP/adb，须设备在位）与判读（离线）分离：判读面可离线重复跑，本件双测
全部走判读面。

用法：
    判读：python scripts/verify-ui-dump.py --evidence <采点.json> \
              --rules <断言清单.json> [--json <清单输出.json>]
    转证：python scripts/verify-ui-dump.py --xml <uiautomator-dump.xml> \
              --out <采点.json>     # 离线转换 uiautomator XML 为证据（不开设备）
    自测：python scripts/verify-ui-dump.py --selftest

证据（evidence）JSON 形制：
    {"source": "cdp",
     "fold_expanded": true,          # 采点面折叠态标记（判据 §一.3 防呆用）
     "records": [
       {"selector": ".compose-actions", "count": 4, "texts": ["复制整条", ...]},
       {"images": [{"src": "...", "naturalWidth": 100, "complete": true,
                    "scrolled": true}]}     # scrolled=采点前已 scrollIntoView
     ]}
    或 {"source": "uiautomator", "nodes": [{...node 属性...}]}（--xml 转换产出）

断言清单（rules）JSON 规则：
    uiautomator: {"source":"uiautomator", "case":.., "attr":"text|content-desc|resource-id|class",
                  "match":"正则", "op":"exists", "min":1, "fold_expanded_required":true}
    cdp:         {"source":"cdp", "case":.., "op":"count",      "selector":.., "min":1,
                  "fold_expanded_required":true}
                 {"source":"cdp", "case":.., "op":"text_contains", "selector":.., "contains":..}
                 {"source":"cdp", "case":.., "op":"image_loaded", "min":1}

退出码：0 = 全部 pass；1 = 有 fail（含采点前置不成立）；2 = 用法错。

判读陷阱防呆（判据源：包173-验证经验教训与判据-20270102.md §一.2/§一.3，
判例 tl2320 两轮差点误判）：
    ① lazy 图片须先 scrollIntoView 再读 naturalWidth（mem-3517fd92）——图片
       采点记录 scrolled!=true 时该图不作加载判定，直接 FAIL「采点无效」，
       绝不允许用视口外 naturalWidth=0 判「修复无效」；
    ② 折叠态（turn-collapse）closed fold 不构建 React 子树，工具行/缩略图/
       转录行取不到是性能设计不是缺陷——规则声明 fold_expanded_required 时，
       证据须带 fold_expanded=true，否则 FAIL「须展开或改判据」，不判元素缺失。
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import xml.etree.ElementTree as ET
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from verify_assert import Check, EXIT_USAGE, load_json  # noqa: E402

UIA_ATTRS = ("text", "content-desc", "resource-id", "class")


# ── uiautomator XML → 证据（离线转换，不开设备） ───────────────────────────

def xml_to_evidence(xml_path: str | Path) -> dict:
    root = ET.fromstring(Path(xml_path).read_text(encoding="utf-8", errors="replace"))
    nodes = []
    for node in root.iter("node"):
        nodes.append({k: node.get(k, "") for k in UIA_ATTRS})
    return {"source": "uiautomator", "nodes": nodes, "ts_source": str(xml_path)}


# ── 判读 ────────────────────────────────────────────────────────────────────

def _fold_guard(ck: Check, evidence: dict, rule: dict, case: str) -> bool:
    """防呆②：规则要求展开态而证据未标记展开 → FAIL 并说明，返回 False 拦截。"""
    if not rule.get("fold_expanded_required"):
        return True
    if evidence.get("fold_expanded") is True:
        return True
    ck.precondition(case, "折叠态采点：closed fold 不构建 React 子树（性能设计），"
                          "工具行/缩略图取不到属预期——须先展开或改判据，"
                          "不判元素缺失（判据 §一.3，tl2320/tl2638 判例）")
    return False


def judge(evidence: dict, rules_doc: dict) -> Check:
    ck = Check(tool="verify-ui-dump", title=str(rules_doc.get("title", "")))
    source = evidence.get("source", "")
    if source not in ("cdp", "uiautomator"):
        ck.precondition("evidence-source",
                        f"证据 source={source!r} 非法（须 cdp/uiautomator）：采点面无效")
        return ck
    if source == "uiautomator" and not evidence.get("nodes"):
        ck.precondition("uia-nodes-nonempty",
                        "uiautomator 证据 nodes 为空：dump 可能失败或转证错误，不作数")
        return ck
    if source == "cdp" and not evidence.get("records"):
        ck.precondition("cdp-records-nonempty", "CDP 证据 records 为空：采点面无效不作数")
        return ck

    for rule in rules_doc.get("rules", []):
        case = str(rule.get("case", "<unnamed>"))
        want = str(rule.get("source", source))
        if want != source:
            ck.precondition(case, f"规则 source={want} 与证据 source={source} 不匹配")
            continue
        min_n = int(rule.get("min", 1))

        if source == "uiautomator":
            if not _fold_guard(ck, evidence, rule, case):
                continue
            attr = str(rule.get("attr", "text"))
            if attr not in UIA_ATTRS:
                ck.precondition(case, f"规则 attr={attr!r} 非法（{UIA_ATTRS}）")
                continue
            rx = re.compile(str(rule.get("match", "")))
            hits = [n.get(attr, "") for n in evidence.get("nodes", [])
                    if rx.search(n.get(attr, ""))]
            ck.count_between(case, len(hits), min_count=min_n,
                             evidence=f"uiautomator {attr} 命中{len(hits)}个"
                                      + (f" 首个={hits[0][:80]!r}" if hits else ""))
            continue

        # cdp 面
        op = str(rule.get("op", "count"))
        if op == "image_loaded":
            # 防呆①：lazy 图片须先 scrollIntoView 再读 naturalWidth。
            images = []
            for rec in evidence.get("records", []):
                images.extend(rec.get("images", []))
            if not images:
                ck.precondition(case, "证据中无 images 采点：图片判据不作数")
                continue
            invalid = [img for img in images if not img.get("scrolled")]
            if invalid:
                ck.precondition(case, f"{len(invalid)} 张图片采点时未 scrollIntoView"
                                      "（scrolled!=true）：视口外 naturalWidth=0 是懒加载"
                                      "不是缺陷，读数无效——先 scrollIntoView 再采点"
                                      "（判据 §一.2，mem-3517fd92，tl2320 判例）")
                continue
            loaded = [img for img in images
                      if img.get("naturalWidth", 0) and img.get("naturalWidth", 0) > 0
                      and img.get("complete")]
            ck.count_between(case, len(loaded), min_count=min_n,
                             evidence=f"{len(loaded)}/{len(images)} 张已加载"
                                      f"（全部 scrolled=true）")
            continue

        selector = str(rule.get("selector", ""))
        recs = [r for r in evidence.get("records", []) if r.get("selector") == selector]
        if not recs:
            ck.precondition(case, f"证据无 selector={selector!r} 的采点记录：采点缺面")
            continue
        if not _fold_guard(ck, evidence, rule, case):
            continue
        if op == "count":
            count = sum(int(r.get("count", 0)) for r in recs)
            ck.count_between(case, count, min_count=min_n,
                             evidence=f"selector={selector} 计数来自{len(recs)}条采点")
        elif op == "text_contains":
            texts = [t for r in recs for t in r.get("texts", [])]
            needle = str(rule.get("contains", ""))
            hit = any(needle in t for t in texts)
            ck.record(case, f"文本包含 {needle!r}", "命中" if hit else "未命中", hit,
                      f"selector={selector} texts={texts[:5]}")
        else:
            ck.precondition(case, f"规则 op={op!r} 非法（count/text_contains/image_loaded）")
    return ck


def _selftest() -> int:
    """判读面正反双测（离线；采点形制对照 tl2320/tl2638 判例）。"""
    ck_all = Check(tool="ui-dump-selftest", title="自测")

    # 正测：展开态 + 图片已滚入视口已加载。
    good = {
        "source": "cdp", "fold_expanded": True,
        "records": [
            {"selector": ".turn-tools", "count": 2, "texts": ["复制整条", "收藏"]},
            {"images": [{"src": "x.png", "naturalWidth": 100, "complete": True,
                         "scrolled": True}]},
        ],
    }
    ck_good = judge(good, {"title": "正测", "rules": [
        {"case": "工具行在", "source": "cdp", "op": "count", "selector": ".turn-tools",
         "min": 1, "fold_expanded_required": True},
        {"case": "复制整条", "source": "cdp", "op": "text_contains", "selector": ".turn-tools",
         "contains": "复制整条"},
        {"case": "图片已加载", "source": "cdp", "op": "image_loaded", "min": 1},
    ]})
    ck_all.eq("selftest-good", actual=ck_good.finalize(), expected=0)

    # 防呆①：未滚入视口读 lazy 图 → 采点无效 FAIL，不是「加载失败」。
    lazy = {
        "source": "cdp", "fold_expanded": True,
        "records": [{"images": [{"src": "y.png", "naturalWidth": 0, "complete": False,
                                 "scrolled": False}]}],
    }
    ck_lazy = judge(lazy, {"rules": [{"case": "图片已加载", "source": "cdp",
                                      "op": "image_loaded", "min": 1}]})
    ck_all.eq("selftest-lazy-trap", actual=ck_lazy.finalize(), expected=1)
    ck_all.contains("selftest-lazy-evidence", haystack=ck_lazy.results[0]["evidence"],
                    needle="scrollIntoView")

    # 防呆②：折叠态找工具行 → FAIL「须展开」，不是「元素缺失」。
    folded = {"source": "cdp", "fold_expanded": False,
              "records": [{"selector": ".turn-tools", "count": 0, "texts": []}]}
    ck_fold = judge(folded, {"rules": [{"case": "工具行在", "source": "cdp", "op": "count",
                                        "selector": ".turn-tools", "min": 1,
                                        "fold_expanded_required": True}]})
    ck_all.eq("selftest-fold-trap", actual=ck_fold.finalize(), expected=1)
    ck_all.contains("selftest-fold-evidence", haystack=ck_fold.results[0]["evidence"],
                    needle="展开")

    # uiautomator XML 转证 + 判读。
    import tempfile
    with tempfile.TemporaryDirectory() as td:
        xml = Path(td) / "dump.xml"
        xml.write_text(
            '<?xml version="1.0"?>\n<hierarchy><node class="android.widget.FrameLayout"/>'
            '<node text="复制整条" content-desc="复制整条" resource-id="com.gc:id/copy_btn" '
            'class="android.widget.Button"/><node text="发送" class="android.widget.Button"/>'
            "</hierarchy>",
            encoding="utf-8",
        )
        ev = xml_to_evidence(xml)
        ck_all.eq("selftest-xml-nodes", actual=len(ev["nodes"]), expected=3)
        ck_uia = judge(ev, {"rules": [
            {"case": "复制按钮在", "source": "uiautomator", "attr": "text",
             "match": "复制整条", "min": 1},
            {"case": "resource-id", "source": "uiautomator", "attr": "resource-id",
             "match": "copy_btn", "min": 1},
            {"case": "不存在的控件", "source": "uiautomator", "attr": "text",
             "match": "撤回", "min": 1},
        ]})
        ck_all.eq("selftest-uia-mixed", actual=ck_uia.finalize(), expected=1)
        ck_all.eq("selftest-uia-pass-count", actual=ck_uia.passed, expected=2)
    print(f"SELFTEST OK {len(ck_all.results)} cases", flush=True)
    return ck_all.finalize()


def main() -> int:
    ap = argparse.ArgumentParser(description="装机面 UI 采点判读断言化（tl2669）")
    ap.add_argument("--evidence", help="采点证据 JSON（判读模式）")
    ap.add_argument("--rules", help="断言清单 JSON")
    ap.add_argument("--xml", help="uiautomator dump XML（转证模式，离线）")
    ap.add_argument("--out", help="转证输出路径（转证模式）")
    ap.add_argument("--json", dest="json_out", help="pass/fail 清单 JSON 输出路径")
    ap.add_argument("--selftest", action="store_true", help="判读面自测")
    args = ap.parse_args()

    if args.selftest:
        return _selftest()
    if args.xml:
        if not args.out:
            ap.print_help(sys.stderr)
            return EXIT_USAGE
        evidence = xml_to_evidence(args.xml)
        Path(args.out).parent.mkdir(parents=True, exist_ok=True)
        Path(args.out).write_text(json.dumps(evidence, ensure_ascii=False, indent=1),
                                  encoding="utf-8")
        print(f"XML {len(evidence['nodes'])} nodes -> {args.out}", flush=True)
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
