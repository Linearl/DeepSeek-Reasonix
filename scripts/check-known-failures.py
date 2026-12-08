#!/usr/bin/env python
"""tl2025 验收③：预存红清单查询——一条命令出当前清单，与 scripts/known-failures.json 一致。

用法（仓库根）：
  python scripts/check-known-failures.py list          # 全清单（package/test/reason/registered/source）
  python scripts/check-known-failures.py list --open   # 只看含 OPEN/待判 字样的开放记录
数据源=scripts/known-failures.json（唯一真相源）；go test 门禁对照工具=scripts/check-known-failures.mjs（本脚本不替代它）。
"""
import json, sys
from pathlib import Path

KF = Path(__file__).resolve().parent / "known-failures.json"


def main(argv):
    data = json.loads(KF.read_text(encoding="utf-8"))
    entries = data["entries"]
    archived = data.get("archived_entries", [])
    caps = data.get("family_caps", {})
    only_open = "--open" in argv
    show_archived = "--archived" in argv or "--all" in argv
    target = archived if "--archived" in argv else (entries + archived if "--all" in argv else entries)
    shown = 0
    for e in target:
        reason = e.get("reason", "")
        if only_open and not any(k in reason for k in ("OPEN", "待判", "归属待判")):
            continue
        shown += 1
        test = f" :: {e['test']}" if e.get("test") else ""
        fam = f" [{e['family']}]" if e.get("family") else ""
        print(f"- {e.get('package','?')}{test}{fam}  (registered {e.get('registered','?')})")
        first = reason.strip().splitlines()[0]
        print(f"    {first[:160]}")
        print(f"    source: {e.get('source','?')[:160]}")
    cap_text = ""
    if caps:
        counts = {}
        for e in entries:
            f = e.get("family", "?")
            counts[f] = counts.get(f, 0) + 1
        cap_text = " family_caps=" + ",".join(f"{k}:{counts.get(k,0)}/{v}" for k, v in caps.items())
    extra = f" archived={len(archived)}" if archived else ""
    mode = " (archived included)" if show_archived else ""
    print(f"[{len(entries)} active{extra}, {shown} shown{mode}{cap_text}] source={KF}")


if __name__ == "__main__":
    main(sys.argv[1:])
