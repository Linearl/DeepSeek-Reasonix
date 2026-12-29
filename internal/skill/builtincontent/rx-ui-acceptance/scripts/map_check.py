"""Read-only UI route check, run at the root of global-workspace."""
import argparse
from datetime import date
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys

MAP = Path("docs/reasonix/design/界面验收地图/入口.json")
FOLDERS = {"RX": "desktop/frontend/src", "GC": "app/src/main/kotlin/com/grandcouncil/remote"}


def inspect_routes(data, bases, today, search=""):
    seen, result, files = set(), [], {}
    if set(bases) != set(FOLDERS) or not data["routes"]:
        raise ValueError("地图为空或仓库不全")
    for row in data["routes"]:
        ident = row["id"]
        if ident in seen or not re.fullmatch(r"(RX|GC)-\d+", ident):
            raise ValueError("入口号无效或重复")
        seen.add(ident)
        if not all(isinstance(row[k], str) and row[k].strip() for k in
                   ("title", "path", "check", "negative", "level", "reviewed")) or not row["sources"]:
            raise ValueError("入口资料不全 " + ident)
        if search.casefold() not in " ".join(str(x) for x in row.values()).casefold():
            continue
        app = ident.split("-")[0]
        folder = (bases[app]/FOLDERS[app]).resolve()
        age = (today-date.fromisoformat(row["reviewed"])).days
        flags = []
        if age >= 7 or age < 0:
            flags.append("到期或日期异常")
        for src in row["sources"]:
            name, needle = src["file"], src["anchor"]
            path = (folder/name).resolve()
            if not path.is_relative_to(folder) or not needle.strip() or not re.fullmatch("[a-f0-9]{64}",src["sha256"]):
                raise ValueError("源文件、定位词或基线不合法 " + ident)
            if not path.is_file():
                flags.append("缺文件 " + name)
                continue
            if path not in files:
                text = path.read_text(encoding="utf-8-sig")
                files[path] = (text, hashlib.sha256(text.encode()).hexdigest())
            text,digest = files[path]
            if needle not in text:
                flags.append("缺锚点 " + needle)
            if digest != src["sha256"]:
                flags.append("文件已变 " + name + " " + digest)
        result.append((row,flags))
    if not result:
        raise ValueError("未匹配，先查其他用词或添加入口")
    return result


def render(data):
    lines = ["# RX 与 GC 界面验收地图", "",
             "从用户描述找操作对象。源数据见[入口清单](入口.json)。分组、按钮和操作路径均须在目标版本再次确认。编号是地图编号。查不到入口先补地图。", "",
             "按 [RX 自验技能](../../../../skill_pkg/rx-ui-acceptance/SKILL.md) 检查。实机表示本次看到对应节点，未单列的行为均待按版本实测。源码定位词供检索，实际点击时限定容器和业务对象。", ""]
    for name, base in data["bases"].items():
        lines.append("- " + name + " 源码基线 " + base["head"][:12] + "，目录 " + base["path"])
    lines.append("")
    for row in data["routes"]:
        lines += ["## "+row["id"]+" "+row["title"],"",
                  "- 路径与对象　"+row["path"],"- 通过条件　"+row["check"],
                  "- 错误对照　"+row["negative"],"- 已有证据　"+row["level"]+"。最近核对 "+row["reviewed"],
                  "- 源码定位　"+"、".join("`"+r["file"]+"` 中的 `"+r["anchor"]+"`" for r in row["sources"]),""]
    return "\n".join(lines)


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--find",default="")
    ap.add_argument("--rx", type=Path)
    ap.add_argument("--gc", type=Path)
    ap.add_argument("--render",action="store_true",help="仅输出 Markdown 到标准输出")
    args=ap.parse_args()
    data=json.loads(MAP.read_text(encoding="utf-8-sig"))
    if args.render:
        print(render(data),end="")
        return 0
    bases={k:(getattr(args,k.lower()) or Path(v["path"])).resolve() for k,v in data["bases"].items()}
    results=inspect_routes(data,bases,date.today(),args.find)
    stale=0
    for key,path in bases.items():
        if not any(row["id"].startswith(key+"-") for row,_ in results):
            continue
        print(key,path)
        if not (path/".git").exists():
            raise ValueError("验收树不存在，请指定实际工作树")
        head=subprocess.check_output(["git","-C",str(path),"rev-parse","HEAD"],text=True).strip()
        print("当前",head,"建图",data["bases"][key]["head"])
        if head!=data["bases"][key]["head"]:
            stale+=1
            print("版本有变化，核对新增入口及路由差异。此提示不表示所有控件失效")
    if not MAP.with_name("README.md").is_file() or MAP.with_name("README.md").read_text(encoding="utf-8-sig")!=render(data):
        stale+=1
        print("地图说明与入口清单不同步")
    for row,flags in results:
        if flags:
            stale+=1
        if args.find or flags:
            print(row["id"],row["title"]," / ".join(flags) or "源码检查无差异")
        if args.find:
            print(row["path"],row["check"],row["negative"],row["level"],sep="\n")
    print("入口",len(results),"复核提示",stale,"静态检查不等于界面通过")
    return int(bool(stale))


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (KeyError, TypeError, ValueError, OSError, subprocess.SubprocessError) as err:
        print("无法核对",str(err))
        sys.exit(2)
