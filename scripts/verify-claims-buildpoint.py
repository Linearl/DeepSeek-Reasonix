# -*- coding: utf-8 -*-
"""verify-claims-buildpoint —— 出包 claims 构建点逐支核验断言化（tl2669）。

把「逐支 git merge-base 人工看 YES/NO 再写结论」收敛为「脚本内断言 →
pass/fail 清单 + 退出码」。判定法（mem-cbb422b9 / 包173 判据 §四.19）：
以构建 worktree reflog 定位构建点 sha，逐支 `git merge-base --is-ancestor`
判是否已含入；失败模式 = 「出包早于滚合」（构建时刻在部分 merge 之前）。

用法：
    python scripts/verify-claims-buildpoint.py --repo <仓库路径> --buildpoint <sha> \
        --expect-in tl2636,tl2630 [--expect-out tl2649,tl2644] \
        [--mainline main-v2-stable] [--json <清单输出.json>]
    python scripts/verify-claims-buildpoint.py --selftest [--repo <仓库路径>]

tl 号解析顺序（沿用 tmp/scripts/claims_check_1404.sh 形制）：
    ① 分支名含 tl<N> 的本地分支（取全部命中，逐支判）；
    ② 无分支时在 --mainline 上 grep "tl<N>" 取最新提交（分支可能已删）；
    ③ 均无 → expect-in 判 FAIL（无法证明含入）、expect-out 判 PASS（无对象无从含入）。

退出码：0 = 全部 pass；1 = 有 fail（含采点前置不成立）；2 = 用法错。

判读陷阱防呆（tl2669 任务书做法 3 第 4 条）：
    ① 对象库查证法——全程只读对象库（rev-parse --verify 钉死对象 + merge-base
       --is-ancestor 查可达性），不检出、不依赖 HEAD/工作树状态，防「检出落后
       /分支名解析到旧提交」造成的假结论；
    ② 对象不存在 ≠ 无祖先关系——merge-base 退出码 ≥2 或 rev-parse 失败按
       「采点面无效」FAIL 并写明，绝不静默当 NO；
    ③ 构建点先自证：rev-parse --verify <sha>^{commit} 失败 = 输入错误整批 FAIL。
期望值来源示例：出包 handoff 的包内 claims 清单 / tl_release_reconcile 对账。
"""

from __future__ import annotations

import argparse
import re
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from verify_assert import Check, EXIT_USAGE  # noqa: E402


def git(repo: Path, *args: str, ok: bool = True) -> tuple[int, str]:
    p = subprocess.run(["git", "-C", str(repo), *args],
                       capture_output=True, timeout=60)
    out = p.stdout.decode("utf-8", "replace").strip()
    if ok and p.returncode != 0:
        raise RuntimeError(f"git {' '.join(args)} rc={p.returncode}: "
                           f"{p.stderr.decode('utf-8', 'replace')[:200]}")
    return p.returncode, out


def resolve_tl(repo: Path, tl: str, mainline: str) -> tuple[list[str], str]:
    """返回 (候选对象列表, 说明)。候选为分支名或主线提交 sha。"""
    rc, refs = git(repo, "for-each-ref", "refs/heads",
                   "--format=%(refname:short)")
    if rc != 0:
        return [], f"for-each-ref 失败 rc={rc}"
    branches = [b for b in refs.splitlines() if re.search(rf"tl{re.escape(tl)}\D", b)
                or b.endswith(f"tl{tl}")]
    if branches:
        return branches, f"分支 {','.join(branches)}"
    rc, line = git(repo, "log", mainline, "--grep", f"tl{tl}", "-1",
                   "--format=%H|%ci|%s", ok=False)
    if rc != 0:
        return [], f"主线 {mainline} log 查证失败 rc={rc}"
    if not line:
        return [], f"无支且主线 {mainline} 无 grep 命中"
    sha = line.split("|", 1)[0]
    return [sha], f"主线提交 {line[:120]}"


def is_ancestor(repo: Path, ancestor: str, descendant: str) -> tuple[bool, str]:
    """对象库查证法：先 rev-parse --verify 钉死对象再查可达性。

    返回 (是否祖先, 证据说明)。对象不存在返回 (False, 采点无效说明)。
    """
    for label, obj in (("ancestor", ancestor), ("descendant", descendant)):
        rc, out = git(repo, "rev-parse", "--verify", "--quiet", f"{obj}^{{commit}}",
                      ok=False)
        if rc != 0 or not out:
            return False, f"{label} 对象不可解析（{obj}）：采点面无效，不作 NO 判"
    rc, _ = git(repo, "merge-base", "--is-ancestor", ancestor, descendant, ok=False)
    if rc == 0:
        return True, f"merge-base --is-ancestor {ancestor} {descendant} = YES"
    if rc == 1:
        return False, f"merge-base --is-ancestor {ancestor} {descendant} = NO"
    return False, f"merge-base rc={rc}（非 0/1 退出码，按采点面无效处理）"


def judge(repo: Path, buildpoint: str, expect_in: list[str], expect_out: list[str],
          mainline: str) -> Check:
    ck = Check(tool="verify-claims-buildpoint",
               title=f"构建点 {buildpoint} claims 逐支核验（repo={repo.name}）")

    # 防呆③：构建点先自证为 commit 对象。
    rc, resolved = git(repo, "rev-parse", "--verify", "--quiet",
                       f"{buildpoint}^{{commit}}", ok=False)
    if rc != 0 or not resolved:
        ck.precondition("buildpoint-resolves",
                        f"构建点 {buildpoint} 不是可解析的 commit 对象：输入错误，"
                        "整批不作数（构建点以构建 worktree reflog 定位，判据 §四.19）")
        return ck
    ck.true_("buildpoint-resolves", True, "构建点可解析为 commit",
             resolved[:12], "对象库查证，不依赖 HEAD/工作树")

    for tl in expect_in:
        case = f"in:{tl}"
        cands, note = resolve_tl(repo, tl, mainline)
        if not cands:
            ck.record(case, "已含入构建点", "无候选对象", False,
                      f"{note}——无法证明含入，expect-in 判 FAIL")
            continue
        evidence = []
        any_in = False
        invalid = False
        for cand in cands:
            inside, why = is_ancestor(repo, cand, resolved)
            evidence.append(f"{cand}→{why}")
            if "采点面无效" in why:
                invalid = True
            any_in = any_in or inside
        if invalid:
            ck.precondition(case, f"{note}；{'；'.join(evidence)}")
        else:
            ck.record(case, "已含入构建点", "含入" if any_in else "未含入", any_in,
                      f"{note}；{'；'.join(evidence)}")

    for tl in expect_out:
        case = f"out:{tl}"
        cands, note = resolve_tl(repo, tl, mainline)
        if not cands:
            ck.record(case, "不含入构建点", "无候选对象", True,
                      f"{note}——无对象无从含入")
            continue
        evidence = []
        all_out = True
        invalid = False
        for cand in cands:
            inside, why = is_ancestor(repo, cand, resolved)
            evidence.append(f"{cand}→{why}")
            if "采点面无效" in why:
                invalid = True
            all_out = all_out and not inside
        if invalid:
            ck.precondition(case, f"{note}；{'；'.join(evidence)}")
        else:
            ck.record(case, "不含入构建点", "未含入" if all_out else "含入(违expect-out)",
                      all_out, f"{note}；{'；'.join(evidence)}")
    return ck


def _selftest(repo: Path) -> int:
    """用本仓真实对象库做正反双测（只读操作）。"""
    ck_all = Check(tool="claims-selftest", title="自测")

    rc, head = git(repo, "rev-parse", "HEAD")
    assert rc == 0 and head, "HEAD 可解析"
    # 正测：本分支滚合提交（含 tl2670 的 cd1932c7db）必为 HEAD 祖先。
    good = judge(repo, head, expect_in=["2670"], expect_out=[], mainline="HEAD")
    rc_good = good.finalize()
    ck_all.eq("selftest-in-pass", actual=rc_good, expected=0,
              evidence=f"构建点=HEAD rc={rc_good}")
    # 反测 A：把已含入件放 expect-out → 必 FAIL。
    bad_out = judge(repo, head, expect_in=[], expect_out=["2670"], mainline="HEAD")
    ck_all.eq("selftest-out-violated", actual=bad_out.finalize(), expected=1,
              evidence="expect-out 了已含入件")
    # 反测 B：不存在的 tl 号放 expect-in → 必 FAIL（无支无 grep 命中）。
    bad_in = judge(repo, head, expect_in=["999999"], expect_out=[], mainline="HEAD")
    ck_all.eq("selftest-in-missing", actual=bad_in.finalize(), expected=1,
              evidence="tl999999 无支且主线无命中")
    # 防呆③：坏对象构建点 → 采点无效 FAIL，非静默。
    bad_bp = judge(repo, "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
                   expect_in=["2670"], expect_out=[], mainline="HEAD")
    ck_all.eq("selftest-bad-buildpoint", actual=bad_bp.finalize(), expected=1,
              evidence="构建点不可解析")
    ck_all.contains("selftest-trap-evidence",
                    haystack=bad_bp.results[0]["evidence"], needle="不是可解析")
    print(f"SELFTEST OK {len(ck_all.results)} cases", flush=True)
    return ck_all.finalize()


def main() -> int:
    ap = argparse.ArgumentParser(description="出包 claims 构建点逐支核验断言化（tl2669）")
    ap.add_argument("--repo", help="仓库路径（worktree 或 .git 均可）")
    ap.add_argument("--buildpoint", help="构建点 sha（构建 worktree reflog 定位）")
    ap.add_argument("--expect-in", default="", help="期望已含入的 tl 号，逗号分隔")
    ap.add_argument("--expect-out", default="", help="期望不含入的 tl 号，逗号分隔")
    ap.add_argument("--mainline", default="main-v2-stable",
                    help="分支缺失时的主线 grep 基准（默认 main-v2-stable）")
    ap.add_argument("--json", dest="json_out", help="pass/fail 清单 JSON 输出路径")
    ap.add_argument("--selftest", action="store_true", help="本仓真实对象库正反自测")
    args = ap.parse_args()

    if args.selftest:
        repo = Path(args.repo) if args.repo else Path(__file__).resolve().parents[1]
        return _selftest(repo)

    if not (args.repo and args.buildpoint and (args.expect_in or args.expect_out)):
        ap.print_help(sys.stderr)
        return EXIT_USAGE
    repo = Path(args.repo)
    if not repo.exists():
        print(f"仓库路径不存在 {repo}", file=sys.stderr)
        return EXIT_USAGE
    expect_in = [t.strip() for t in args.expect_in.split(",") if t.strip()]
    expect_out = [t.strip() for t in args.expect_out.split(",") if t.strip()]
    try:
        return judge(repo, args.buildpoint, expect_in, expect_out,
                     args.mainline).finalize(json_out=args.json_out)
    except (RuntimeError, subprocess.TimeoutExpired) as exc:
        print(f"git 查证失败：{exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
