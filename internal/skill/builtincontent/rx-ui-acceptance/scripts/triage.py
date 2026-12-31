"""Audit proposed acceptance routing only. Does not change TL or certify acceptance."""
import argparse
from datetime import date
from pathlib import Path
import json
import sys


def classify(row, root):
    if not isinstance(row,dict):
        raise ValueError("每行需为对象")
    if not all(isinstance(row.get(k),str) and row[k].strip()
               for k in ("id","build","goal","reason","requested")):
        raise ValueError("缺编号、构建、目标、分流或原因")
    reason=row["reason"]
    def has(*fields):
        return all(type(row.get(k)) is str and row[k].strip() for k in fields)
    if reason in {"unknown_route","ambiguous_control","no_sample","unavailable_tool","wrong_build","test_failure","unobserved"}:
        return "agent_blocker"
    if reason in {"navigation","layout","deterministic","readback","replay"}:
        return "A"
    if reason in {"permission","hardware","perception","preference","cost","irreversible"}:
        return "B" if has("automated_part","remaining","why_human") else "agent_blocker"
    if reason in {"time_window","rare_event"}:
        if not has("signal","start","review","on_recurrence","basis"):
            return "agent_blocker"
        if (row.get("baselined") is True) == (row.get("explicit_passive") is True):
            return "agent_blocker"
        if date.fromisoformat(row["start"]) >= date.fromisoformat(row["review"]):
            raise ValueError("观察期限错误")
        key = "observed_pass" if row.get("baselined") is True else "passive_authorized"
        base = root.resolve()
        name = row["basis"]
        evidence = (base / name).resolve()
        if (Path(name).anchor or ":" in name or not evidence.is_relative_to(base)
                or not evidence.is_file() or evidence.suffix.lower() != ".json"):
            return "agent_blocker"
        record = json.loads(evidence.read_text(encoding="utf-8-sig"))
        if not isinstance(record, dict) or record.get("id") != row["id"] or record.get("build") != row["build"]:
            return "agent_blocker"
        if record.get(key) is not True or not isinstance(record.get("source"), str) or not record["source"].strip():
            return "agent_blocker"
        return "watching"
    raise ValueError("未知原因 " + reason)


def audit(rows,root=Path.cwd()):
    if not isinstance(rows,list) or not rows:
        raise ValueError("清单为空")
    results=[]
    seen=set()
    for row in rows:
        route=classify(row,root)
        if row["id"] in seen or row["requested"] not in {"A","B","watching","agent_blocker"}:
            raise ValueError("重复编号或无效分流")
        seen.add(row["id"])
        results.append(dict(id=row["id"],route=route,consistent=row["requested"]==route))
    return results


if __name__=="__main__":
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("path",type=Path)
    parser.add_argument("--root",type=Path,default=Path.cwd())
    args=parser.parse_args()
    try:
        result=audit(json.loads(args.path.read_text(encoding="utf-8-sig")),args.root)
        print(json.dumps(result,ensure_ascii=False,indent=2))
        sys.exit(int(any(not r["consistent"] for r in result)))
    except (ValueError,OSError,TypeError) as e:
        print("无法核对",str(e))
        sys.exit(2)
