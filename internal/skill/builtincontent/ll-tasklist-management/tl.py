#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""tl.py —— tasklist 统一接口（2026-10-06 用户定的新架构）

三层（用户原话 + 2026-10-07 补充的精确类比）：

    数据库 tasklist.db   = git 库      —— 权威源、唯一真相、可追溯
    tasklist.xlsx        = 工作区      —— 可编辑；改完用 `tl sync` 同步回库
    tasklist.html        = 显示面板     —— 只读展示，从 DB 重新渲染

旧脚本方向是反的（`tasklist_db.py --help` 首行写着「md 仍是权威源」），本接口取代之：
    next-task-id.py   -> tl next          取号（保留 claim 台账 + 跨进程锁）
    tasklist_append.py-> tl add           建任务
    （手改 md 标题）  -> tl set           改状态
    tasklist_db.py    -> tl list/show/search/stats
    tasklist_export.py-> tl export        DB -> xlsx/html
    tasklist_promote.py -> tl set --move  迁移（DB 权威后迁移 = 改 status，不搬正文）

用法示例：
    python tl.py next
    python tl.py add "标题" --domain "UI与交互" --prio P1
    python tl.py set 565 in_progress
    python tl.py set 565 done --note "接口封装完成"
    python tl.py edit 565 --renum 570   # 改号（撞已有号/预占号拒绝，tl2190⑧）
    python tl.py del 566                # 删除（默认软删留痕；--hard 物理删，tl2190⑥）
    python tl.py list --status pending --limit 20
    python tl.py show 565
    python tl.py export                 # 同时出 xlsx 与 html
    python tl.py sync --dry-run         # 看 xlsx 里改了什么
    python tl.py sync                   # 回写 DB
    python tl.py check                  # 一致性校验
"""
from __future__ import annotations

import argparse
import json
import math
import os
import re
import sqlite3
import sys
from pathlib import Path

try:
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    sys.stderr.reconfigure(encoding="utf-8", errors="replace")
except Exception:
    pass

# ---------- 参数化（环境变量优先，其次默认值；命令行 --dir/--db 再覆盖，见 build()）----------
HERE = os.path.dirname(os.path.abspath(__file__))


def _default_tldir() -> str:
    """1746 Q2（20261123 拍板）：数据目录迁 <workspace>/.reasonix/tasklist（脱离
    git），脚本留原位。优先级：TL_DIR env → 向上定位 workspace 根 →
    %APPDATA%/reasonix/global-workspace（技能副本的跨机兜底）→ 脚本旁（旧行为）。"""
    env = os.environ.get("TL_DIR")
    if env:
        return os.path.normpath(env)
    d = HERE
    for _ in range(8):
        if os.path.isfile(os.path.join(d, ".gitignore")) and os.path.isdir(os.path.join(d, "docs")):
            return os.path.normpath(os.path.join(d, ".reasonix", "tasklist"))
        parent = os.path.dirname(d)
        if parent == d:
            break
        d = parent
    appdata = os.environ.get("APPDATA")
    if appdata:
        cand = os.path.join(appdata, "reasonix", "global-workspace", ".reasonix", "tasklist")
        if os.path.isdir(os.path.dirname(os.path.dirname(cand))):
            return os.path.normpath(cand)
    return os.path.normpath(os.path.join(HERE, ".."))


TLDIR = _default_tldir()
DB_PATH = os.path.normpath(os.environ.get("TL_DB") or os.path.join(TLDIR, "tasklist.db"))
XLSX_PATH = os.path.join(TLDIR, "tasklist.xlsx")
HTML_PATH = os.path.join(TLDIR, "tasklist.html")
DEFAULT_PORT = int(os.environ.get("TL_PORT") or 8760)
# 备份保留份数（用户 2026-10-07 定：滚动 5 份）。db 与 SQL dump 都放 _backup-*/，均不进 git。
BACKUP_KEEP = int(os.environ.get("TL_BACKUP_KEEP") or 5)
# 变更日志：一行一次变更，用于追溯「谁在何时改了什么」（1746 Q2 起随数据目录
# 迁 .reasonix/tasklist、脱离 git；旧行为下仍可被 tl commit 提交）。
# tl2190②③：CLAIM_PATH / CHANGELOG 不再钉死 TLDIR——由下方 _derive_paths()
# 锚定 **db 所在目录**（20261212 用户裁定「claims 台账应该要跟着 db 走，不能是
# 全局」）。默认全局库时 dirname(DB_PATH)==TLDIR，派生结果与旧版逐字一致。
CLAIM_PATH = os.path.join(TLDIR, ".claimed-ids.json")
CHANGELOG = os.path.join(TLDIR, "changelog.tsv")


def _derive_paths():
    """tl2190②③：号段台账（.claimed-ids.json）与 changelog.tsv 锚定 db 所在目录。

    --db / --dir / TL_DB 换库即换独立号段与独立日志，多项目互不串台——新项目库
    首任务 num=1（旧版全局台账 max+1，实测新库首件拿 1921 的根因修点）；
    doctor 占号 warn 只对本库台账核对，不再跨库报全局孤儿号。
    既有全局 changelog 文件不迁移（non-goal）；旧文件留在原目录继续可读。"""
    global CLAIM_PATH, CHANGELOG
    db_dir = os.path.dirname(DB_PATH) or "."
    CLAIM_PATH = os.path.join(db_dir, ".claimed-ids.json")
    CHANGELOG = os.path.join(db_dir, "changelog.tsv")


def _tl_home() -> str:
    """tl2190②③：当前库的数据根（db 所在目录）。号段台账/changelog/滚动备份/
    doctor git 体检/commit 全部以它为锚（默认全局库与 --dir 用法下 == TLDIR，
    逐字回归；仅 --db 单独换库时随库走，消除「数据文件双锚点」混放同族问题）。"""
    return os.path.dirname(DB_PATH) or "."


_derive_paths()

# 状态枚举（8 态，与 tasklist_db.py 的七态对齐全 + verified 为用户口径的「关闭」）
STATUSES = ["pending", "in_progress", "partial", "watching", "blocked", "done", "verified", "cancelled"]
CN = {"pending": "待做", "in_progress": "进行中", "partial": "部分完成", "watching": "观察中",
      "blocked": "阻塞", "done": "已完成", "verified": "已验证(关闭)", "cancelled": "已取消"}
FILL = {"pending": "FFFFFF", "in_progress": "DDEBF7", "partial": "FFF2CC", "watching": "E2EFDA",
        "blocked": "FCE4E4", "done": "F2F2F2", "verified": "D9E1F2", "cancelled": "E7E6E6"}
# sync 回写白名单：只有这些列允许从 xlsx 改回 DB（防 Excel 格式噪声污染）。
# tl2420：target_pack（目标版本）刻意不进白名单——排期单写源=面板/tl.py；xlsx 里
# 的「目标版本」列是只读展示位（cmd_sync 按列名索引白名单列，多出的展示列零触碰）。
SYNC_COLS = ["status", "prio_mark", "domain", "title"]

sys.path.insert(0, HERE)
import _tl_lock  # noqa: E402


def _ensure_dir_override(a):
    """命令行 --dir / --db 覆盖环境变量（参数化：任何路径都可指定）。"""
    global TLDIR, DB_PATH, XLSX_PATH, HTML_PATH
    d = getattr(a, "dir", None)
    if d:
        TLDIR = os.path.normpath(d)
        DB_PATH = os.path.normpath(getattr(a, "db", None) or os.path.join(TLDIR, "tasklist.db"))
        XLSX_PATH = os.path.join(TLDIR, "tasklist.xlsx")
        HTML_PATH = os.path.join(TLDIR, "tasklist.html")
    elif getattr(a, "db", None):
        DB_PATH = os.path.normpath(a.db)
    _derive_paths()  # tl2190②③：claims/changelog 随 db 所在目录（--db 单独换库同样生效）


def _log_change(num, field, old, new):
    """追加一行变更日志（TSV，进 git）。失败不影响主操作。"""
    import datetime as _dt
    try:
        newfile = not os.path.exists(CHANGELOG)
        with open(CHANGELOG, "a", encoding="utf-8", newline="\n") as f:
            if newfile:
                f.write("# time\tnum\tfield\told\tnew\n")
            f.write("%s\t%d\t%s\t%s\t%s\n" % (
                _dt.datetime.now().strftime("%Y-%m-%dT%H:%M:%S"), num, field,
                str(old if old is not None else "").replace("\t", " ").replace("\n", " ")[:200],
                str(new if new is not None else "").replace("\t", " ").replace("\n", " ")[:200]))
    except Exception:
        pass


def conn(write: bool = False):
    if write:
        _tl_lock.acquire("tl.py")
        # 1746 Q2 首任务懒创建：写路径（add/set/…）遇新目录先建——项目级
        # tasklist 首次落任务时在 <项目根>/.reasonix/tasklist/ 自动开库；
        # 读路径不建（不存在即报错，空库状态只由真实首建产生）。
        parent = os.path.dirname(DB_PATH)
        if parent and not os.path.isdir(parent):
            os.makedirs(parent, exist_ok=True)
    c = sqlite3.connect(DB_PATH)
    c.row_factory = sqlite3.Row
    if write and not _table_exists(c):
        # 新库补最小 schema（CREATE IF NOT EXISTS 幂等；无 DROP——绝不动既有
        # 数据。列集与 tasklist_db.py SCHEMA 对齐，tl.py 只读写 tasks 表）。
        c.executescript(_MIN_SCHEMA)
        c.commit()
    if write:
        # tl2420：已有库的 target_pack 列 / versions 表幂等升级（加法式；
        # 旧库首次走任一写命令自动补齐，读路径不升级、用 _has_target_pack 降级）。
        _ensure_target_schema(c)
        c.commit()
    return c


def _table_exists(c) -> bool:
    row = c.execute(
        "SELECT name FROM sqlite_master WHERE type='table' AND name='tasks'"
    ).fetchone()
    return row is not None


_MIN_SCHEMA = """
CREATE TABLE IF NOT EXISTS tasks (
  num             INTEGER PRIMARY KEY,
  title           TEXT NOT NULL,
  status          TEXT NOT NULL,
  domain          TEXT,
  priority        TEXT,
  prio_mark       TEXT,
  created_at      TEXT,
  done_at         TEXT,
  leftover        TEXT,
  watching_since  TEXT,
  watch_days      INTEGER,
  watch_until     TEXT,
  block_reason    TEXT,
  group_tag       TEXT,
  deps            TEXT,
  upstream_ref    TEXT,
  commit_ref      TEXT,
  report_path     TEXT,
  is_experimental INTEGER DEFAULT 0,
  source_file     TEXT,
  line            INTEGER,
  dup_files       TEXT,
  target_pack     INTEGER,
  body            TEXT,
  scanned_at      TEXT
);
CREATE TABLE IF NOT EXISTS versions (
  pack         INTEGER PRIMARY KEY,             -- 包号，如 167（tl2420：147 起）
  version      TEXT,                            -- 出包后填（如 1.38.3-20261222-2020）；未出包为空
  release_date TEXT,                            -- YYYY-MM-DD；未出包为空
  status       TEXT NOT NULL DEFAULT 'planned', -- planned / released / void
  note         TEXT                             -- 极简状态备注（装机验证中/热修等；细节在出包台账）
);
CREATE INDEX IF NOT EXISTS idx_status ON tasks(status);
CREATE INDEX IF NOT EXISTS idx_domain ON tasks(domain);
CREATE INDEX IF NOT EXISTS idx_prio   ON tasks(priority);
"""

# tl2420：versions 状态枚举（planned=未出包可排 / released=已出包锁定 / void=作废）
VERSION_STATUSES = ["planned", "released", "void"]

_TARGET_UNSET = object()   # --target 未传（哨兵，区分「未传」与「clear 清空」）
_TARGET_CLEAR = object()   # --target clear/none/0 → target_pack = NULL（未排期）


def _ensure_target_schema(c):
    """tl2420 schema 升级（幂等加法式，重复跑不炸不动既有数据）：
    已有库缺 target_pack 列 → ALTER ADD；缺 versions 表 → CREATE IF NOT EXISTS。
    写路径（conn(write=True)）统一调用——旧库首次走任一写命令即自动升级，
    Go 写通道（tl set --target）因此不依赖「先跑 migrate-target」；读路径不
    自动升级（读不写），读侧用 _has_target_pack 探测降级。"""
    cols = {r[1] for r in c.execute("PRAGMA table_info(tasks)").fetchall()}
    if cols and "target_pack" not in cols:
        c.execute("ALTER TABLE tasks ADD COLUMN target_pack INTEGER")
    c.execute("""CREATE TABLE IF NOT EXISTS versions (
      pack         INTEGER PRIMARY KEY,
      version      TEXT,
      release_date TEXT,
      status       TEXT NOT NULL DEFAULT 'planned',
      note         TEXT
    )""")


def _has_target_pack(c) -> bool:
    """读路径列探测：旧库（未迁移）False——调用方按「全部未排期」降级。"""
    try:
        cols = {r[1] for r in c.execute("PRAGMA table_info(tasks)").fetchall()}
        return "target_pack" in cols
    except sqlite3.Error:
        return False


def _has_versions(c) -> bool:
    row = c.execute("SELECT name FROM sqlite_master WHERE type='table' AND name='versions'").fetchone()
    return row is not None


def _parse_target_arg(raw):
    """--target 实参解析：None=未传（_TARGET_UNSET）；'clear'/'none'/'0'（大小写
    不敏感）=清空未排期（_TARGET_CLEAR）；其余必须为正整数包号，非法即报错退出。"""
    if raw is None:
        return _TARGET_UNSET
    s = str(raw).strip().lower()
    if s in ("clear", "none", "0", ""):
        return _TARGET_CLEAR
    if not s.isdigit():
        print("错误：--target 须为包号正整数、或 clear/none/0（清空未排期）；收到 %r" % raw, file=sys.stderr)
        raise SystemExit(1)
    return int(s)


def _norm_target_value(c, spec, old_tp):
    """把 _parse_target_arg 的结果校验并归一为可写入的 target_pack 值（int 或 None）。
    校验链（tl2420 验收 2/6）：①包须在 versions 表；②出包锁定**双向**——目标包
    released=拒新排/改入，来源包 released=拒改走/清空（防回写历史；验收2 字面
    「lock 167 后 set <167件> --target 168 被拒」即②方向）；同值写回放行（幂等
    无变化）。勘误区路径=先 `tl version set <包> --status planned` 解锁再改
    （changelog 全程留痕）。"""
    if spec is _TARGET_CLEAR:
        if old_tp:
            vold = c.execute("SELECT status FROM versions WHERE pack=?", (old_tp,)).fetchone()
            if vold and (vold["status"] or "") == "released":
                print("错误：任务当前目标包 %d 已出包（released），清空/改走被拒——出包后 target 锁定"
                      "防回写历史；确需勘误先 `tl version set %d --status planned`（须有正当理由并留痕）"
                      % (old_tp, old_tp), file=sys.stderr)
                raise SystemExit(1)
        return None
    if not isinstance(spec, int):
        return None
    if not _has_versions(c):
        print("错误：本库尚无版本登记表（versions），请先用 `tl doctor` 核对数据根与库结构",
              file=sys.stderr)
        raise SystemExit(1)
    vrow = c.execute("SELECT status, version FROM versions WHERE pack=?", (spec,)).fetchone()
    if not vrow:
        packs = [int(r["pack"]) for r in c.execute("SELECT pack FROM versions ORDER BY pack DESC").fetchall()]
        print("错误：包 %d 不在版本登记表（versions）——现有包号：%s；新增包用 `tl version add %d`"
              % (spec, (", ".join(str(p) for p in packs[:16]) + ("…" if len(packs) > 16 else "")) or "（空）", spec),
              file=sys.stderr)
        raise SystemExit(1)
    if old_tp is not None and old_tp == spec:
        return spec  # 原值不动（含 released 包上把 target 写回同值——视为无变化，放行）
    # ②来源包锁定：从 released 包改走/换包也拒（双向锁）
    if old_tp:
        vold = c.execute("SELECT status FROM versions WHERE pack=?", (old_tp,)).fetchone()
        if vold and (vold["status"] or "") == "released":
            print("错误：任务当前目标包 %d 已出包（released），改走 %d 被拒——出包后 target 锁定"
                  "防回写历史；确需勘误/返修改排先 `tl version set %d --status planned` 解锁"
                  "（须有正当理由并留痕）" % (old_tp, spec, old_tp), file=sys.stderr)
            raise SystemExit(1)
    if (vrow["status"] or "") == "released":
        hint = vrow["version"] or "（版本号未填）"
        print("错误：包 %d 已出包（released，%s），禁止改排/新排任务——出包后 target 锁定防回写历史；"
              "确需勘误先 `tl version set %d --status planned`（须有正当理由并留痕）" % (spec, hint, spec),
              file=sys.stderr)
        raise SystemExit(1)
    return spec


def close(c, write: bool = False):
    c.close()
    if write:
        _tl_lock.release()


# ---------------- 取号 ----------------

def load_claims() -> dict:
    if not os.path.exists(CLAIM_PATH):
        return {}
    try:
        return {int(k): str(v) for k, v in json.loads(open(CLAIM_PATH, encoding="utf-8").read()).items()}
    except Exception:
        return {}


def save_claims(claims: dict):
    with open(CLAIM_PATH, "w", encoding="utf-8") as f:
        json.dump({str(k): v for k, v in sorted(claims.items())}, f, ensure_ascii=False, indent=1)


def cmd_next(a) -> int:
    import datetime as _dt
    c = conn(write=True)
    try:
        row = c.execute("SELECT MAX(num) AS m FROM tasks").fetchone()
        db_max = int(row["m"] or 0)
        claims = load_claims()
        if a.release is not None:
            if a.release in claims:
                del claims[a.release]; save_claims(claims)
                print("released: 任务 %d (claim removed)" % a.release)
            else:
                print("任务 %d was not claimed; nothing to release" % a.release)
            return 0
        highest = max(db_max, max(claims) if claims else 0)
        nxt = highest + 1
        if a.peek:
            print("highest used: %d\nnext available: %d (peek - NOT claimed)" % (highest, nxt))
            print("⚠ peek 不占坑：查询与 add 之间号可能被其他写者取走；要锁定请去掉 --peek（默认即占坑）", file=sys.stderr)
        else:
            claims[nxt] = _dt.datetime.now(_dt.timezone.utc).isoformat(timespec="seconds")
            save_claims(claims)
            print("highest used: %d" % highest)
            print("next available: %d (CLAIMED - 用 `tl add` 建任务，误占用 --release %d 释放)" % (nxt, nxt))
        pending = sorted(n for n in claims if not c.execute("SELECT 1 FROM tasks WHERE num=?", (n,)).fetchone())
        if pending:
            print("claimed but not yet in DB: %s" % ", ".join("任务 %d" % n for n in pending[:8]), file=sys.stderr)
        return 0
    finally:
        close(c, write=True)


# ---------------- 建任务 ----------------

def cmd_edit(a) -> int:
    """改正文/标题/领域/优先级/编号（body 支持 --body-file 读文件，避免 shell 反引号/引号问题；
    --renum 改号：事务内改 num+查重校验+changelog 留痕，撞已有号/预占号直接拒绝——tl2190⑧）"""
    c = conn(write=True)
    try:
        r = c.execute("SELECT * FROM tasks WHERE num=?", (a.num,)).fetchone()
        if not r:
            print("错误：任务 %d 不存在" % a.num, file=sys.stderr)
            return 1
        sets, vals, shown = [], [], []
        if a.title is not None:
            sets.append("title=?"); vals.append(a.title.strip()); shown.append("title")
        if a.domain is not None:
            sets.append("domain=?"); vals.append(a.domain); shown.append("domain")
        if a.prio is not None:
            a.prio = _norm_prio(a.prio)
            sets.append("priority=?"); vals.append(a.prio)
            sets.append("prio_mark=?"); vals.append(a.prio)
            shown.append("priority")
        new_body = None
        if a.body_file:
            if not os.path.exists(a.body_file):
                print("错误：正文文件不存在 %s" % a.body_file, file=sys.stderr)
                return 1
            new_body = open(a.body_file, encoding="utf-8").read()
        elif a.body is not None:
            new_body = a.body
        if new_body is not None:
            sets.append("body=?"); vals.append(new_body); shown.append("body(%d 字符)" % len(new_body))
        # tl2190⑧：改号（查重校验在任何 UPDATE 之前，拒绝即零副作用）
        new_num = getattr(a, "renum", None)
        if new_num is not None:
            if new_num == a.num:
                print("错误：--renum 新旧编号相同（%d），无事可做" % a.num, file=sys.stderr)
                return 1
            hit = c.execute("SELECT title FROM tasks WHERE num=?", (new_num,)).fetchone()
            if hit:
                print("错误：改号拒绝——编号 %d 已被任务「%s」占用" % (new_num, (hit["title"] or "")[:40]),
                      file=sys.stderr)
                return 1
            if new_num in load_claims():
                print("错误：改号拒绝——编号 %d 已被 `tl next` 预占（本库 claim 台账）；确要占用先 "
                      "`tl next --release %d`" % (new_num, new_num), file=sys.stderr)
                return 1
            shown.append("num:%d->%d" % (a.num, new_num))
        if not sets and new_num is None:
            print("错误：没给任何要改的字段（--title / --domain / --prio / --body / --body-file / --renum）",
                  file=sys.stderr)
            return 1
        # 同一事务：改号与字段更新一次 commit（任一失败整体不落库）
        if new_num is not None:
            c.execute("UPDATE tasks SET num=? WHERE num=?", (new_num, a.num))
        if sets:
            vals.append(new_num if new_num is not None else a.num)
            c.execute("UPDATE tasks SET %s WHERE num=?" % ",".join(sets), vals)
        c.commit()
        if new_num is not None:
            claims = load_claims()
            if a.num in claims:  # 旧号若残留预占台账，随改号释放（号已空出可复用）
                del claims[a.num]
                save_claims(claims)
            _log_change(a.num, "renum", str(a.num), "改号 -> %d" % new_num)
        field_shown = [x for x in shown if not str(x).startswith("num:")]
        if field_shown:
            _log_change(new_num if new_num is not None else a.num, "edit", "",
                        "改了 " + ", ".join(str(x) for x in field_shown))
        print("updated: 任务 %s  已改 %s" % (("%d->%d" % (a.num, new_num)) if new_num is not None
                                             else str(a.num), ", ".join(str(x) for x in shown)))
        print("  => 提示：用 `tl export` 刷新视图")
        return 0
    finally:
        close(c, write=True)


def _norm_prio(p):
    """优先级规范化（20261125 用户令）：只收 P0/P1/P2/P3；兼容历史符号输入
    （🟡→P2 / 🔴→P1 / ⚪→P3），大小写与空格容错，非法值直接报错退出。"""
    if p is None:
        return None
    s = str(p).strip().upper().replace(" ", "")
    if s == "":
        return ""
    for k, v in (("🟡", "P2"), ("⚠", "P2"), ("🔴", "P1"), ("❗", "P1"), ("⚪", "P3"), ("🟢", "P3")):
        if k in s:
            s = v
            break
    if s in ("P0", "P1", "P2", "P3"):
        return s
    print("错误：优先级须为 P0/P1/P2/P3（收到 %r）" % p, file=sys.stderr)
    raise SystemExit(1)


# ---------------- tl2269 add 召回式查重（记忆召回式：词法+BM25，仅提示不拦截） ----------------
# 同构移植 internal/retrieval/bm25.go（memory recall 本体=纯 BM25 词法零模型）：
# CJK bigram 分词 + SQL LIKE 预筛候选 + BM25 打分；top-N 相关件附在 add 返回值 stdout
# （agent 必读面，非 stderr）。是否重复由 agent/人判（改用旧件/合并/继续新建）；
# 本机制不拦写入、不改 db 状态机（tl2269 non-goals）。
RECALL_TOP_N = int(os.environ.get("TL_RECALL_N") or 3)                  # top-N 条数（验收口径 top3）
RECALL_MIN_SCORE = float(os.environ.get("TL_RECALL_MIN_SCORE") or 1.5)  # 绝对地板（配合稀有词门/证据门/相对截断防噪声）
RECALL_REL_RATIO = float(os.environ.get("TL_RECALL_RATIO") or 0.30)     # 相对截断：<top×ratio 的弱相关丢弃（同 bm25.go KeepTopRelativeScore）
RECALL_RARE_RATIO = 0.02  # 稀有词判据：df ≤ max(3, 2%×N) 才算有效命中（防 df 大的常用词凑分噪声）
RECALL_MIN_TERMS = int(os.environ.get("TL_RECALL_MIN_TERMS") or 4)      # 证据强度门：纯直引命中≥4 枚才算数（CJK bigram 碎片化，单枚稀有=巧合）
RECALL_TITLE_W = 2.0    # title 命中权重（立项意图最浓缩面）
RECALL_BODY_W = 1.0     # body 命中权重
RECALL_IDENT_W = 3.0    # 标识符（端点/错误码/文件名）高权重倍率（tl2269：硬门作废后高权重词保留）
RECALL_QUERY_BODY_CHARS = 800   # 查询侧取正文前 N 字符（防超长正文稀释标题意图）
RECALL_QUERY_TERM_CAP = 40      # 查询词上限（title 词优先；预算=body LIKE 全表扫是召回主耗时）
RECALL_DOC_BODY_CHARS = 2000    # 候选侧参与打分的正文长度上限（界最坏成本）

# 跨语言同义/别名词组（tl2269 可维护数据结构）。口径：一行一组；查询侧命中组内任一成员，
# 其余成员的 token 以 0.8 折算参与召回（显示为 词≈）；只收「确认同义」，宁缺勿滥（误召回伤信任）。
SYNONYM_GROUPS = [
    ("接管", "remote", "远程控制", "takeover"),          # tl2222 判例（接管语义 vs 远程打字机）
    ("分组", "group", "groups", "projectgroups"),        # tl2265/2266/2268 判例（GET /tabs 缺 group）
    ("贴底", "scroll-follow", "滚动跟随", "跟随滚动"),    # 滚动回弹/贴底补偿族判例
]

_CJK_RANGES = (
    (0x3400, 0x4DBF), (0x4E00, 0x9FFF),      # Han（含扩展A）
    (0x3040, 0x309F), (0x30A0, 0x30FF),      # Hiragana / Katakana
    (0xAC00, 0xD7AF), (0x1100, 0x11FF),      # Hangul
    (0xF900, 0xFAFF), (0x20000, 0x2A6DF),    # 兼容表意 / 扩展B
)


def _is_cjk(ch):
    o = ord(ch)
    return any(lo <= o <= hi for lo, hi in _CJK_RANGES)


def _tokens(s):
    """bm25.go Tokens 的 Python 移植：CJK 串切重叠 bigram（孤字保留为单词），
    拉丁字母/数字/下划线连成小写词。"""
    out, buf = [], []
    prev, cjk_run = "", 0

    def _flush():
        if buf:
            out.append("".join(buf).lower())
            del buf[:]

    def _end_cjk():
        nonlocal cjk_run
        if cjk_run == 1:
            out.append(prev)
        cjk_run = 0

    for ch in s:
        if _is_cjk(ch):
            _flush()
            if cjk_run > 0:
                out.append(prev + ch)
            prev, cjk_run = ch, cjk_run + 1
        elif ch.isalnum() or ch == "_":
            _end_cjk()
            buf.append(ch.lower())
        else:
            _flush()
            _end_cjk()
    _flush()
    _end_cjk()
    return out


def _unique(seq):
    seen, out = set(), []
    for x in seq:
        if x and x not in seen:
            seen.add(x)
            out.append(x)
    return out


# 标识符（打分高权重词，显示为 词*）：HTTP 动词、3 位错误码、带扩展名文件名。
# 注意：大小写敏感（开 IGNORECASE 会把英文正文里的 get/post 误当 HTTP 动词）。
_IDENT_RE = re.compile(
    r"\b(?:GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS)\b"
    r"|\b\d{3}\b"
    r"|\b[\w\-]+\.(?:go|py|ts|tsx|js|mjs|json|md|ya?ml|toml|sql|css|html|rs|sh)\b")


def _like_pat(p):
    """LIKE 模式转义（%/_/\\），配 ESCAPE '\\' 使用——token 含 _ 时裸 LIKE 会误配。"""
    return "%" + p.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_") + "%"


def _expand_synonyms(q_terms):
    """同义词组展开：查询词命中组内任一成员 → 其余成员的 token 以别名身份并入查询。"""
    extra = []
    for grp in SYNONYM_GROUPS:
        grp_tokens = _tokens(" ".join(grp))
        if any(t in q_terms for t in grp_tokens):
            extra += [t for t in grp_tokens if t not in q_terms]
    return _unique(extra)


def _recall_related(c, title, body):
    """tl2269 机制 A：对库内全件做词法召回，返回 top-N 相关件。

    返回 [{num,title,status,score,matched}]；matched=[(词, kind)]，kind:
    'hit' 直引 / 'alias' 别名(≈) / 'ident' 标识符(*)。只读不写库；任何异常
    降级为 []（不阻塞立项主流程）并向 stderr 留一行警示（禁静默）。
    """
    try:
        n_rows = int(c.execute("SELECT COUNT(*) FROM tasks").fetchone()[0])
        if n_rows <= 0:
            return []
        t_title = _tokens(title or "")
        t_body = _tokens((body or "")[:RECALL_QUERY_BODY_CHARS])
        q_terms = _unique(t_title + t_body)[:RECALL_QUERY_TERM_CAP]
        if not q_terms:
            return []
        alias_terms = _expand_synonyms(q_terms)[:RECALL_QUERY_TERM_CAP]
        q_raw = (title or "") + " " + (body or "")[:RECALL_QUERY_BODY_CHARS]
        idents = _unique(m.lower() for m in _IDENT_RE.findall(q_raw))[:20]

        # 预筛：任一查询词/别名/标识符在 title 或 body 子串命中才进入打分（界候选量）
        pats = q_terms + alias_terms + idents
        conds, vals = [], []
        for p in pats:
            like = _like_pat(p)
            conds.append("(title LIKE ? ESCAPE '\\' OR body LIKE ? ESCAPE '\\')")
            vals += [like, like]
        cands = c.execute("SELECT num,title,status,body FROM tasks WHERE " + " OR ".join(conds),
                          vals).fetchall()
        if not cands:
            return []

        # 语料统计：N + 平均文档长（与候选侧 doclen 同式：加权字符数/2.5）
        row_avg = c.execute(
            "SELECT AVG(%f * LENGTH(COALESCE(title,'')) + %f * MIN(LENGTH(COALESCE(body,'')), %d)) "
            "FROM tasks" % (RECALL_TITLE_W, RECALL_BODY_W, RECALL_DOC_BODY_CHARS)).fetchone()[0]
        avglen = max((row_avg or 0) / 2.5, 1.0)

        # df 只查「命中过至少一个候选」的词（未命中的词贡献恒 0，不必查）
        texts = []  # (tok_counts_title, tok_counts_body, raw_lower, title_len, body_len)
        for r in cands:
            ct = _tokens(r["title"] or "")
            cb = _tokens((r["body"] or "")[:RECALL_DOC_BODY_CHARS])
            texts.append((_counts(ct), _counts(cb),
                          ((r["title"] or "") + "\n" + (r["body"] or "")).lower(),
                          len(r["title"] or ""), len(r["body"] or "")))

        K1, B = 1.2, 0.75  # 同 bm25.go
        scored = []
        rare_cap = max(3.0, RECALL_RARE_RATIO * n_rows)
        need_df = _unique(q_terms + alias_terms + idents)
        df_map = {}
        for term in need_df:
            if not any(term in tc or term in bc or (term in idents and term in raw)
                       for tc, bc, raw, _tl, _bl in texts):
                continue
            like = _like_pat(term)
            df_map[term] = int(c.execute(
                "SELECT COUNT(*) FROM tasks WHERE title LIKE ? ESCAPE '\\' OR body LIKE ? ESCAPE '\\'",
                (like, like)).fetchone()[0])

        for i, r in enumerate(cands):
            tc, bc, raw, tlen, blen = texts[i]
            t_raw = (r["title"] or "").lower()
            doclen = (RECALL_TITLE_W * tlen + RECALL_BODY_W * blen) / 2.5
            score, matched = 0.0, []
            for term in need_df:
                df = df_map.get(term)
                if not df:
                    continue
                kind, w = "hit", 1.0
                if term in idents:
                    kind, w = "ident", RECALL_IDENT_W
                    tf = min(raw.count(term), 3)
                    in_title = term in t_raw
                else:
                    tf_title, tf_body = tc.get(term, 0), bc.get(term, 0)
                    tf = RECALL_TITLE_W * tf_title + RECALL_BODY_W * tf_body
                    if tf <= 0:
                        continue
                    if term in alias_terms:
                        kind, w = "alias", 0.8
                    tf = min(tf, 8.0)
                    in_title = tf_title > 0
                idf = math.log(1 + (n_rows - df + 0.5) / (df + 0.5))
                contrib = w * idf * (tf * (K1 + 1)) / (tf + K1 * (1 - B + B * doclen / avglen))
                score += contrib
                matched.append((term, kind, contrib, df, in_title))
            # 展示门（四重防噪声）：①绝对地板 ②稀有词有效命中（防 df 大的常用词凑分）
            # ③标题接触——候选标题须命中至少 1 枚查询词（标题=立项意图；纯正文巧合
            # 多为引用式弱相关，不是同题）④证据强度——纯直引命中须 ≥RECALL_MIN_TERMS
            # 枚（CJK bigram 天然碎片化，单枚稀有 bigram 巧合无语义）；别名（人工维护
            # =高精度）与 df≤rare_cap 的稀有标识符（如错误码 501）可单独作证据。
            if matched and score >= RECALL_MIN_SCORE:
                has_rare = has_alias = has_rare_ident = has_title_hit = False
                for _t, k, _c, df, t_hit in matched:
                    if df <= rare_cap:
                        has_rare = True
                        if k == "ident":
                            has_rare_ident = True
                    if k == "alias":
                        has_alias = True
                    if t_hit:
                        has_title_hit = True
                if (has_rare and has_title_hit
                        and (len(matched) >= RECALL_MIN_TERMS or has_alias or has_rare_ident)):
                    matched.sort(key=lambda x: -x[2])
                    scored.append({"num": r["num"], "title": r["title"], "status": r["status"],
                                   "score": score,
                                   "matched": [(t, k) for t, k, _c, _df, _h in matched[:4]]})
        scored.sort(key=lambda x: -x["score"])
        if scored:  # 相对截断（同 bm25.go KeepTopRelativeScore）：强 top 在场时弱尾随丢弃
            cut = scored[0]["score"] * RECALL_REL_RATIO
            scored = [s for s in scored if s["score"] >= cut]
        return scored[:RECALL_TOP_N]
    except Exception as e:  # 召回是提示面：失败降级不阻塞立项，但必须留痕（禁静默）
        try:
            sys.stderr.write("recall skipped: %r\n" % e)
        except Exception:
            pass
        return []


def _print_recall(recall):
    if not recall:
        return
    print("—— 相关历史任务 top%d（tl2269 召回式查重：仅提示不拦截；重复请改用旧件/合并/继续新建）——"
          % len(recall))
    for r in recall:
        hits = " ".join(t + ("" if k == "hit" else "≈" if k == "alias" else "*")
                        for t, k in r["matched"])
        print("  #%d [%s] %s" % (r["num"], CN.get(r["status"], r["status"]),
                                 (r["title"] or "")[:60]))
        print("      命中: %s   score=%.1f" % (hits, r["score"]))


def _counts(seq):
    d = {}
    for x in seq:
        d[x] = d.get(x, 0) + 1
    return d


def cmd_add(a) -> int:
    c = conn(write=True)
    try:
        # tl1400 撞号事故修：自动取号必须同时算 DB max 与 claim 台账——
        # 只看 DB 会偷走他人 `tl next`（默认占坑）预占的号（该号此时仅在
        # 台账不在 DB，insert 不报错，静默侵占）。
        claims_at_add = load_claims()
        num = a.num
        if num is None:
            db_max = int(c.execute("SELECT MAX(num) AS m FROM tasks").fetchone()["m"] or 0)
            num = max(db_max, max(claims_at_add) if claims_at_add else 0) + 1
        elif num in claims_at_add:
            # 显式 --num 命中预占号 = 消费自己的预占（合法，从台账转正）
            del claims_at_add[num]
            save_claims(claims_at_add)
        if c.execute("SELECT 1 FROM tasks WHERE num=?", (num,)).fetchone():
            print("错误：任务 %d 已存在" % num, file=sys.stderr)
            return 1
        prio = _norm_prio(a.prio)
        body = a.body or ""
        if getattr(a, "body_file", None):  # tl2190①：add 补 --body-file（与 edit 同口径；>8KB 长文必用）
            if not os.path.exists(a.body_file):
                print("错误：正文文件不存在 %s" % a.body_file, file=sys.stderr)
                return 1
            body = open(a.body_file, encoding="utf-8").read()
        title = a.title.strip()
        recall = _recall_related(c, title, body)  # tl2269：立项即召回相关历史件（只读，在 INSERT 前算，天然排除自身）
        import datetime as _dt
        c.execute(
            "INSERT INTO tasks (num,title,status,domain,priority,prio_mark,created_at,is_experimental,"
            "source_file,body,scanned_at) VALUES (?,?,?,?,?,?,?,?,?,?,datetime('now'))",
            (num, title, a.status, a.domain or "", prio or "", prio or "",
             a.created or _dt.date.today().isoformat(),
             int(bool(a.experimental)), "db", body),
        )
        c.commit()
        _log_change(num, "add", "", "%s [%s] %s" % (title, a.status, a.domain or "-"))
        print("created: 任务 %d [%s] %s" % (num, CN.get(a.status, a.status), title))
        if body:
            print("  正文 %d 字符已写入 DB" % len(body))
        print("  => 提示：用 `tl export` 刷新 xlsx 视图")
        _print_recall(recall)  # tl2269：相关历史任务段附在返回值 stdout（agent 必读面）
        return 0
    finally:
        close(c, write=True)


# ---------------- 改状态 ----------------

def cmd_set(a) -> int:
    st = a.status
    # tl2420：--target（排期）。三者至少一项：status / --note / --target。
    # target-only 时不动 status/commit_ref，只改 target_pack + changelog 留痕；
    # released 包拒改（_norm_target_value 校验链，防回写历史）。
    target_spec = _parse_target_arg(getattr(a, "target", None))
    has_target = target_spec is not _TARGET_UNSET
    note_only = (st is None)
    if note_only and not a.note and not has_target:
        print("错误：至少要给 status，或给 --note / --target 单独补备注或排期", file=sys.stderr)
        return 1
    if not note_only and st not in STATUSES:
        print("错误：未知状态 %r，可选：%s" % (st, " / ".join(STATUSES)), file=sys.stderr)
        return 1
    c = conn(write=True)
    try:
        r = c.execute("SELECT * FROM tasks WHERE num=?", (a.num,)).fetchone()
        if not r:
            print("错误：任务 %d 不存在" % a.num, file=sys.stderr)
            return 1
        # tl2420：target 校验先行（拒绝即零副作用；写路径已由 conn 自动升级，
        # 列必存在，直接读原值做「同值放行」判定）
        new_tp = None
        if has_target:
            old_tp = r["target_pack"]
            new_tp = _norm_target_value(c, target_spec, old_tp)
            if old_tp == new_tp and not a.note and note_only:
                print("任务 %d 的目标版本未变化（%s），无事可做"
                      % (a.num, ("未排期" if new_tp is None else "包%d" % new_tp)))
                return 0
        if note_only and not has_target:
            # 只补备注：不动 status / done_at，note 落 commit_ref（通用备注位）
            c.execute("UPDATE tasks SET commit_ref=? WHERE num=?", (a.note, a.num))
            c.commit()
            _log_change(a.num, "note", r["commit_ref"] or "", a.note)
            print("updated: 任务 %d  备注已更新（状态保持 %s）" % (a.num, r["status"]))
            print("  note: %s" % a.note[:120])
            return 0
        if note_only and has_target:
            # tl2420：target-only（可带 --note 同笔留痕）
            c.execute("UPDATE tasks SET target_pack=? WHERE num=?", (new_tp, a.num))
            c.commit()
            old_show = "未排期" if r["target_pack"] is None else "包%d" % r["target_pack"]
            new_show = "未排期" if new_tp is None else "包%d" % new_tp
            _log_change(a.num, "target_pack", old_show, new_show)
            print("updated: 任务 %d  目标版本 %s -> %s（状态保持 %s）" % (a.num, old_show, new_show, r["status"]))
            if a.note:
                _log_change(a.num, "note", r["commit_ref"] or "", a.note)
                c.execute("UPDATE tasks SET commit_ref=? WHERE num=?", (a.note, a.num))
                c.commit()
                print("  note: %s" % a.note[:120])
            print("  => 提示：用 `tl export` 刷新视图")
            return 0
        sets, vals = ["status=?"], [st]
        import datetime as _dt
        today = _dt.date.today().isoformat()
        if st in ("done", "verified"):
            sets.append("done_at=?"); vals.append(today)
        else:
            sets.append("done_at=?"); vals.append(None)
        if st == "partial" and a.note:
            sets.append("leftover=?"); vals.append(a.note)
        if st == "blocked" and a.note:
            sets.append("block_reason=?"); vals.append(a.note)
        if st != "blocked":
            # 解除 blocked 时清空历史 block_reason（残留会让 show 显示过时阻塞文案）
            sets.append("block_reason=?"); vals.append(None)
        if st in ("watching",) and a.watch_days:
            sets.append("watching_since=?"); vals.append(today)
            sets.append("watch_days=?"); vals.append(a.watch_days)
        if has_target:
            sets.append("target_pack=?"); vals.append(new_tp)
        if a.note and st in ("partial", "blocked"):
            pass
        elif a.note:
            sets.append("commit_ref=?"); vals.append(a.note)
        vals.append(a.num)
        c.execute("UPDATE tasks SET %s WHERE num=?" % ",".join(sets), vals)
        c.commit()
        _log_change(a.num, "status", r["status"], st + ((" | " + a.note) if a.note else ""))
        if has_target:
            old_show = "未排期" if r["target_pack"] is None else "包%d" % r["target_pack"]
            new_show = "未排期" if new_tp is None else "包%d" % new_tp
            if old_show != new_show:
                _log_change(a.num, "target_pack", old_show, new_show)
                print("  目标版本：%s -> %s" % (old_show, new_show))
        print("updated: 任务 %d  %s -> %s" % (a.num, r["status"], st))
        if a.note:
            print("  note: %s" % a.note[:120])
        print("  => 提示：用 `tl export` 刷新视图")
        return 0
    finally:
        close(c, write=True)


# ---------------- 删除（tl2190⑥ 生命周期族） ----------------

def cmd_del(a) -> int:
    """删除任务：默认软删（status→cancelled，行保留，changelog 留痕）；
    --hard 物理删（行移除，不可逆，changelog 留唯一痕——删除走回收语义同源）。
    误分配号建议优先 `edit --renum` 改号收敛（tl2190⑧），del 留给真不要的件。"""
    c = conn(write=True)
    try:
        r = c.execute("SELECT * FROM tasks WHERE num=?", (a.num,)).fetchone()
        if not r:
            print("错误：任务 %d 不存在" % a.num, file=sys.stderr)
            return 1
        title = r["title"] or ""
        old_st = r["status"]
        if a.hard:
            c.execute("DELETE FROM tasks WHERE num=?", (a.num,))
            c.commit()
            _log_change(a.num, "del", "%s [%s] %s" % (title, old_st, r["domain"] or "-"),
                        "--hard 物理删（行已移除，本行=唯一留痕）")
            print("deleted(hard): 任务 %d 已物理移除（changelog 留痕）" % a.num)
            print("  title: %s" % title[:80])
        else:
            if old_st == "cancelled":
                print("任务 %d 已是 cancelled（软删态），无需重复；要物理删加 --hard" % a.num)
                return 0
            c.execute("UPDATE tasks SET status='cancelled', done_at=NULL, block_reason=NULL WHERE num=?",
                      (a.num,))
            c.commit()
            _log_change(a.num, "del", old_st, "cancelled(软删，行保留)")
            print("deleted(soft): 任务 %d  %s -> cancelled（行保留；物理删加 --hard）" % (a.num, old_st))
        # 号若残留在本库预占台账（误占场景），删除时一并释放
        claims = load_claims()
        if a.num in claims:
            del claims[a.num]
            save_claims(claims)
            print("  同时释放预占台账中的号 %d" % a.num)
        print("  => 提示：用 `tl export` 刷新视图")
        return 0
    finally:
        close(c, write=True)


# ---------------- tl2486：返修次数聚合（单一来源=changelog.tsv，只读）----------------

REWORK_FROM = ("done", "watching")   # 返修入口两类：只有这两态回 in_progress 才计返修
REWORK_TO = "in_progress"
REWORK_HILITE_MIN = 2                # list/看板高亮阈值（<2 不标，噪音控制）


def _rework_stats():
    """tl2486：从 changelog.tsv 聚合每件返修次数（只读，不写库、不在 tasks 表加计数列）。

    口径（任务书 §方案）：field == 'status' 且 old ∈ {done, watching} 且 new 的
    状态位 == 'in_progress'（changelog new 位形如 '<status> | <note>'，取首个
    ' | ' 之前）。其他 status 流转一律不计——pending→in_progress、in_progress→
    in_progress（重复派单）、cancelled/verified/blocked/partial→in_progress，
    以及任何离开 in_progress 的流转；note/edit/target_pack/add/del 行也不计。
    聚合唯一来源就是 changelog status 流转（不在 tasks 表另起计数字段，防双真相源）。
    changelog 缺失/破损行静默跳过，不抛异常——展示增强不得成为读路径失败源。
    返回 (counts, breakdown)：counts={num: 总次数}；breakdown={num: (done→in_progress 数, watching→in_progress 数)}。
    """
    counts, breakdown = {}, {}
    try:
        if not os.path.exists(CHANGELOG):
            return counts, breakdown
        with open(CHANGELOG, encoding="utf-8", errors="replace") as f:
            for line in f:
                # 快筛（2.5MB 实测 ~10ms）：只有含 status 字段且含 in_progress 的行才可能命中
                if "\tstatus\t" not in line or REWORK_TO not in line:
                    continue
                p = line.rstrip("\n").split("\t")
                if len(p) < 5:
                    continue
                old = p[3].strip()
                if old not in REWORK_FROM:
                    continue
                if p[4].split(" | ", 1)[0].strip() != REWORK_TO:
                    continue
                try:
                    num = int(p[1])
                except ValueError:
                    continue
                d, w = breakdown.get(num, (0, 0))
                if old == "done":
                    d += 1
                else:
                    w += 1
                breakdown[num] = (d, w)
                counts[num] = counts.get(num, 0) + 1
    except OSError:
        return {}, {}
    return counts, breakdown


def _rework_counts():
    """tl2486：{num: 返修次数}（仅 >=1 的件）。"""
    return _rework_stats()[0]


def _rework_badge(count):
    """tl2486：list/看板高亮标记——返修 >=2 次的件才标 🔁N（<2 不标，噪音控制）。"""
    return ("🔁%d" % count) if count >= REWORK_HILITE_MIN else ""


# ---------------- 查询 ----------------

def _fmt(r, cols=("num", "status", "prio_mark", "domain", "title")):
    out = []
    for k in cols:
        v = r[k] if k in r.keys() else ""
        if k == "status":
            v = CN.get(v, v)
        out.append(str(v or ""))
    return out


def cmd_show(a) -> int:
    c = conn()
    try:
        r = c.execute("SELECT * FROM tasks WHERE num=?", (a.num,)).fetchone()
        if not r:
            print("任务 %d 不存在" % a.num, file=sys.stderr)
            return 1
        for k in r.keys():
            v = r[k]
            if v in (None, ""):
                continue
            if k == "status":
                v = "%s (%s)" % (CN.get(v, v), v)
            if k == "body":
                v = "\n" + str(v).strip()
            print("%-14s %s" % (k, v))
            if k == "status":
                # tl2486：返修计数行（紧贴状态显示；唯一来源=changelog.tsv，只读聚合）
                counts, bd = _rework_stats()
                rwn = counts.get(int(r["num"]), 0)
                d, w = bd.get(int(r["num"]), (0, 0))
                badge = ("  " + _rework_badge(rwn)) if rwn >= REWORK_HILITE_MIN else ""
                print("%-14s %d 次（done→in_progress %d + watching→in_progress %d）%s"
                      % ("rework", rwn, d, w, badge))
        # tl2420：目标版本对应的版本登记信息（有值且 versions 表存在时附一行）
        if _has_target_pack(c) and r["target_pack"] and _has_versions(c):
            v = c.execute("SELECT pack, version, release_date, status FROM versions WHERE pack=?",
                          (r["target_pack"],)).fetchone()
            if v:
                print("%-14s 包%d · %s · %s (%s)" % ("target_ver", v["pack"],
                      v["version"] or "版本待定", v["release_date"] or "日期待定", v["status"]))
        return 0
    finally:
        close(c)


def cmd_list(a) -> int:
    c = conn()
    try:
        has_tp = _has_target_pack(c)
        tgt = getattr(a, "target", None)
        if tgt and not has_tp:
            print("错误：本库缺 target_pack 列，请先用 `tl doctor` 核对数据根与库结构。"
                  "不带 --target 的普通列表不受影响", file=sys.stderr)
            return 1
        q, vals = "SELECT * FROM tasks WHERE 1=1", []
        if a.status:
            q += " AND status IN (%s)" % ",".join("?" * len(a.status)); vals += a.status
        if a.domain:
            q += " AND domain LIKE ?"; vals.append("%" + a.domain + "%")
        if a.prio:
            q += " AND prio_mark LIKE ?"; vals.append("%" + a.prio + "%")
        if tgt:  # tl2420：排期筛选（"none"/"unassigned"=未排期；数字=精确包号）
            ts = str(tgt).strip().lower()
            if ts in ("none", "unassigned"):
                q += " AND COALESCE(target_pack,0) = 0"
            elif ts.isdigit():
                q += " AND COALESCE(target_pack,0) = ?"; vals.append(int(ts))
            else:
                print("错误：--target 须为包号数字或 none/unassigned（未排期）；收到 %r" % tgt, file=sys.stderr)
                return 1
        total = c.execute("SELECT COUNT(*) FROM (" + q + ")", vals).fetchone()[0]
        q += " ORDER BY num DESC" + (" LIMIT %d" % a.limit if a.limit else "")
        rows = c.execute(q, vals).fetchall()
        if a.limit and len(rows) < total:
            print("%d/%d 条（已截断——加 --limit %d 看全量）" % (len(rows), total, total))
        else:
            print("%d/%d 条" % (len(rows), total))
        rw = _rework_counts()  # tl2486：返修聚合（单一来源=changelog.tsv，只读）
        for r in rows:
            n, st, pr, dm, ti = _fmt(r)
            badge = _rework_badge(rw.get(int(r["num"]), 0))
            if badge:
                ti = badge + " " + ti  # tl2486：返修≥2 件高亮（<2 不标）
            if has_tp:
                tp = "—" if not r["target_pack"] else "包%d" % r["target_pack"]
                print("  %4s  %-10s %-4s %-16s %-7s %s" % (n, st, pr, dm, tp, ti[:70]))
            else:
                print("  %4s  %-10s %-4s %-16s %s" % (n, st, pr, dm, ti[:70]))
        return 0
    finally:
        close(c)


def cmd_search(a) -> int:
    c = conn()
    try:
        kw = "%" + a.keyword + "%"
        rows = c.execute("SELECT * FROM tasks WHERE title LIKE ? OR body LIKE ? ORDER BY num DESC LIMIT 30",
                         (kw, kw)).fetchall()
        print("%d 条命中「%s」" % (len(rows), a.keyword))
        for r in rows:
            n, st, pr, dm, ti = _fmt(r)
            print("  %4s  %-10s %-4s %-16s %s" % (n, st, pr, dm, ti[:70]))
        return 0
    finally:
        close(c)


def cmd_stats(a) -> int:
    c = conn()
    try:
        print("=== 按状态 ===")
        for r in c.execute("SELECT status, COUNT(*) n FROM tasks GROUP BY status ORDER BY n DESC"):
            print("  %-14s %-12s %d" % (CN.get(r["status"], r["status"]), r["status"], r["n"]))
        print("=== 未完成按领域 ===")
        for r in c.execute("SELECT COALESCE(NULLIF(domain,''),'(未标)') d, COUNT(*) n FROM tasks "
                           "WHERE status NOT IN ('done','verified','cancelled') GROUP BY d ORDER BY n DESC"):
            print("  %-22s %d" % (r["d"], r["n"]))
        print("=== 未完成按优先级 ===")
        for r in c.execute("SELECT COALESCE(NULLIF(prio_mark,''),'(未标)') p, COUNT(*) n FROM tasks "
                           "WHERE status NOT IN ('done','verified','cancelled') GROUP BY p ORDER BY p"):
            print("  %-10s %d" % (r["p"], r["n"]))
        return 0
    finally:
        close(c)


# ---------------- 导出（DB -> 视图）----------------

def clean_title(t):
    """md 标题清洗：剥掉 ✅/🔵 外壳、任务 N（…）包装、状态词前缀。"""
    if not t:
        return ""
    x = str(t).strip()
    x = re.sub(r"^[\s\u2705\U0001F535\U0001F7E1\U0001F534\U0001F7E2\u26AA\u23F8\u23F3\U0001F6A7]*"
               r"任务\s*\d+\s*[（(]?", "", x)
    x = re.sub(r"^[\s\u2705\U0001F535\U0001F7E1\U0001F534\U0001F7E2\u26AA\u23F8\u23F3\U0001F6A7]+", "", x)
    for _ in range(3):
        y = re.sub(r"^[（(\s]*(阻塞|部分完成|观察中|已完成|进行中|待做|取消|暂缓实施|暂缓|验证通过|被取代|结案)"
                   r"[：:，,、\s]*", "", x)
        if y == x:
            break
        x = y
    for _ in range(max(0, x.count("）") - x.count("（"))):
        x = x.replace("）", "", 1)
    for _ in range(max(0, x.count(")") - x.count("("))):
        x = x.replace(")", "", 1)
    return x.strip()


def cmd_export(a) -> int:
    """DB -> xlsx（工作区）+ html（显示面板）。--no-xlsx 只出 html（tl2363：
    看板自动刷新通道——大库实测 xlsx 逐格样式占全量导出 98% 时耗，只出 html
    0.07s vs 全量 5.6~7.2s；两个 no 旗标同给=不产出任何文件，直接拒绝）。"""
    if getattr(a, "no_xlsx", False) and a.no_html:
        print("错误：--no-xlsx 与 --no-html 同给将不产出任何文件", file=sys.stderr)
        return 2

    c = conn()
    rows = [dict(r) for r in c.execute("SELECT * FROM tasks ORDER BY num")]
    close(c)
    todo = [r for r in rows if r["status"] in ("pending", "in_progress", "partial", "watching", "blocked")]
    done = [r for r in rows if r["status"] in ("done", "verified")]
    canc = [r for r in rows if r["status"] == "cancelled"]

    if not getattr(a, "no_xlsx", False):
        _export_xlsx(a, rows, todo, done, canc)
    if a.html:
        _write_html(rows, todo, out_html=None)
    return 0


def _export_xlsx(a, rows, todo, done, canc):
    """xlsx 工作区渲染（tl2363 从 cmd_export 拆出：--no-xlsx 通道跳过整段
    openpyxl 逐格样式构建，行为与原内联段逐字一致）。"""
    from openpyxl import Workbook
    from openpyxl.styles import Font, Alignment, PatternFill, Border, Side
    from openpyxl.utils import get_column_letter

    HDR = PatternFill("solid", fgColor="1F4E78")
    HF = Font(bold=True, color="FFFFFF", size=11)
    thin = Side(style="thin", color="D0D0D0")
    BD = Border(left=thin, right=thin, top=thin, bottom=thin)

    def style(ws, ncol, widths):
        for i in range(1, ncol + 1):
            cl = ws.cell(row=1, column=i)
            cl.fill, cl.font = HDR, HF
            cl.alignment = Alignment(horizontal="center", vertical="center", wrap_text=True)
            cl.border = BD
        ws.freeze_panes = "A2"
        if ws.max_row > 1:
            ws.auto_filter.ref = "A1:%s%d" % (get_column_letter(ncol), ws.max_row)
        for i, w in enumerate(widths, 1):
            ws.column_dimensions[get_column_letter(i)].width = w
        ws.row_dimensions[1].height = 26

    def body(ws, ncol):
        for rr in range(2, ws.max_row + 1):
            st = {v: k for k, v in CN.items()}.get(ws.cell(row=rr, column=2).value, "")
            for cc in range(1, ncol + 1):
                cl = ws.cell(row=rr, column=cc)
                cl.alignment = Alignment(vertical="top", wrap_text=True); cl.border = BD
            if st in FILL:
                ws.cell(row=rr, column=2).fill = PatternFill("solid", fgColor=FILL[st])

    wb = Workbook()
    ws = wb.active; ws.title = "总表"
    # tl2420：加「目标版本」只读展示列（tail；不在 SYNC_COLS——cmd_sync 按列名
    # 索引白名单列，本列改动永不回库）。旧库无 target_pack 列时 dict.get 缺键
    # 返回 None → 显示空，不炸。
    ws.append(["编号", "状态", "优先级", "领域", "标题", "创建", "完成", "提交", "报告", "来源", "目标版本"])
    for r in rows:
        # 596：标题列不再 [:120] 截断——xlsx 的标题会被 `tl sync` 读回比较，
        # 截断版与 DB 全文不等 ⇒ 回写时把截断版写进 DB（历史实测把 539/541/542/113/172 剪短）。
        # Excel 单元格上限 32767 字符，任务标题远够。
        tp = r.get("target_pack")
        ws.append([int(r["num"]), CN.get(r["status"], r["status"]), r.get("prio_mark") or "",
                   r.get("domain") or "", clean_title(r.get("title")), r.get("created_at") or "",
                   r.get("done_at") or "", (r.get("commit_ref") or "")[:40],
                   (r.get("report_path") or "")[:80], (r.get("source_file") or "")[:40],
                   tp or ""])
    style(ws, 11, [7, 10, 8, 15, 62, 11, 11, 18, 38, 22, 10]); body(ws, 11)

    ws2 = wb.create_sheet("待办")
    ws2.append(["编号", "状态", "优先级", "领域", "标题", "创建", "剩余", "阻塞原因", "观察至", "依赖", "目标版本"])
    for r in todo:
        tp = r.get("target_pack")
        ws2.append([int(r["num"]), CN.get(r["status"]), r.get("prio_mark") or "", r.get("domain") or "",
                    clean_title(r.get("title")), r.get("created_at") or "",
                    (r.get("leftover") or "")[:200], (r.get("block_reason") or "")[:160],
                    r.get("watch_until") or "", (r.get("deps") or "")[:60], tp or ""])
    style(ws2, 11, [7, 10, 8, 15, 66, 11, 36, 32, 12, 20, 10]); body(ws2, 11)

    ws3 = wb.create_sheet("已完成(含已验证)")
    ws3.append(["编号", "状态", "领域", "标题", "完成日期", "提交", "报告路径"])
    for r in done:
        ws3.append([int(r["num"]), CN.get(r["status"]), r.get("domain") or "",
                    clean_title(r.get("title")), r.get("done_at") or "",
                    (r.get("commit_ref") or "")[:40], (r.get("report_path") or "")[:80]])
    style(ws3, 7, [7, 12, 15, 70, 12, 18, 44]); body(ws3, 7)

    ws4 = wb.create_sheet("已取消")
    ws4.append(["编号", "领域", "标题", "依据（正文节选）"])
    for r in canc:
        ws4.append([int(r["num"]), r.get("domain") or "", clean_title(r.get("title")), (r.get("body") or "")[:1200]])
    style(ws4, 4, [7, 15, 62, 96]); body(ws4, 4)

    ws5 = wb.create_sheet("统计")
    rr = 1
    from collections import Counter
    ws5.cell(row=rr, column=1, value="按状态").font = Font(bold=True, size=12, color="1F4E78"); rr += 1
    for k, v in Counter(r["status"] for r in rows).most_common():
        ws5.cell(row=rr, column=1, value=CN.get(k, k)); ws5.cell(row=rr, column=2, value=v); rr += 1
    rr += 1
    ws5.cell(row=rr, column=1, value="未完成按领域").font = Font(bold=True, size=12, color="1F4E78"); rr += 1
    for k, v in Counter(r.get("domain") or "(未标)" for r in todo).most_common():
        ws5.cell(row=rr, column=1, value=k); ws5.cell(row=rr, column=2, value=v); rr += 1
    ws5.column_dimensions["A"].width = 30; ws5.column_dimensions["B"].width = 12

    out_x = a.out or XLSX_PATH
    wb.save(out_x)
    print("[xlsx] %s  (%d 行：总 %d / 待办 %d / 已完成 %d / 已取消 %d)"
          % (out_x, len(rows), len(rows), len(todo), len(done), len(canc)))


def _write_html(rows, todo, out_html=None):
    """html = 显示面板（只读、单文件自包含、可离线打开）。"""
    import html as _h
    from collections import Counter
    out = out_html or HTML_PATH
    stat = Counter(r["status"] for r in rows)
    cards = "".join(
        '<div class="card s-%s"><div class="n">%d</div><div class="l">%s</div></div>' % (k, v, CN.get(k, k))
        for k, v in stat.most_common())
    domc = Counter((r.get("domain") or "(未标)") for r in rows)
    total = len(rows) or 1
    dist_rows = "".join(
        '<div class="drow"><span class="dl">%s</span><div class="dtrack"><div style="width:%d%%"></div></div><span class="dn">%d</span></div>'
        % (_h.escape(d), round(v * 100 / total), v) for d, v in domc.most_common())
    dist = '<div class="dist"><h2>领域分布</h2>%s</div>' % dist_rows
    rw = _rework_counts()  # tl2486：返修次数聚合（单一来源=changelog.tsv，只读）
    trs = []
    for r in sorted(rows, key=lambda x: -int(x["num"])):
        st = r["status"]
        rwn = rw.get(int(r["num"]), 0)
        rw_badge = (' <span class="rw" title="返修 %d 次">%s</span>'
                    % (rwn, _h.escape(_rework_badge(rwn)))) if rwn >= REWORK_HILITE_MIN else ""
        trs.append(
            '<tr data-s="%s" data-d="%s" data-rw="%d">'
            '<td class="c">%d%s</td><td><span class="tag t-%s">%s</span></td>'
            '<td class="c">%s</td><td>%s</td><td>%s</td><td class="c">%s</td><td class="c">%s</td></tr>'
            % (_h.escape(st), _h.escape(r.get("domain") or ""), rwn, int(r["num"]), rw_badge, st,
               _h.escape(CN.get(st, st)), _h.escape(r.get("prio_mark") or ""),
               _h.escape(r.get("domain") or ""), _h.escape(clean_title(r.get("title"))),
               _h.escape(r.get("created_at") or ""), _h.escape(r.get("done_at") or "")))
    doms = sorted({(r.get("domain") or "(未标)") for r in rows})
    opts = "".join('<option value="%s">%s</option>' % (_h.escape(d), _h.escape(d)) for d in doms)
    sts = "".join('<option value="%s">%s</option>' % (k, _h.escape(CN[k])) for k in STATUSES)

    doc = u"""<!DOCTYPE html>
<html lang="zh-CN"><head><meta charset="utf-8">
<title>tasklist 显示面板</title>
<style>
:root{--bg:#f4f5f7;--fg:#1c1f23;--muted:#6b7280;--line:#e5e7eb;--card:#fff;--accent:#4f6ef7;--ok:#10b981;--shadow:0 1px 3px rgba(16,24,40,.07),0 1px 2px rgba(16,24,40,.04)}
@media(prefers-color-scheme:dark){:root{--bg:#121417;--fg:#e8eaed;--muted:#9aa0a6;--line:#2a2e33;--card:#1b1e22;--shadow:0 1px 3px rgba(0,0,0,.4)}}
*{box-sizing:border-box}body{margin:0;padding:22px 26px;background:var(--bg);color:var(--fg);
font:14px/1.6 -apple-system,"Segoe UI","Microsoft YaHei",sans-serif}
h1{font-size:21px;margin:0 0 4px}.sub{color:var(--muted);font-size:12px;margin-bottom:16px}
.cards{display:flex;flex-wrap:wrap;gap:10px;margin-bottom:10px}
.card{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:10px 16px 10px 14px;
min-width:96px;box-shadow:var(--shadow);border-left:4px solid var(--accent)}
.card .n{font-size:22px;font-weight:700;line-height:1.15;font-variant-numeric:tabular-nums}.card .l{font-size:11px;color:var(--muted)}
.card.s-done,.card.s-verified{border-left-color:var(--ok)}.card.s-cancelled{border-left-color:#9ca3af}
.card.s-pending{border-left-color:#f59e0b}.card.s-blocked{border-left-color:#ef4444}
.dist{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:12px 16px;margin-bottom:14px;box-shadow:var(--shadow)}
.dist h2{font-size:13px;margin:0 0 8px;color:var(--muted);font-weight:600}
.drow{display:flex;align-items:center;gap:10px;margin:3px 0;font-size:12px}
.dl{width:130px;text-align:right;color:var(--muted);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.dtrack{flex:1;height:10px;background:var(--line);border-radius:99px;overflow:hidden}
.dtrack>div{height:100%;background:linear-gradient(90deg,var(--accent),var(--ok));border-radius:99px}
.dn{width:44px;font-variant-numeric:tabular-nums;font-weight:600}
.bar{display:flex;gap:8px;margin-bottom:12px;flex-wrap:wrap}
input,select{background:var(--card);color:var(--fg);border:1px solid var(--line);
border-radius:8px;padding:8px 12px;font-size:13px;box-shadow:var(--shadow)}
table{width:100%;border-collapse:separate;border-spacing:0;font-size:13px;background:var(--card);
border:1px solid var(--line);border-radius:10px;overflow:hidden;box-shadow:var(--shadow)}
th,td{border-bottom:1px solid var(--line);padding:8px 10px;text-align:left;vertical-align:top}
th{position:sticky;top:0;background:var(--card);font-weight:600;font-size:12px;color:var(--muted);box-shadow:inset 0 -1px 0 var(--line)}
tbody tr:hover{background:color-mix(in srgb,var(--accent) 5%,transparent)}
td.c,th.c{text-align:center;white-space:nowrap}
td:nth-child(2),th:nth-child(2){white-space:nowrap}
td:nth-child(4),th:nth-child(4){white-space:nowrap}
td:nth-child(5){min-width:420px}
.tag{display:inline-block;padding:2px 9px;border-radius:99px;font-size:11px;font-weight:600;border:none}
.t-pending{background:#fef3c7;color:#92400e}.t-in_progress{background:#dbeafe;color:#1e40af}
.t-partial{background:#ede9fe;color:#5b21b6}.t-watching{background:#d1fae5;color:#065f46}
.t-blocked{background:#fee2e2;color:#991b1b}.t-done{background:#e5e7eb;color:#374151}
.t-verified{background:#cffafe;color:#155e75}.t-cancelled{background:#f3f4f6;color:#9ca3af}
.rw{display:inline-block;margin-left:4px;padding:1px 6px;border-radius:99px;font-size:10px;font-weight:700;background:#fef3c7;color:#b45309;vertical-align:middle}
tr[data-s="done"] td,tr[data-s="verified"] td,tr[data-s="cancelled"] td{opacity:.55}
.tabs{display:flex;gap:6px;margin:12px 0 14px;border-bottom:2px solid var(--line)}
.tab{background:none;border:none;border-bottom:3px solid transparent;padding:8px 18px;
font-size:14px;font-weight:600;color:var(--muted);cursor:pointer;border-radius:8px 8px 0 0}
.tab:hover{color:var(--fg);background:color-mix(in srgb,var(--accent) 6%,transparent)}
.tab.active{color:var(--accent);border-bottom-color:var(--accent)}
input[type="date"]{padding:6px 8px}
</style></head><body>
<h1>tasklist 显示面板</h1>
<div class="sub">权威源 = <code>tasklist.db</code>（本页只读，由 <code>tl export</code> 从 DB 渲染；实时版用 <code>tl serve</code>）· 总数=已建任务数；与最大编号的差额=预占空号（<code>tl next</code> 占坑未建+历史跳号），非丢任务</div>
<div class="tabs"><button class="tab active" id="t-ov" onclick="tab('ov')">总览</button><button class="tab" id="t-list" onclick="tab('list')">任务列表</button></div>
<div id="pane-ov">
<div class="cards">__CARDS__</div>
<div class="dist">__DIST__</div>
</div>
<div id="pane-list" hidden>
<div class="bar">
<input id="q" placeholder="搜索标题…" style="flex:1;min-width:200px">
<select id="st"><option value="">全部状态</option>__STS__</select>
<select id="pr"><option value="">全部优先级</option><option value="P0">P0</option><option value="P1">P1</option><option value="P2">P2</option><option value="P3">P3</option><option value="__">未标</option></select>
<select id="dm"><option value="">全部领域</option>__DOMS__</select>
<select id="df"><option value="created_at">创建日期</option><option value="done_at">完成日期</option></select>
<input type="date" id="d1" title="起始日期"><span style="color:var(--muted)">→</span><input type="date" id="d2" title="截止日期">
</div>
<table><thead><tr><th class="c">#</th><th>状态</th><th class="c">优先级</th><th>领域</th>
<th>标题</th><th class="c">创建</th><th class="c">完成</th></tr></thead>
<tbody id="tb">__TRS__</tbody></table>
</div>
<script>
function tab(t){document.getElementById('pane-ov').hidden=(t!=='ov');
document.getElementById('pane-list').hidden=(t!=='list');
document.getElementById('t-ov').classList.toggle('active',t==='ov');
document.getElementById('t-list').classList.toggle('active',t==='list');}
const q=document.getElementById('q'),st=document.getElementById('st'),pr=document.getElementById('pr'),
dm=document.getElementById('dm'),df=document.getElementById('df'),d1=document.getElementById('d1'),d2=document.getElementById('d2'),
tb=document.getElementById('tb'),rows=[...tb.rows];
function f(){const Q=q.value.toLowerCase(),S=st.value,P=pr.value,D=dm.value,F=df.value,A=d1.value,B=d2.value;
for(const r of rows){const t=r.cells[4].textContent.toLowerCase();
let ok=(!Q||t.includes(Q))&&(!S||r.dataset.s===S)&&(!D||r.dataset.d===D);
if(ok&&P) ok=P==='__'?!r.cells[2].textContent.trim():r.cells[2].textContent.trim()===P;
if(ok&&(A||B)){const v=r.cells[F==='created_at'?5:6].textContent.trim();
 if(A&&v&&v<A) ok=false; if(ok&&B&&v&&v>B) ok=false; if(ok&&!v) ok=false;}
r.style.display=ok?'':'none';}}
q.oninput=f;st.onchange=f;pr.onchange=f;dm.onchange=f;df.onchange=f;d1.onchange=f;d2.onchange=f;
</script></body></html>"""
    doc = (doc.replace("__CARDS__", cards).replace("__STS__", sts)
              .replace("__DOMS__", opts).replace("__TRS__", "".join(trs))
              .replace("__DIST__", dist))
    # tl2363：原子落盘（同目录临时文件 + os.replace）——浏览器（或面板「浏览器
    # 打开」）不再可能读到半截文件；写者中途崩掉也只留一个可清理的 .tmp 残件，
    # 不会把旧看板截成坏文件。
    tmp = "%s.%d.tmp" % (out, os.getpid())
    try:
        with open(tmp, "w", encoding="utf-8") as f:
            f.write(doc)
        os.replace(tmp, out)
    except Exception:
        try:
            os.remove(tmp)
        except OSError:
            pass
        raise
    print("[html] %s  (%d 行，只读显示面板)" % (out, len(rows)))


# ---------------- 写后自动刷新看板（tl2363）----------------

# 会改任务数据的子命令（判据：写路径 conn(write=True) 且实际 INSERT/UPDATE/
# DELETE 了 tasks 行）。只取号不改数据的 next（仅动预占台账）与只做 git 提交/
# 滚动备份的 commit 不在名单；sync / clean-titles 的 --dry-run 与 import-md
# 不带 --apply 时零写入，由下方分流排除。
AUTO_BOARD_CMDS = {"add", "set", "edit", "del", "sync", "clean-titles", "restore", "import-md"}


def _auto_board_refresh(a, rc):
    """tl2363：写操作成功后自动刷新看板 html（仅 html，不碰 xlsx）。

    纯优化层（失败模式总纲第九族）：任何异常都不得让写操作失败——整体
    try/except，捕获后向 stderr 打一行明确警告即回，退出码不受影响。
    可用环境变量 TL_NO_AUTO_BOARD=1 关闭（批量脚本逐件写库时免逐笔重绘）。"""
    try:
        if os.environ.get("TL_NO_AUTO_BOARD") == "1":
            return
        if rc != 0 or getattr(a, "cmd", None) not in AUTO_BOARD_CMDS:
            return
        if getattr(a, "dry_run", False):  # sync / clean-titles 只看不写
            return
        if a.cmd == "import-md" and not getattr(a, "apply", False):
            return
        board_dir = os.path.dirname(HTML_PATH) or "."
        db_dir = os.path.dirname(DB_PATH) or "."
        if os.path.normcase(os.path.normpath(board_dir)) != os.path.normcase(os.path.normpath(db_dir)):
            # --db 单独换库：HTML_PATH 仍锚默认 TLDIR（tl.py 既有锚点），那块板
            # 不是本库的看板——重绘只会把别家的板刷成本库数据。跳过并明说。
            print("[board] 跳过自动刷新看板（看板锚定 %s，本库在 %s——tl.py 既有锚点下 --db 换库不出本库看板；"
                  "要本库看板请用 TL_DIR 把数据目录指到本库目录）" % (board_dir, db_dir), file=sys.stderr)
            return
        if not os.path.exists(DB_PATH):
            return
        c = conn()
        try:
            rows = [dict(r) for r in c.execute("SELECT * FROM tasks ORDER BY num")]
        finally:
            close(c)
        todo = [r for r in rows if r["status"] in ("pending", "in_progress", "partial", "watching", "blocked")]
        _write_html(rows, todo, out_html=None)
    except Exception as e:
        print("[board] 自动刷新看板失败（写操作已成功，不受影响）：%s" % e, file=sys.stderr)


# 显示面板静态页（由 tl serve 提供；数据每次从 /api/tasks 拉取，不再内嵌快照）
PAGE_HTML = r"""<!DOCTYPE html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>tasklist 显示面板</title>
<style>
:root{--bg:#f4f5f7;--fg:#1c1f23;--muted:#6b7280;--line:#e5e7eb;--card:#fff;--accent:#4f6ef7;--ok:#10b981;--shadow:0 1px 3px rgba(16,24,40,.07),0 1px 2px rgba(16,24,40,.04)}
@media(prefers-color-scheme:dark){:root{--bg:#121417;--fg:#e8eaed;--muted:#9aa0a6;--line:#2a2e33;--card:#1b1e22;--shadow:0 1px 3px rgba(0,0,0,.4)}}
*{box-sizing:border-box}body{margin:0;padding:22px 26px;background:var(--bg);color:var(--fg);
font:14px/1.6 -apple-system,"Segoe UI","Microsoft YaHei",sans-serif}
header{display:flex;align-items:baseline;gap:12px;flex-wrap:wrap;margin-bottom:4px}
h1{font-size:21px;margin:0;letter-spacing:.2px}
.live{font-size:11px;color:var(--ok);background:color-mix(in srgb,var(--ok) 12%,transparent);padding:2px 9px;border-radius:99px;font-weight:600}
.live::before{content:"●";margin-right:5px;animation:blink 2s infinite}
@keyframes blink{50%{opacity:.3}}
.sub{color:var(--muted);font-size:12px;margin-bottom:16px}
.cards{display:flex;flex-wrap:wrap;gap:10px;margin-bottom:6px}
.card{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:10px 16px 10px 14px;
min-width:96px;box-shadow:var(--shadow);border-left:4px solid var(--accent);transition:transform .12s}
.card:hover{transform:translateY(-1px)}
.card .n{font-size:22px;font-weight:700;line-height:1.15;font-variant-numeric:tabular-nums}
.card .l{font-size:11px;color:var(--muted);letter-spacing:.3px}
.card.s-done,.card.s-verified{border-left-color:var(--ok)}.card.s-cancelled{border-left-color:#9ca3af}
.card.s-pending{border-left-color:#f59e0b}.card.s-blocked{border-left-color:#ef4444}
.card.s-in_progress,.card.s-partial{border-left-color:var(--accent)}
.progress{height:8px;background:var(--line);border-radius:99px;overflow:hidden;margin:10px 0 16px;box-shadow:var(--shadow)}
.progress>div{height:100%;background:linear-gradient(90deg,var(--accent),var(--ok));border-radius:99px;transition:width .4s}
.dist{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:12px 16px;margin-bottom:14px;box-shadow:var(--shadow)}
.dist h2{font-size:13px;margin:0 0 8px;color:var(--muted);font-weight:600}
.drow{display:flex;align-items:center;gap:10px;margin:3px 0;font-size:12px}
.dl{width:150px;text-align:right;color:var(--muted);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.dtrack{flex:1;height:10px;background:var(--line);border-radius:99px;overflow:hidden}
.dtrack>div{height:100%;background:linear-gradient(90deg,var(--accent),var(--ok));border-radius:99px}
.dn{width:52px;font-variant-numeric:tabular-nums;font-weight:600}
.bar{display:flex;gap:8px;margin-bottom:12px;flex-wrap:wrap;position:sticky;top:0;z-index:5;padding:8px 0;background:linear-gradient(var(--bg) 75%,transparent)}
input,select{background:var(--card);color:var(--fg);border:1px solid var(--line);
border-radius:8px;padding:8px 12px;font-size:13px;box-shadow:var(--shadow)}
input:focus,select:focus{outline:2px solid color-mix(in srgb,var(--accent) 45%,transparent);border-color:var(--accent)}
input{flex:1;min-width:220px}
table{width:100%;border-collapse:separate;border-spacing:0;font-size:13px;background:var(--card);
border:1px solid var(--line);border-radius:10px;overflow:hidden;box-shadow:var(--shadow)}
th,td{border-bottom:1px solid var(--line);padding:8px 10px;text-align:left;vertical-align:top}
th{position:sticky;top:64px;background:var(--card);font-weight:600;font-size:12px;color:var(--muted);
text-transform:uppercase;letter-spacing:.4px;box-shadow:inset 0 -1px 0 var(--line)}
tbody tr{transition:background .1s}tbody tr:hover{background:color-mix(in srgb,var(--accent) 5%,transparent)}
tbody tr:last-child td{border-bottom:none}
td.c,th.c{text-align:center;white-space:nowrap}
td:nth-child(2),th:nth-child(2){white-space:nowrap}
td:nth-child(4),th:nth-child(4){white-space:nowrap}
td:nth-child(5){min-width:420px}
td.num{font-variant-numeric:tabular-nums;font-weight:600;color:var(--accent)}
.tag{display:inline-flex;align-items:center;gap:5px;padding:2px 9px;border-radius:99px;font-size:11px;font-weight:600;border:none}
.tag::before{content:"";width:6px;height:6px;border-radius:99px;background:currentColor;opacity:.85}
.t-pending{background:#fef3c7;color:#92400e}.t-in_progress{background:#dbeafe;color:#1e40af}
.t-partial{background:#ede9fe;color:#5b21b6}.t-watching{background:#d1fae5;color:#065f46}
.t-blocked{background:#fee2e2;color:#991b1b}.t-done{background:#e5e7eb;color:#374151}
.t-verified{background:#cffafe;color:#155e75}.t-cancelled{background:#f3f4f6;color:#9ca3af}
.rw{display:inline-block;margin-left:4px;padding:1px 6px;border-radius:99px;font-size:10px;font-weight:700;background:#fef3c7;color:#b45309;vertical-align:middle}
@media(prefers-color-scheme:dark){
.t-pending{background:#4a3406;color:#fbbf24}.t-in_progress{background:#1e3a5f;color:#93c5fd}
.t-partial{background:#312e81;color:#c4b5fd}.t-watching{background:#064e3b;color:#6ee7b7}
.t-blocked{background:#7f1d1d;color:#fca5a5}.t-done{background:#2a2e33;color:#9ca3af}
.t-verified{background:#164e63;color:#67e8f9}.t-cancelled{background:#23262b;color:#6b7280}
.rw{background:#4a3406;color:#fbbf24}}
tr[data-s="done"] td,tr[data-s="verified"] td,tr[data-s="cancelled"] td{opacity:.55}
tr[data-s="done"]:hover td,tr[data-s="verified"]:hover td,tr[data-s="cancelled"]:hover td{opacity:.85}
#err{color:#c00;font-size:12px;margin-bottom:8px}
.tabs{display:flex;gap:6px;margin:12px 0 14px;border-bottom:2px solid var(--line)}
.tab{background:none;border:none;border-bottom:3px solid transparent;padding:8px 18px;
font-size:14px;font-weight:600;color:var(--muted);cursor:pointer;border-radius:8px 8px 0 0}
.tab:hover{color:var(--fg);background:color-mix(in srgb,var(--accent) 6%,transparent)}
.tab.active{color:var(--accent);border-bottom-color:var(--accent)}
input[type="date"]{padding:7px 8px}
footer{margin-top:14px;font-size:11px;color:var(--muted)}
</style></head><body>
<header><h1>tasklist 显示面板</h1><span class="live">实时 · 60s 自动刷新</span></header>
<div class="sub">权威源 <code>tasklist.db</code> · 每次取数直接读库（<code>tl serve</code>），无需重新导出 · 总数=已建任务数；与最大编号的差额=预占空号（<code>tl next</code> 占坑未建+历史跳号），非丢任务</div>
<div id="err"></div>
<div class="tabs"><button class="tab active" id="t-ov" onclick="tab('ov')">总览</button><button class="tab" id="t-list" onclick="tab('list')">任务列表</button></div>
<div id="pane-ov">
<div class="cards" id="cards"></div>
<div class="progress" title="完成率（done+verified / 总数）"><div id="pbar" style="width:0%"></div></div>
<div class="dist"><h2>号段清零进度（num//100 分段，完成=done+verified，分母=非取消）</h2><div id="segs"></div></div>
<div class="dist"><h2>领域分布（待办口径）</h2><div id="pdist"></div></div>
</div>
<div id="pane-list" hidden>
<div class="bar">
<input id="q" placeholder="搜索标题…" style="flex:1;min-width:200px">
<select id="st"><option value="">全部状态</option></select>
<select id="pr"><option value="">全部优先级</option><option value="P0">P0</option><option value="P1">P1</option><option value="P2">P2</option><option value="P3">P3</option><option value="__">未标</option></select>
<select id="dm"><option value="">全部领域</option></select>
<select id="df"><option value="created_at">创建日期</option><option value="done_at">完成日期</option></select>
<input type="date" id="d1" title="起始日期"><span style="color:var(--muted)">→</span><input type="date" id="d2" title="截止日期">
</div>
<table><thead><tr><th class="c">#</th><th>状态</th><th class="c">优先级</th><th>领域</th>
<th>标题</th><th class="c">创建</th><th class="c">完成</th></tr></thead><tbody id="tb"></tbody></table>
</div>
<script>
function tab(t){document.getElementById('pane-ov').hidden=(t!=='ov');
document.getElementById('pane-list').hidden=(t!=='list');
document.getElementById('t-ov').classList.toggle('active',t==='ov');
document.getElementById('t-list').classList.toggle('active',t==='list');}
const CN=__CN__;
function clean(t){if(!t)return"";let x=String(t).trim();
x=x.replace(/^[\s\u2705\u{1F535}\u{1F7E1}\u{1F534}\u{1F7E2}\u26AA\u23F8\u23F3\u{1F6A7}]*\u4EFB\u52A1\s*\d+\s*[（(]?/u,"");
x=x.replace(/^[\s\u2705\u{1F535}\u{1F7E1}\u{1F534}\u{1F7E2}\u26AA\u23F8\u23F3\u{1F6A7}]+/u,"");
x=x.replace(/^[（(\s]*(\u963B\u585E|\u90E8\u5206\u5B8C\u6210|\u89C2\u5BDF\u4E2D|\u5DF2\u5B8C\u6210|\u8FDB\u884C\u4E2D|\u5F85\u505A|\u53D6\u6D88)[：:，,\s]*/u,"");
return x.trim();}
function esc(s){return String(s??"").replace(/[&<>"]/g,c=>({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;"}[c]));}
let ROWS=[];
async function load(){
 try{
  const r=await fetch("/api/tasks",{cache:"no-store"});
  ROWS=await r.json();
 }catch(e){document.getElementById("err").textContent="取数失败："+e+"（请确认 tl serve 仍在运行）";return;}
 const cnt={};for(const x of ROWS)cnt[x.status]=(cnt[x.status]||0)+1;
 document.getElementById("cards").innerHTML=Object.entries(cnt)
   .sort((a,b)=>b[1]-a[1]).map(([k,v])=>`<div class="card s-${esc(k)}"><div class="n">${v}</div><div class="l">${esc(CN[k]||k)}</div></div>`).join("");
 const fin=(cnt["done"]||0)+(cnt["verified"]||0);
 const pb=document.getElementById("pbar"); if(pb) pb.style.width=(ROWS.length?Math.round(fin*100/ROWS.length):0)+"%";
 const seg={};
 for(const x of ROWS){if(x.status==="cancelled")continue; const g=Math.floor(x.num/100)*100;
  seg[g]=seg[g]||{t:0,d:0}; seg[g].t++; if(x.status==="done"||x.status==="verified")seg[g].d++;}
 const segEl=document.getElementById("segs"); if(segEl) segEl.innerHTML=Object.keys(seg).sort((a,b)=>a-b).map(g=>{const s=seg[g],pct=Math.round(s.d*100/s.t);
  return `<div class="drow"><span class="dl">${g} 号段</span><div class="dtrack"><div style="width:${pct}%"></div></div><span class="dn">${s.d}/${s.t}</span></div>`;}).join("");
 const pd={}; for(const x of ROWS){if(x.status==="done"||x.status==="verified"||x.status==="cancelled")continue; const d=x.domain||"(未标)"; pd[d]=(pd[d]||0)+1;}
 const pe=Object.entries(pd).sort((a,b)=>b[1]-a[1]); const pt=pe.reduce((s,e)=>s+e[1],0)||1;
 const pdEl=document.getElementById("pdist"); if(pdEl) pdEl.innerHTML=pe.map(([d,v])=>
  `<div class="drow"><span class="dl">${esc(d)}</span><div class="dtrack"><div style="width:${Math.round(v*100/pt)}%"></div></div><span class="dn">${v}</span></div>`).join("");
 const st=document.getElementById("st"),dm=document.getElementById("dm");
 st.innerHTML='<option value="">全部状态</option>'+Object.keys(CN).map(k=>`<option value="${k}">${esc(CN[k])}</option>`).join("");
 dm.innerHTML='<option value="">全部领域</option>'+[...new Set(ROWS.map(x=>x.domain||"(未标)"))].sort()
   .map(d=>`<option value="${esc(d)}">${esc(d)}</option>`).join("");
 document.getElementById("tb").innerHTML=ROWS.slice().sort((a,b)=>b.num-a.num).map(x=>
   `<tr data-s="${esc(x.status)}" data-d="${esc(x.domain||"")}" data-rw="${x.rework||0}"><td class="c">${x.num}${x.rework>=2?' <span class="rw" title="返修 '+x.rework+' 次">🔁'+x.rework+'</span>':''}</td>`+
   `<td><span class="tag t-${esc(x.status)}">${esc(CN[x.status]||x.status)}</span></td>`+
   `<td class="c">${esc(x.prio_mark||"")}</td><td>${esc(x.domain||"")}</td>`+
   `<td>${esc(clean(x.title))}</td><td class="c">${esc(x.created_at||"")}</td><td class="c">${esc(x.done_at||"")}</td></tr>`).join("");
 filter();
}
function filter(){const Q=document.getElementById("q").value.toLowerCase(),
S=document.getElementById("st").value,P=document.getElementById("pr").value,
D=document.getElementById("dm").value,F=document.getElementById("df").value,
A=document.getElementById("d1").value,B=document.getElementById("d2").value;
for(const r of document.getElementById("tb").rows){
 const t=r.cells[4].textContent.toLowerCase();
 let ok=(!Q||t.includes(Q))&&(!S||r.dataset.s===S)&&(!D||r.dataset.d===D);
 if(ok&&P) ok=P==='__'?!r.cells[2].textContent.trim():r.cells[2].textContent.trim()===P;
 if(ok&&(A||B)){const v=r.cells[F==='created_at'?5:6].textContent.trim();
  if(A&&v&&v<A) ok=false; if(ok&&B&&v&&v>B) ok=false; if(ok&&!v) ok=false;}
 r.style.display=ok?"":"none";}}
["q","st","pr","dm","df","d1","d2"].forEach(id=>{const el=document.getElementById(id);
 if(el) el[ id==="q"?"oninput":"onchange"]=filter;});
load();
setInterval(()=>{const keep={};["q","st","pr","dm","df","d1","d2"].forEach(id=>{const el=document.getElementById(id); if(el) keep[id]=el.value;});
 load().then(()=>{Object.entries(keep).forEach(([id,v])=>{const el=document.getElementById(id); if(el) el.value=v;});filter();});},60000);
</script></body></html>"""


# ---------------- 回写（工作区 -> DB）----------------

def cmd_sync(a) -> int:
    """xlsx（工作区）-> DB（git 库）。只认白名单列；默认先 dry-run 看一眼。"""
    from openpyxl import load_workbook
    path = a.out or XLSX_PATH
    if not os.path.exists(path):
        print("错误：找不到 %s（先 `tl export`）" % path, file=sys.stderr)
        return 1
    wb = load_workbook(path, data_only=True)
    ws = wb["总表"] if "总表" in wb.sheetnames else wb[wb.sheetnames[0]]
    hdr = [str(ws.cell(row=1, column=i).value or "").strip() for i in range(1, ws.max_column + 1)]
    try:
        i_num, i_st, i_pr, i_dm, i_ti = (hdr.index("编号"), hdr.index("状态"),
                                         hdr.index("优先级"), hdr.index("领域"), hdr.index("标题"))
    except ValueError as e:
        print("错误：xlsx 表头缺列 %s（当前：%s）" % (e, hdr), file=sys.stderr)
        return 1
    REV = {v: k for k, v in CN.items()}
    c = conn(write=not a.dry_run)
    changes = []
    try:
        for rr in range(2, ws.max_row + 1):
            raw = ws.cell(row=rr, column=i_num + 1).value
            if raw in (None, ""):
                continue
            try:
                num = int(raw)
            except (TypeError, ValueError):
                continue
            r = c.execute("SELECT * FROM tasks WHERE num=?", (num,)).fetchone()
            if not r:
                changes.append((num, "(新增)", "xlsx 里有但 DB 无 —— sync 不建新任务，请用 `tl add`"))
                continue
            cell_st = str(ws.cell(row=rr, column=i_st + 1).value or "").strip()
            new_st = REV.get(cell_st, cell_st if cell_st in STATUSES else None)
            if new_st and new_st != r["status"]:
                changes.append((num, "status", "%s -> %s" % (r["status"], new_st)))
                if not a.dry_run:
                    c.execute("UPDATE tasks SET status=?, done_at=? WHERE num=?",
                              (new_st, r["done_at"] if new_st in ("done", "verified") else None, num))
            for col, idx in (("prio_mark", i_pr), ("domain", i_dm), ("title", i_ti)):
                val = ws.cell(row=rr, column=idx + 1).value
                val = str(val or "").strip()
                cur = (r[col] or "")
                # 596：标题不再静默截断（原 val[:200] 把超长标题剪短写回 DB）——
                # 完整存储；超 200 字只告警（任务书口径：告警而非静默截断）
                if col == "title" and len(val) > 200:
                    print("[warn] 任务 %d 标题 %d 字（>200），完整写入不截断" % (num, len(val)))
                if val and val != cur and col in SYNC_COLS:
                    changes.append((num, col, "%s -> %s" % (cur[:30], val[:50])))
                    if not a.dry_run:
                        c.execute("UPDATE tasks SET %s=? WHERE num=?" % col, (val, num))
        if not a.dry_run:
            c.commit()
    finally:
        close(c, write=not a.dry_run)

    if not changes:
        print("sync: 无差异（xlsx 与 DB 一致）")
        return 0
    tag = "DRY-RUN（未写入）" if a.dry_run else "已写入"
    print("sync %s：%d 处差异" % (tag, len(changes)))
    for num, col, d in changes[:60]:
        print("  任务 %-5s %-9s %s" % (num, col, d))
    if len(changes) > 60:
        print("  …（还有 %d 处）" % (len(changes) - 60))
    if a.dry_run:
        print("\n=> 确认无误后去掉 --dry-run 真正写入")
    else:
        print("\n=> 已回写 DB；建议再 `tl export` 刷新视图（保持两边一致）")
    return 0


# ---------------- 一致性校验 ----------------

def _pack_pending_rows(c, pack):
    """某包下 status=pending 的件（排期守卫单一数据源：check --target 与 version lock 共用）。"""
    return c.execute("SELECT num, priority, title FROM tasks WHERE target_pack=? AND status='pending' "
                     "ORDER BY priority, num", (pack,)).fetchall()


def _print_pending(pend):
    for r in pend:
        print("  tl%-5d %-3s %s" % (int(r["num"]), r["priority"] or "-", (r["title"] or "")[:60]))


def _check_pack(a) -> int:
    """按包排期检查（20270102 用户口径）：在推进的包不得留 pending——纳入即承诺交付，
    开工/候派转 in_progress，冻结转 blocked。排入未来包的储备件保持 pending 合理，所以
    `set --target` 不拦，由本检查显式按包核对。默认只读；--fix 才把列出的 pending 逐件
    走 cmd_set 转 in_progress（changelog 同常规流转）。退出码：有 pending=1（可作脚本门禁）。"""
    pack = a.target
    c = conn()
    try:
        if not _has_versions(c) or not c.execute(
                "SELECT 1 FROM versions WHERE pack=?", (pack,)).fetchone():
            print("错误：包 %d 不在 versions 表（先 `tl version list` 核对包号）" % pack, file=sys.stderr)
            return 1
        pend = _pack_pending_rows(c, pack)
        dist = {r["status"]: int(r["n"]) for r in c.execute(
            "SELECT status, COUNT(*) n FROM tasks WHERE target_pack=? GROUP BY status", (pack,)).fetchall()}
    finally:
        close(c)
    print("包%d 排期检查：%d 件（%s）" % (pack, sum(dist.values()), " / ".join(
        "%s %d" % (k, dist[k]) for k in sorted(dist)) or "无任务"))
    if not pend:
        print("[ok] 无 pending 件")
        return 0
    print("[FAIL] %d 件 pending（已排入包 %d 却未开工/未冻结）：" % (len(pend), pack))
    _print_pending(pend)
    if not a.fix:
        print("  => 转法：开工/候派 `tl set <号> in_progress`，冻结 `tl set <号> blocked --note \"<解锁条件>\"`；"
              "全部转 in_progress 加 --fix")
        return 1
    ok = sum(1 for r in pend if cmd_set(argparse.Namespace(
        num=int(r["num"]), status="in_progress", note=a.note or "", target=None)) == 0)
    print("fixed: %d/%d 件 pending -> in_progress" % (ok, len(pend)))
    return 0 if ok == len(pend) else 1


def cmd_check(a) -> int:
    if getattr(a, "target", None) is not None:
        return _check_pack(a)
    c = conn()
    bad = 0
    try:
        rows = c.execute("SELECT * FROM tasks").fetchall()
        nums = [int(r["num"]) for r in rows]
        dup = [n for n in set(nums) if nums.count(n) > 1]
        if dup:
            print("[FAIL] DB 内编号重复: %s" % sorted(dup)); bad += 1
        else:
            print("[ok] 编号无重复（%d 条）" % len(rows))
        bad_st = sorted({r["status"] for r in rows if r["status"] not in STATUSES})
        if bad_st:
            print("[FAIL] 非法状态值: %s" % bad_st); bad += 1
        else:
            print("[ok] 状态值全部合法")
        miss_done = [int(r["num"]) for r in rows if r["status"] in ("done", "verified") and not r["done_at"]]
        if miss_done:
            print("[warn] %d 条已完成缺 done_at：%s" % (len(miss_done), miss_done[:10]))
        else:
            print("[ok] 已完成项都有 done_at")
        claims = load_claims()
        orphan = sorted(n for n in claims if n not in nums)
        if orphan:
            print("[warn] 已占号但 DB 无任务（%d 个）：%s" % (len(orphan), orphan[:12]))
        else:
            print("[ok] claim 台账无孤儿")
        # 596：标题截断检测（审计-4 实锤：批量完成回写把标题剪到「原立项」即断）。
        # 已知截断签名 = 止于「原立项」；辅助信号 = 全角括号不闭合（截断或历史遗留，人工核对）。
        # 只报告不改数据。
        t_end = [int(x["num"]) for x in rows if (x["title"] or "").rstrip().endswith("原立项")]
        t_unbal = [int(x["num"]) for x in rows
                   if int(x["num"]) not in t_end
                   and (x["title"] or "").count("（") > (x["title"] or "").count("）")]
        if t_end or t_unbal:
            if t_end:
                print("[warn] %d 条标题止于「原立项」（批量回写截断签名）：%s" % (len(t_end), t_end))
            if t_unbal:
                print("[warn] %d 条标题全角括号不闭合（截断或历史遗留，人工核对）：%s"
                      % (len(t_unbal), t_unbal[:20]))
        else:
            print("[ok] 无疑似截断标题")
        over = [n for n in nums if n > max(nums)]
        if over:
            print("[warn] 异常高编号：%s" % over)
        # tl2420：排期字段一致性——target_pack 非空须存在于 versions；
        # released 包缺版本号/日期给 warn（出包收尾 lock 时应已填）。
        if _has_target_pack(c) and _has_versions(c):
            vpacks = {int(r["pack"]) for r in c.execute("SELECT pack FROM versions").fetchall()}
            dangling = sorted({int(r["target_pack"]) for r in rows
                               if r["target_pack"] and int(r["target_pack"]) not in vpacks})
            if dangling:
                print("[FAIL] target_pack 指向不存在的包：%s（versions 现有包号 %d 个）" % (dangling, len(vpacks)))
                bad += 1
            else:
                n_tp = sum(1 for r in rows if r["target_pack"])
                print("[ok] target_pack 引用完整（%d 件已排期，包号均在 versions）" % n_tp)
            miss_meta = sorted(int(r["pack"]) for r in c.execute(
                "SELECT pack FROM versions WHERE status='released' AND (version IS NULL OR version='' "
                "OR release_date IS NULL OR release_date='')").fetchall())
            if miss_meta:
                print("[warn] %d 个已出包缺 version/release_date（出包收尾应 tl version lock 补齐）：%s"
                      % (len(miss_meta), miss_meta[:12]))
        elif _has_target_pack(c) and not _has_versions(c):
            print("[warn] tasks.target_pack 存在但 versions 表缺失，请核对数据根和备份，勿从旧矩阵重建排期")
        elif not _has_target_pack(c):
            print("[info] 旧库无 target_pack/versions（tl2420 未迁移；排期字段不可用）")
        if os.path.exists(XLSX_PATH):
            import time as _t
            dt = _t.time() - os.path.getmtime(XLSX_PATH)
            print("[info] xlsx 视图 %.1f 小时前生成（超过 1 天建议 tl export）" % (dt / 3600))
        else:
            print("[info] 尚无 xlsx 视图（tl export 生成）")
        print("\ncheck 结果：%s" % ("有问题，见上" if bad else "通过"))
        return 1 if bad else 0
    finally:
        close(c)


# ---------------- tl2420：版本登记表（versions）与排期迁移 ----------------

def _read_matrix_overview(xlsx_path):
    """读版本计划矩阵 xlsx「总览」页 → versions 行列表（tl2420 seed 数据源）。
    结构约定（20261222 实况）：第 3 行表头（包/版本/版本日期/范围/主要内容/交付进度），
    第 4 行起数据；包列形如「包167」；「待定」→ planned 且 version/date 留空；
    交付进度含「作废」→ void。范围/主要内容不搬（non-goal：细节在出包台账/notes），
    note 只收交付进度极简快照（≤200 字）。"""
    from openpyxl import load_workbook
    wb = load_workbook(xlsx_path, data_only=True, read_only=True)
    if "总览" not in wb.sheetnames:
        raise SystemExit("错误：%s 无「总览」页" % xlsx_path)
    ws = wb["总览"]
    out = []
    for r in range(4, ws.max_row + 1):
        m = re.match(r"^包\s*(\d+)$", str(ws.cell(row=r, column=1).value or "").strip())
        if not m:
            continue
        ver = str(ws.cell(row=r, column=2).value or "").strip()
        date = str(ws.cell(row=r, column=3).value or "").strip()
        # 单元格内换行压平（包165 note 实测含换行——TSV/changelog 同行语义防破损）
        progress = re.sub(r"\s+", " ", str(ws.cell(row=r, column=6).value or "")).strip()
        if "作废" in progress:
            status = "void"
        elif ver and ver != "待定":
            status = "released"
        else:
            status = "planned"
        out.append({"pack": int(m.group(1)),
                    "version": "" if ver == "待定" else ver,
                    "release_date": "" if date == "待定" else date,
                    "status": status, "note": progress[:200]})
    return out


def _read_matrix_pack_tasks(xlsx_path, pack):
    """读矩阵「包N」页任务号列（第 4 行起）→ 主号列表（保序去重）。
    解析规则：`tl<数字>` 取主号（「tl2256 R4」→2256；无 tl 号的行如（待派）跳过）。"""
    from openpyxl import load_workbook
    wb = load_workbook(xlsx_path, data_only=True, read_only=True)
    name = "包%d" % pack
    if name not in wb.sheetnames:
        return None
    ws = wb[name]
    nums, seen = [], set()
    for r in range(4, ws.max_row + 1):
        m = re.search(r"tl(\d+)", str(ws.cell(row=r, column=1).value or ""))
        if not m:
            continue
        n = int(m.group(1))
        if n not in seen:
            seen.add(n)
            nums.append(n)
    return nums


def _precutover_db_snapshot():
    """迁移前置备份（tl2420 约束）：①确认滚动备份存在（无则先做一份）；②
    sqlite backup API 显式拷一份 tasklist.db.pre-tl2420-<时间戳> 到同目录
    （backup API 而非文件拷贝——WAL 模式下裸拷主文件可能拿到不一致页）。"""
    import datetime as _dt
    import shutil
    home = _tl_home()
    if not _backup_dirs():
        print("  前置：无滚动备份，先做一份")
        cmd_backup(type("X", (), {"keep": BACKUP_KEEP, "stamp": False})())
    else:
        print("  前置：滚动备份已有 %d 份（最新 %s）" % (len(_backup_dirs()), _backup_dirs()[-1]))
    snap = os.path.join(home, "tasklist.db.pre-tl2420-%s" % _dt.datetime.now().strftime("%Y%m%d-%H%M%S"))
    src = sqlite3.connect(DB_PATH)
    try:
        out = sqlite3.connect(snap)
        try:
            src.backup(out)
        finally:
            out.close()
    finally:
        src.close()
    print("  前置：显式快照 %s (%.1f KB)" % (snap, os.path.getsize(snap) / 1024))
    return snap


def _migration_preview():
    """在内存副本预演旧库升级，避免 conn(write=True) 提前提交 DDL。"""
    preview = sqlite3.connect(":memory:")
    preview.row_factory = sqlite3.Row
    if os.path.exists(DB_PATH):
        src = sqlite3.connect(Path(DB_PATH).resolve().as_uri() + "?mode=ro", uri=True)
        try:
            src.backup(preview)
        finally:
            src.close()
    if not _table_exists(preview):
        preview.executescript(_MIN_SCHEMA)
    _ensure_target_schema(preview)
    return preview


def _seed_versions(c, rows, apply):
    """旧表只用于初始化。返回本次新增的包，已有版本及发布锁保持不变。"""
    fresh = set()
    for r in rows:
        pack = r["pack"]
        if pack in fresh or c.execute("SELECT 1 FROM versions WHERE pack=?", (pack,)).fetchone():
            print("    包%d 已登记，跳过" % pack)
            continue
        fresh.add(pack)
        if apply:
            c.execute("INSERT INTO versions (pack, version, release_date, status, note) "
                      "VALUES (?,?,?,?,?)",
                      (r["pack"], r["version"], r["release_date"], r["status"], r["note"]))
        print("    包%-4d %-9s %-20s %-10s %s" % (r["pack"], r["status"],
              r["version"] or "待定", r["release_date"] or "待定",
              (r["note"] or "")[:44]))
    return fresh


def cmd_version(a) -> int:
    """versions 表读写（tl2420）：list / seed / lock / set / add。
    lock=出包收尾动作：置 released + 写 version/date（幂等：同值重跑 no-op；
    已锁定且给了不同 version/date = 同包返修重出口径，原地更新不新增行）。
    版本级变更统一 num=0 记 changelog（任务级走 tl set --target）。"""
    which = a.version_cmd
    write = which != "list"
    if which == "seed":
        write = bool(getattr(a, "apply", False))
    c = _migration_preview() if which == "seed" and not write else conn(write=write)
    try:
        if which == "list":
            rows = c.execute("SELECT * FROM versions ORDER BY pack DESC").fetchall()
            print("versions：%d 行（pack 倒序）" % len(rows))
            for r in rows:
                print("  包%-4d %-9s %-22s %-11s %s" % (r["pack"], r["status"],
                      r["version"] or "（待定）", r["release_date"] or "（待定）", (r["note"] or "")[:60]))
            return 0
        if which == "seed":
            rows = _read_matrix_overview(a.from_xlsx)
            if not rows:
                print("错误：总览页未解析出任何包行", file=sys.stderr)
                return 1
            print("version seed：读取 %d 行，已有版本跳过" % len(rows))
            n = len(_seed_versions(c, rows, a.apply))
            if a.apply:
                c.commit()
                _log_change(0, "versions_seed", "", "seed %d 行 from %s" % (n, os.path.basename(a.from_xlsx)))
                print("  => 新增 %d 行。未发布包用 `tl set <号> --target <包>` 排期。" % n)
            else:
                print("\n--dry-run：未写入。加 --apply 真正执行。")
            return 0
        row = c.execute("SELECT * FROM versions WHERE pack=?", (a.pack,)).fetchone()
        if which == "add":
            if row:
                print("错误：包 %d 已在 versions（%s）——同包返修重出用 `tl version set %d` 改 version"
                      % (a.pack, row["status"], a.pack), file=sys.stderr)
                return 1
            c.execute("INSERT INTO versions (pack, status, note) VALUES (?, 'planned', ?)",
                      (a.pack, getattr(a, "note", "") or ""))
            c.commit()
            _log_change(0, "versions_add", "", "包%d planned" % a.pack)
            print("created: 包%d 已登记（planned）——排任务用 `tl set <号> --target %d`" % (a.pack, a.pack))
            return 0
        if not row:
            print("错误：包 %d 不在 versions——先用 `tl version add %d` 登记"
                  % (a.pack, a.pack), file=sys.stderr)
            return 1
        if which == "lock":
            new_ver = getattr(a, "version", None) or row["version"] or ""
            new_date = getattr(a, "date", None) or row["release_date"] or ""
            if (row["status"] or "") == "released" and row["version"] == new_ver and row["release_date"] == new_date:
                print("包%d 已是锁定态（released %s %s），幂等 no-op"
                      % (a.pack, new_ver or "（版本待定）", new_date or "（日期待定）"))
                return 0
            if not new_ver:
                print("[warn] 未提供 --version 且表中无版本号——按「已出包但版本待补」锁定；出包收尾请补 `tl version set %d --version <串>`" % a.pack)
            # 20270102 排期守卫：出包时该包不得留 pending（纳入即承诺交付）。默认拒并列
            # 清单，--force 放行且 changelog 记 force；幂等 no-op 分支在前，已锁定包不受影响。
            pend = _pack_pending_rows(c, a.pack)
            forced = False
            if pend:
                print("[FAIL] 包%d 仍有 %d 件 pending，出包锁定被拒：" % (a.pack, len(pend)))
                _print_pending(pend)
                if not getattr(a, "force", False):
                    print("  => 先转：`tl set <号> in_progress`（开工/候派）/ `tl set <号> blocked --note \"<解锁条件>\"`"
                          "（冻结）/ `tl set <号> --target <下一包>`（改排）；确要带 pending 出包加 --force",
                          file=sys.stderr)
                    return 1
                forced = True
                print("[warn] --force：带 %d 件 pending 锁定（changelog 记 force）" % len(pend))
            n_ip = int(c.execute("SELECT COUNT(*) FROM tasks WHERE target_pack=? AND status='in_progress'",
                                 (a.pack,)).fetchone()[0])
            if n_ip:
                print("[warn] 包%d 锁定时仍有 %d 件 in_progress（代码未合入即不在包内）——出包后按验收分流"
                      "（done/watching/verified 或改排下一包）" % (a.pack, n_ip))
            c.execute("UPDATE versions SET status='released', version=?, release_date=? WHERE pack=?",
                      (new_ver, new_date, a.pack))
            c.commit()
            _log_change(0, "version_lock", "%s/%s" % (row["status"], row["version"] or ""),
                        "released/%s %s%s" % (new_ver, new_date,
                                               " [force:pending=%d]" % len(pend) if forced else ""))
            print("locked: 包%d → released（%s %s）；该包 target 已锁定，拒改/拒新排"
                  % (a.pack, new_ver or "（版本待定）", new_date or "（日期待定）"))
            return 0
        if which == "set":
            sets, vals, shown = [], [], []
            for arg, col, label in (("version", "version", "version"), ("date", "release_date", "date"),
                                    ("note", "note", "note")):
                v = getattr(a, arg, None)
                if v is not None:
                    sets.append("%s=?" % col); vals.append(v); shown.append(label)
            st = getattr(a, "status", None)
            if st is not None:
                if st not in VERSION_STATUSES:
                    print("错误：--status 须为 %s" % " / ".join(VERSION_STATUSES), file=sys.stderr)
                    return 1
                sets.append("status=?"); vals.append(st); shown.append("status")
            if not sets:
                print("错误：version set 至少给 --version / --date / --status / --note 之一", file=sys.stderr)
                return 1
            vals.append(a.pack)
            c.execute("UPDATE versions SET %s WHERE pack=?" % ",".join(sets), vals)
            c.commit()
            _log_change(0, "version_set", "包%d %s" % (a.pack, row["status"]),
                        "包%d %s" % (a.pack, ", ".join(shown)))
            print("updated: 包%d 已改 %s" % (a.pack, ", ".join(shown)))
            return 0
        return 0
    finally:
        close(c, write=write)


def cmd_migrate_target(a) -> int:
    """tl2420 迁移（幂等，可重复跑）：①schema 升级（target_pack 列 + versions 表）
    ②seed versions（数据源=矩阵 xlsx 总览页）③按 --packs 回填 target_pack。
    默认 dry-run；--apply 才落库。前置=滚动备份确认 + 显式 pre-tl2420 快照。
    禁裸 sqlite3 直改生产库（AGENTS 红线）——本命令是唯一迁移通道。"""
    print("=== tl migrate-target（tl2420）===")
    if not os.path.exists(a.from_xlsx):
        print("错误：矩阵 xlsx 不存在：%s" % a.from_xlsx, file=sys.stderr)
        return 1
    packs = []
    if a.packs:
        for tok in a.packs.split(","):
            tok = tok.strip()
            if not tok.isdigit():
                print("错误：--packs 须为逗号分隔包号（如 167,168）；收到 %r" % a.packs, file=sys.stderr)
                return 1
            packs.append(int(tok))
    # 先验证全套输入，再动库。部分导入会使修正后的重试无法回填已登记包。
    rows = _read_matrix_overview(a.from_xlsx)
    if not rows:
        print("错误：总览页未解析出任何包行", file=sys.stderr)
        return 1
    seed_packs = {r["pack"] for r in rows}
    pages = {}
    for pack in packs:
        nums = _read_matrix_pack_tasks(a.from_xlsx, pack)
        if nums is None or pack not in seed_packs:
            print("错误：包%d 缺少包页或总览登记，取消迁移" % pack, file=sys.stderr)
            return 1
        pages[pack] = nums
    if not a.apply:
        print("[dry-run] 只看不写（加 --apply 真正执行；apply 前自动做前置备份）")
    else:
        _precutover_db_snapshot()
    c = conn(write=True) if a.apply else _migration_preview()
    try:
        print("[1/3] schema 升级完成（target_pack 列 + versions 表幂等就绪）")
        # ②seed versions
        print("[2/3] seed versions：读取 %d 行，已有版本跳过" % len(rows))
        fresh = _seed_versions(c, rows, a.apply)
        # ③回填 target_pack
        total_w = 0
        if packs:
            # 跨包重复指针消解：同一任务号出现在多个待回填包页时归先到的包
            # （--packs 顺序=优先级；tl2413 实况=包167 实件+包168 指针行，
            # 20261221 用户拍板归 167），后到包页按指针行跳过并明说。
            claimed = {}
            print("[3/3] 回填 target_pack：%s" % a.packs)
            for pack, nums in pages.items():
                # 只初始化同一笔新建的包，旧表不得移动已有排期或重新填入已撤出的任务。
                todo, skip_same, missing, ptr_rows = [], 0, [], []
                for n in nums:
                    if claimed.get(n, pack) != pack:
                        ptr_rows.append(n)
                        continue
                    t = c.execute("SELECT target_pack FROM tasks WHERE num=?", (n,)).fetchone()
                    if t is None:
                        missing.append(n)
                        continue
                    claimed[n] = pack
                    if t["target_pack"] == pack:
                        skip_same += 1
                    elif pack not in fresh or t["target_pack"] is not None:
                        print("    任务 %d 保留库内排期，跳过旧表回填" % n)
                    else:
                        todo.append((n, t["target_pack"]))
                ptr_note = ("、重复指针跳过 %d%s" % (len(ptr_rows), ptr_rows)) if ptr_rows else ""
                print("  包%d：矩阵 %d 件 → 将写 %d、已是同包跳过 %d、库内无此号跳过 %s%s"
                      % (pack, len(nums), len(todo), skip_same, missing or "0", ptr_note))
                for n, old in todo:
                    if a.apply:
                        c.execute("UPDATE tasks SET target_pack=? WHERE num=?", (pack, n))
                        _log_change(n, "target_pack", "未排期" if not old else "包%d" % old, "包%d" % pack)
                    print("    任务 %-5d %s -> 包%d" % (n, "未排期" if not old else "包%d" % old, pack))
                total_w += len(todo)
        else:
            print("[3/3] 未给 --packs——只 seed 不回填（回填逐件用 `tl set <号> --target <包>`）")
        if a.apply:
            c.commit()
            _log_change(0, "migrate_target", "", "schema+seed %d 包%s" % (
                len(fresh), ("，回填 %d 件（%s）" % (total_w, a.packs)) if packs else ""))
            print("\n=> 迁移完成：versions 新增 %d 行、target_pack 回填 %d 件；建议 `tl export` 刷新视图" % (len(fresh), total_w))
        else:
            print("\n[dry-run] 未写入。确认无误后加 --apply 重新执行（apply 会先做前置备份）。")
        return 0
    finally:
        close(c, write=a.apply)


# ---------------- 一次性迁移 ----------------

def cmd_import_md(a) -> int:
    """过渡期：把 md 侧的状态一次性导入 DB（复用旧 scan 的解析能力）。"""
    script = os.path.join(HERE, "tasklist_db.py")
    if not os.path.exists(script):
        print("错误：找不到旧脚本 %s" % script, file=sys.stderr)
        return 1
    import subprocess
    cmd = [sys.executable, script, "scan"]
    print("=> 调用旧 scan 重建 DB（md -> DB 一次性迁移）：%s" % " ".join(cmd))
    if a.apply:
        print("   （注意：这会用 md 覆盖 DB 中的对应字段！）")
    else:
        print("   --dry-run：仅提示，未执行。加 --apply 真正执行。")
        return 0
    r = subprocess.run(cmd, capture_output=True, text=True, encoding="utf-8", errors="replace")
    print(r.stdout.strip() or "(no output)")
    if r.stderr.strip():
        print("[stderr] %s" % r.stderr.strip()[:400], file=sys.stderr)
    return r.returncode


# ---------------- git 提交（数据安全）----------------

def cmd_commit(a) -> int:
    """tl 目录是独立 git 仓库；本命令把当前改动提交，确保数据安全。

    用户 2026-10-07 定的策略：**手动提交**（`tl commit -m "..."`），不做自动提交。
    """
    import subprocess
    home = _tl_home()  # tl2190②③：commit 锚定 db 所在仓（全局库==TLDIR 逐字回归）
    def git(*args, **kw):
        return subprocess.run(["git", "-C", home] + list(args), capture_output=True,
                              text=True, encoding="utf-8", errors="replace", **kw)
    # 1746 Q2：数据迁 .reasonix 后脱离 git——changelog 不再被跟踪时，commit 降级为
    # 「滚动备份 + 提示」（数据安全兜底不变，追溯改用 tl log）。旧行为（数据仍在
    # git 内）保持原样，向后兼容。
    tracked = git("ls-files", "--error-unmatch", "changelog.tsv")
    if tracked.returncode != 0:
        print("tl: 数据目录已脱离 git（1746 Q2）——commit 降级为滚动备份；追溯请用 tl log")
        if not getattr(a, "no_backup", False):
            try:
                cmd_backup(type("X", (), {"keep": BACKUP_KEEP, "stamp": False})())
            except Exception as e:
                print("警告：备份失败（%s）" % e, file=sys.stderr)
                return 1
        return 0
    st = git("status", "--short")
    if st.returncode != 0:
        print("错误：%s 不是 git 仓库？\n%s" % (home, st.stderr.strip()), file=sys.stderr)
        return 1
    # 提交前先滚动备份（db + 可读 sql 落 _backup-*/，**都不进 git**）；
    # git 只收 changelog.tsv / md / 脚本 —— 这是「db 不进 git 又要数据安全」的落点。
    if not getattr(a, "no_backup", False):
        try:
            cmd_backup(type("X", (), {"keep": BACKUP_KEEP, "stamp": False})())
        except Exception as e:
            print("警告：备份失败（%s），继续提交" % e, file=sys.stderr)
    st = git("status", "--short")
    dirty = [l for l in st.stdout.splitlines() if l.strip()]
    if not dirty:
        print("tl: 无未提交改动（工作树干净）")
        return 0
    print("待提交 %d 项：" % len(dirty))
    for l in dirty[:20]:
        print("  %s" % l)
    if len(dirty) > 20:
        print("  …(+%d)" % (len(dirty) - 20))
    if a.dry_run:
        print("\n--dry-run：未提交。去掉 --dry-run 真正 commit。")
        return 0
    msg = a.message or ("tl: 批量更新（%d 项）" % len(dirty))
    # 显式路径提交：只加 tl 目录内的改动（避免 -A 混入无关文件）
    add = git("add", "-A", "--", ".")
    if add.returncode != 0:
        print("git add 失败：%s" % add.stderr.strip(), file=sys.stderr); return 1
    cm = git("commit", "-m", msg)
    if cm.returncode != 0:
        print("git commit 失败：\n%s\n%s" % (cm.stdout.strip(), cm.stderr.strip()), file=sys.stderr)
        return 1
    print("committed: %s" % msg)
    print(git("log", "--oneline", "-1").stdout.strip())
    return 0


# ---------------- 本地服务（html 的取数通道）----------------

def cmd_serve(a) -> int:
    """起本地 HTTP 服务：html「显示面板」从这里取 DB 数据（用户 2026-10-07 选定的方案 A）。

    路由：
        /            显示面板（HTML，从 /api/tasks 拉数据）
        /api/tasks   全部任务（JSON）
        /api/stats   统计（JSON）
        /api/task/N  单条（JSON）
    """
    import json as _json
    from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

    def tasks_payload():
        c = conn()
        try:
            rw = _rework_counts()  # tl2486：返修次数随任务下发（changelog 只读聚合，非 DB 字段）
            out = []
            for r in c.execute("SELECT * FROM tasks ORDER BY num"):
                d = {k: r[k] for k in r.keys()}
                d["rework"] = rw.get(int(r["num"]), 0)
                out.append(d)
            return out
        finally:
            close(c)

    class H(BaseHTTPRequestHandler):
        def _send(self, code, body, ctype="application/json; charset=utf-8"):
            data = body.encode("utf-8") if isinstance(body, str) else body
            self.send_response(code)
            self.send_header("Content-Type", ctype)
            self.send_header("Content-Length", str(len(data)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(data)

        def do_GET(self):
            p = self.path.split("?")[0].rstrip("/") or "/"
            if p == "/":
                return self._send(200, PAGE_HTML, "text/html; charset=utf-8")
            if p == "/api/tasks":
                return self._send(200, _json.dumps(tasks_payload(), ensure_ascii=False, default=str))
            if p == "/api/stats":
                c = conn()
                try:
                    st = {r["status"]: r["n"] for r in
                          c.execute("SELECT status, COUNT(*) n FROM tasks GROUP BY status")}
                finally:
                    close(c)
                return self._send(200, _json.dumps({"status": st, "cn": CN}, ensure_ascii=False))
            m = re.match(r"^/api/task/(\d+)$", p)
            if m:
                c = conn()
                try:
                    r = c.execute("SELECT * FROM tasks WHERE num=?", (int(m.group(1)),)).fetchone()
                finally:
                    close(c)
                if not r:
                    return self._send(404, _json.dumps({"error": "not found"}, ensure_ascii=False))
                d = {k: r[k] for k in r.keys()}
                d["rework"] = _rework_counts().get(int(r["num"]), 0)  # tl2486
                return self._send(200, _json.dumps(d, ensure_ascii=False, default=str))
            return self._send(404, _json.dumps({"error": "no route"}, ensure_ascii=False))

        def log_message(self, fmt, *args):
            if a.verbose:
                sys.stderr.write("  [http] %s\n" % (fmt % args))

    srv = ThreadingHTTPServer((a.host, a.port), H)
    print("tl serve: http://%s:%d/   （Ctrl+C 停止）" % (a.host, a.port))
    print("  数据源 %s（只读）" % DB_PATH)
    print("  显示面板每次都从 DB 取数 —— 不需要重新导出")
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        print("\nstopped")
    finally:
        srv.server_close()
    return 0


# ---------------- 历史标题一次性清洗 ----------------

def cmd_clean_titles(a) -> int:
    """把 DB 里带 md 格式噪声的 title 清洗成干净版（用户 2026-10-07 选 A：清洗一次，可逆）。"""
    c = conn(write=not a.dry_run)
    try:
        rows = c.execute("SELECT num,title FROM tasks ORDER BY num").fetchall()
        ch = []
        for r in rows:
            old = r["title"] or ""
            new = clean_title(old)
            if new and new != old:
                ch.append((int(r["num"]), old, new))
        if not ch:
            print("clean-titles: 无需清洗（%d 条 title 已是干净版）" % len(rows))
            return 0
        print("clean-titles %s：%d 条需清洗（共 %d）"
              % ("DRY-RUN（未写入）" if a.dry_run else "已写入", len(ch), len(rows)))
        for num, o, nw in ch[:25]:
            print("  任务 %-5d %s" % (num, o[:56]))
            print("        -> %s" % nw[:56])
        if len(ch) > 25:
            print("  …（还有 %d 条）" % (len(ch) - 25))
        if not a.dry_run:
            for num, _o, nw in ch:
                # 596：不再静默截断到 200 字——完整存储，超长只告警
                if len(nw) > 200:
                    print("[warn] 任务 %d 清洗后标题 %d 字（>200），完整写入不截断" % (num, len(nw)))
                c.execute("UPDATE tasks SET title=? WHERE num=?", (nw, num))
                _log_change(num, "title", "", nw[:120])
            c.commit()
            print("\n=> 已清洗 %d 条；建议 `tl export` 刷新视图，然后 `tl commit -m \"tl: title 清洗\"`" % len(ch))
        else:
            print("\n--dry-run：未写入。去掉 --dry-run 真正执行。")
        return 0
    finally:
        close(c, write=not a.dry_run)


# ---------------- 数据安全：dump / backup / restore / log（用户 2026-10-07 定）----------------
#
# ⚠️ 背景：用户提醒「注意做好数据备份，因为 db 不在 git 库内」。
# `.gitignore` 排除 `*.db` 的原理由（「派生索引，随时可重建」）在新架构下已失效 —— DB 是权威源，
# `tl add` 建的任务、`tl set` 改的状态都只存在于 DB。
#
# 用户随后定策：「db 还是不能进 git，否则会膨胀的厉害，建议用滚动备份的方式，保留若干个副本（建议值 5 个）」。
# ⇒ 最终三层：
#     ① 滚动备份 `_backup-YYYYMMDD-HHMM/`（db + 可读 sql，保留 5 份）—— 负责**能恢复**，不进 git；
#     ② `changelog.tsv`（一行一变更）—— 负责**可追溯**，**进 git**；
#     ③ `tl doctor` —— 一次体检，把上面两层 + git 状态都看一遍。

def _backup_dirs():
    home = _tl_home()  # tl2190②③：备份随 db 目录（--db 换库即项目内备份，不混全局）
    return sorted([x for x in os.listdir(home) if x.startswith("_backup-") and
                   os.path.isdir(os.path.join(home, x))])


def _newest_backup_dir(mk=False):
    import datetime as _dt
    home = _tl_home()
    dirs = _backup_dirs()
    if dirs and not mk:
        return os.path.join(home, dirs[-1])
    d = os.path.join(home, "_backup-%s" % _dt.datetime.now().strftime("%Y%m%d-%H%M"))
    os.makedirs(d, exist_ok=True)
    return d


def cmd_dump(a) -> int:
    """导出 SQL 文本（默认落到最近的 _backup-*/ 内，**不进 git**）。

    ⚠️ 用户决策：db 与 sql dump 都**不进 git**（二进制/大文件会膨胀）；
    需要进 git 的是 `changelog.tsv`（一行一变更，体积极小）。
    """
    import datetime as _dt
    out = a.out or os.path.join(_newest_backup_dir(mk=True), "tasklist.sql")
    if not os.path.exists(DB_PATH):
        print("错误：找不到 %s" % DB_PATH, file=sys.stderr); return 1
    con = sqlite3.connect(DB_PATH)
    try:
        lines = list(con.iterdump())
    finally:
        con.close()
    with open(out, "w", encoding="utf-8", newline="\n") as f:
        f.write("-- tasklist SQL dump（权威源快照；可读、可作为恢复源）\n")
        f.write("-- generated: %s\n-- source: %s\n" % (
            _dt.datetime.now().strftime("%Y-%m-%d %H:%M:%S"), DB_PATH))
        f.write("-- 用法：tl restore <本文件> --yes\n")
        f.write("PRAGMA foreign_keys=OFF;\nBEGIN TRANSACTION;\n")
        for ln in lines:
            if ln.startswith("BEGIN TRANSACTION") or ln.startswith("COMMIT"):
                continue
            f.write(ln + "\n")
        f.write("COMMIT;\n")
    rows = sum(1 for ln in lines if ln.startswith("INSERT INTO"))
    print("[dump] %s  (%d INSERT, %.1f KB)" % (out, rows, os.path.getsize(out) / 1024))
    print("       => 可读备份（**不进 git**）；追溯请用 `tl log`（changelog.tsv 进 git）")
    return 0


def cmd_backup(a) -> int:
    """滚动备份到 _backup-YYYYMMDD-HHMM/（db + 可读 sql），保留最近 N 份（默认 5）。"""
    import datetime as _dt
    import shutil
    if not os.path.exists(DB_PATH):
        print("错误：找不到 %s" % DB_PATH, file=sys.stderr); return 1
    tag = (_dt.datetime.now().strftime("%Y%m%d-%H%M%S") if a.stamp
           else _dt.datetime.now().strftime("%Y%m%d-%H%M"))
    d = os.path.join(_tl_home(), "_backup-%s" % tag)  # tl2190②③：备份随 db 目录
    os.makedirs(d, exist_ok=True)
    dst = os.path.join(d, "tasklist.db")
    # 用 sqlite 的 backup API（不是文件拷贝）：WAL 模式下拷文件可能拿到不一致的页
    src = sqlite3.connect(DB_PATH)
    try:
        out = sqlite3.connect(dst)
        try:
            src.backup(out)
        finally:
            out.close()
    finally:
        src.close()
    print("[backup] %s  (%.1f KB)" % (dst, os.path.getsize(dst) / 1024))
    try:
        cmd_dump(type("X", (), {"out": os.path.join(d, "tasklist.sql")})())
    except Exception as e:
        print("  警告：SQL dump 失败（%s）" % e, file=sys.stderr)
    dirs = _backup_dirs()
    keep = a.keep if getattr(a, "keep", None) else BACKUP_KEEP
    if len(dirs) > keep:
        for old in dirs[: len(dirs) - keep]:
            shutil.rmtree(os.path.join(_tl_home(), old), ignore_errors=True)
            print("  pruned %s" % old)
    print("  现有备份 %d 份（保留上限 %d）" % (len(_backup_dirs()), keep))
    return 0


def cmd_restore(a) -> int:
    """从 SQL dump 或二进制快照恢复（**恢复前自动备份当前**）。"""
    import shutil
    src = a.from_path
    if not os.path.exists(src):
        print("错误：找不到 %s" % src, file=sys.stderr); return 1
    if not a.yes:
        print("即将用 %s 覆盖 %s" % (src, DB_PATH))
        print("（恢复前会自动备份当前 DB）")
        print("确认请加 --yes")
        return 2
    try:
        cmd_backup(type("X", (), {"stamp": True, "keep": BACKUP_KEEP})())
    except Exception as e:
        print("警告：恢复前备份失败（%s），继续" % e, file=sys.stderr)
    if src.lower().endswith(".db"):
        shutil.copy2(src, DB_PATH)
        print("[restore] 已从二进制快照恢复：%s" % src)
    else:
        con = sqlite3.connect(DB_PATH)
        try:
            con.executescript(open(src, encoding="utf-8").read())
            con.commit()
        finally:
            con.close()
        print("[restore] 已从 SQL dump 恢复：%s" % src)
    c = conn()
    try:
        print("  当前任务数：%d" % c.execute("SELECT COUNT(*) FROM tasks").fetchone()[0])
    finally:
        close(c)
    _log_change(0, "restore", "", src)
    return 0


def cmd_log(a) -> int:
    """查看变更日志（changelog.tsv，**进 git**）。"""
    if not os.path.exists(CHANGELOG):
        print("尚无变更日志（%s）" % CHANGELOG)
        return 0
    lines = open(CHANGELOG, encoding="utf-8").read().splitlines()
    body = [l for l in lines if l and not l.startswith("#")]
    if getattr(a, "num", None) is not None:
        body = [l for l in body if l.split("\t")[1:2] == [str(a.num)]]
    if getattr(a, "limit", None):
        body = body[-a.limit:]
    print("%d 条变更（changelog.tsv；最近在末）：" % len(body))
    for l in body:
        p = l.split("\t")
        if len(p) >= 5:
            print("  %s  任务 %-5s %-11s %s -> %s" % (p[0], p[1], p[2], p[3][:32], p[4][:42]))
    return 0


def cmd_doctor(a) -> int:
    """一键体检：check + 备份/dump/日志新鲜度 + git 状态。**agent 上手第一件事跑它。**
    tl2190②③⑨：备份与 git 体检锚定 db 所在目录（_tl_home()），全局库/`--dir` 用法
    逐字回归；`--db` 换库后整段体检随库走，不再看全局目录。"""
    import time as _t
    import subprocess
    home = _tl_home()
    print("=== tl doctor ===")
    print("目录   %s" % TLDIR)
    if os.path.normcase(home) != os.path.normcase(os.path.normpath(TLDIR)):
        print("数据根 %s（随 db 目录——号段/日志/备份/git 体检均以此为准，tl2190②③）" % home)
    print("数据库 %s" % (("%s  (%.1f KB)" % (DB_PATH, os.path.getsize(DB_PATH) / 1024))
                        if os.path.exists(DB_PATH) else "(缺失!)"))
    print("日志   %s" % (CHANGELOG if os.path.exists(CHANGELOG) else "(无，首次写操作会自动建)"))
    rc = cmd_check(a)
    dirs = _backup_dirs()
    if dirs:
        age_h = (_t.time() - os.path.getmtime(os.path.join(home, dirs[-1]))) / 3600
        print("[%s] 最新备份 %s（%.1f 小时前，共 %d 份，上限 %d）"
              % ("ok" if age_h < 24 else "warn(>24h)", dirs[-1], age_h, len(dirs), BACKUP_KEEP))
        sqlp = os.path.join(home, dirs[-1], "tasklist.sql")
        if os.path.exists(sqlp):
            print("[ok] 同目录含可读 SQL（不进 git）")
    else:
        print("[warn] 没有任何备份 —— db 不在 git 内，建议 `tl backup`")
    # tl2190⑨：区分「tl 数据仓未提交」vs「宿主项目仓未提交」。旧版一律
    # `git -C TLDIR status` 并把未提交数关联 tl commit 提示——项目自有库场景
    # TLDIR 无 .git，status 报的是宿主仓全部脏文件（card-game 实测 464 项），
    # 误导执行者跑 tl commit 解决宿主仓问题（tl commit 1746 Q2 后只管 tl 数据兜底）。
    top = subprocess.run(["git", "-C", home, "rev-parse", "--show-toplevel"],
                         capture_output=True, text=True, encoding="utf-8", errors="replace")
    if top.returncode != 0:
        print("[info] %s 不是 git 仓库（tl 数据无 git 追踪，数据安全走 `tl backup`）" % home)
    else:
        repo_top = os.path.normpath(top.stdout.strip() or "")
        is_tl_repo = os.path.normcase(repo_top) == os.path.normcase(os.path.normpath(home))
        g = subprocess.run(["git", "-C", home, "status", "--short"], capture_output=True,
                           text=True, encoding="utf-8", errors="replace")
        dirty = [l for l in g.stdout.splitlines() if l.strip()] if g.returncode == 0 else []
        if is_tl_repo:
            print("[%s] git（tl 数据仓）：%d 项未提交%s" % ("ok" if not dirty else "warn", len(dirty),
                                                          "" if not dirty else "  => `tl commit -m \"...\"`"))
        else:
            print("[info] tl 数据目录无自有 git（归属宿主仓 %s）；宿主仓 %d 项未提交——与 tl 数据无关，"
                  "如需提交走宿主仓 git（tl commit 只管 tl 数据仓/滚动备份）" % (repo_top, len(dirty)))
    return rc


# ---------------- CLI ----------------

def build():
    p = argparse.ArgumentParser(prog="tl", description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--dir", help="tl 目录（默认 docs/tasklist，或 $TL_DIR）")
    p.add_argument("--db", help="数据库路径（默认 <dir>/tasklist.db，或 $TL_DB）")
    sub = p.add_subparsers(dest="cmd", required=True)

    s = sub.add_parser("next", help="取号（claim 台账 + 跨进程锁防竞态）")
    s.add_argument("--peek", action="store_true", help="只看不占")
    s.add_argument("--release", type=int, metavar="N", help="释放误占的号")
    s.set_defaults(fn=cmd_next)

    s = sub.add_parser("add", help="建任务（写 DB）；--domain/--prio 必填（20261205 用户令：漏传产生空字段件 tl2045 判例）；返回值自动附「相关历史任务」召回段（tl2269 查重提示，仅提示不拦截）")
    s.add_argument("title")
    s.add_argument("--num", type=int, help="指定编号（默认自动取 max(库内最大号, 本库预占台账)+1；"
                    "台账随 db 所在目录，--db 换库即独立号段——tl2190②⑤）")
    s.add_argument("--status", default="pending", choices=STATUSES)
    s.add_argument("--domain", required=True, help="领域（必填），如 UI与交互 / 执行引擎与上下文")
    s.add_argument("--prio", "--priority", dest="prio", required=True, help="必填，如 P0/P1/P2（--priority 为别名）")
    s.add_argument("--created", default="", help="立项日期 YYYY-MM-DD")
    s.add_argument("--body", default="", help="正文（Markdown；短文本用）")
    s.add_argument("--body-file", default=None, help="从文件读正文（推荐；>8KB 长文必用——"
                    "Windows 命令行 ≈8KB 截断红线，tl2190①）")
    s.add_argument("--experimental", action="store_true")
    s.set_defaults(fn=cmd_add)

    s = sub.add_parser("set", help="改状态（写 DB）；只给 --note / --target 时单独补备注或排期")
    s.add_argument("num", type=int)
    s.add_argument("status", nargs="?", default=None, choices=STATUSES,
                   help="目标状态；省略则只更新 --note / --target（不改状态）")
    s.add_argument("--note", default="", help="partial 填 leftover / blocked 填原因 / 其他填 commit")
    s.add_argument("--watch-days", type=int, default=0)
    s.add_argument("--target", default=None, metavar="PACK|clear",
                   help="tl2420 目标版本：包号（须在 versions 表内）/ clear|none|0=清空未排期；"
                        "已出包（released）拒改；target-only 时不动状态与备注")
    s.set_defaults(fn=cmd_set)

    s = sub.add_parser("edit", help="改正文/标题/领域/优先级/编号（正文建议用 --body-file）")
    s.add_argument("num", type=int)
    s.add_argument("--title", default=None)
    s.add_argument("--domain", default=None)
    s.add_argument("--prio", "--priority", dest="prio", default=None)
    s.add_argument("--body", default=None, help="正文（短文本用）")
    s.add_argument("--body-file", default=None, help="从文件读正文（推荐，避免 shell 转义）")
    s.add_argument("--renum", type=int, default=None, metavar="NEW_NUM",
                   help="改号到 NEW_NUM（tl2190⑧：事务内查重+changelog 留痕；撞已有号/预占号拒绝）")
    s.set_defaults(fn=cmd_edit)

    s = sub.add_parser("del", aliases=["rm"],
                       help="删除任务（默认软删：status→cancelled 行保留留痕；--hard 物理删+changelog 留痕，tl2190⑥）")
    s.add_argument("num", type=int)
    s.add_argument("--hard", action="store_true", help="物理删（行移除不可逆；changelog 留唯一痕——回收语义）")
    s.set_defaults(fn=cmd_del)

    s = sub.add_parser("show", help="看单条详情")
    s.add_argument("num", type=int)
    s.set_defaults(fn=cmd_show)

    s = sub.add_parser("list", help="列表")
    s.add_argument("--status", nargs="*", choices=STATUSES)
    s.add_argument("--domain", default="")
    s.add_argument("--prio", default="")
    s.add_argument("--target", default="", metavar="PACK|none",
                   help="tl2420 排期筛选：包号数字 / none|unassigned（未排期）")
    s.add_argument("--limit", type=int, default=40)
    s.set_defaults(fn=cmd_list)

    s = sub.add_parser("search", help="搜索标题与正文")
    s.add_argument("keyword")
    s.set_defaults(fn=cmd_search)

    s = sub.add_parser("stats", help="统计")
    s.set_defaults(fn=cmd_stats)

    s = sub.add_parser("export", help="DB -> xlsx（工作区）+ html（显示面板）")
    s.add_argument("--out", help="xlsx 输出路径")
    s.add_argument("--html", action="store_true", help="同时输出 html")
    s.add_argument("--no-html", action="store_true", help="只出 xlsx")
    s.add_argument("--no-xlsx", action="store_true", help="只出看板 html（tl2363：面板自动刷新通道；"
                   "大库跳过 xlsx 逐格样式，秒级→亚秒级）")
    s.set_defaults(fn=cmd_export)

    s = sub.add_parser("sync", help="xlsx（工作区）-> DB（回写）")
    s.add_argument("--out", help="xlsx 路径")
    s.add_argument("--dry-run", action="store_true", help="只看差异不写入")
    s.set_defaults(fn=cmd_sync)

    s = sub.add_parser("check", help="一致性校验；带 --target <包号> 时改做按包排期检查（列 pending 件）")
    s.add_argument("--target", type=int, default=None, metavar="PACK",
                   help="按包排期检查：列出该包 pending 件（在推进的包不得留 pending）；有则 rc=1")
    s.add_argument("--fix", action="store_true", help="把列出的 pending 逐件转 in_progress（默认只报告）")
    s.add_argument("--note", default="", help="--fix 时写入的备注（默认空）")
    s.set_defaults(fn=cmd_check)

    s = sub.add_parser("commit", help="git 提交（tl 是独立仓库，手动提交保数据安全）")
    s.add_argument("-m", "--message", default="", help="提交信息（默认自动生成）")
    s.add_argument("--dry-run", action="store_true", help="只看待提交清单")
    s.add_argument("--no-backup", action="store_true", help="提交前不滚动备份")
    s.set_defaults(fn=cmd_commit)

    s = sub.add_parser("log", help="查看变更日志（changelog.tsv，进 git）")
    s.add_argument("--num", type=int, help="只看某任务的变更")
    s.add_argument("--limit", type=int, default=40)
    s.set_defaults(fn=cmd_log)

    s = sub.add_parser("dump", help="导出 SQL 文本（落 _backup-*/，不进 git）")
    s.add_argument("--out", help="输出路径（默认最近的 _backup-*/tasklist.sql）")
    s.set_defaults(fn=cmd_dump)

    s = sub.add_parser("backup", help="滚动备份（db + 可读 SQL，保留 N 份，不进 git）")
    s.add_argument("--keep", type=int, default=BACKUP_KEEP, help="保留份数（默认 %d，用户定）" % BACKUP_KEEP)
    s.add_argument("--stamp", action="store_true", help="目录名精确到秒（默认到分）")
    s.set_defaults(fn=cmd_backup)

    s = sub.add_parser("restore", help="从 SQL dump 或二进制快照恢复（先自动备份当前）")
    s.add_argument("from_path", metavar="FILE", help="tasklist.sql 或 tasklist.db")
    s.add_argument("--yes", action="store_true", help="确认覆盖当前 DB")
    s.set_defaults(fn=cmd_restore)

    s = sub.add_parser("doctor", help="一键体检（agent 上手第一件事跑它）")
    s.set_defaults(fn=cmd_doctor)

    s = sub.add_parser("serve", help="起本地服务：html 显示面板从这里实时取数")
    s.add_argument("--host", default="127.0.0.1")
    s.add_argument("--port", type=int, default=DEFAULT_PORT)
    s.add_argument("--verbose", action="store_true", help="打印每条 HTTP 请求")
    s.set_defaults(fn=cmd_serve)

    s = sub.add_parser("clean-titles", help="一次性清洗 DB 里带 md 格式噪声的 title")
    s.add_argument("--dry-run", action="store_true", help="只看会改什么")
    s.set_defaults(fn=cmd_clean_titles)

    s = sub.add_parser("import-md", help="过渡期：md -> DB 一次性迁移（复用旧 scan）")
    s.add_argument("--apply", action="store_true", help="真正执行（默认 dry-run）")
    s.set_defaults(fn=cmd_import_md)

    s = sub.add_parser("version", help="tl2420 版本登记表（versions）：list/seed/lock/set/add")
    vsub = s.add_subparsers(dest="version_cmd", required=True)
    v = vsub.add_parser("list", help="列全表（pack 倒序）")
    v.set_defaults(fn=cmd_version)
    v = vsub.add_parser("seed", help="仅旧库初始化，跳过已有版本。需同时回填时直接运行 migrate-target")
    v.add_argument("--from-xlsx", required=True, help="矩阵 xlsx 路径（读「总览」页）")
    v.add_argument("--apply", action="store_true", help="真正执行（默认 dry-run）")
    v.set_defaults(fn=cmd_version)
    v = vsub.add_parser("lock", help="出包收尾：包置 released + 写 version/date（幂等；锁定后该包 target 拒改/拒新排；该包仍有 pending 默认拒）")
    v.add_argument("pack", type=int, help="包号")
    v.add_argument("--version", default=None, help="版本串（如 1.38.3-20261222-2020；缺省保留表中现值）")
    v.add_argument("--date", default=None, help="出包日期 YYYY-MM-DD（缺省保留表中现值）")
    v.add_argument("--force", action="store_true", help="该包仍有 pending 时强制锁定（changelog 记 force）")
    v.set_defaults(fn=cmd_version)
    v = vsub.add_parser("set", help="改版本元数据（同包返修重出/勘误：version/date/status/note）")
    v.add_argument("pack", type=int, help="包号")
    v.add_argument("--version", default=None)
    v.add_argument("--date", default=None)
    v.add_argument("--status", default=None, choices=VERSION_STATUSES)
    v.add_argument("--note", default=None)
    v.set_defaults(fn=cmd_version)
    v = vsub.add_parser("add", help="新登记一个包（planned；包169 起用）")
    v.add_argument("pack", type=int, help="包号")
    v.add_argument("--note", default="", help="备注")
    v.set_defaults(fn=cmd_version)

    s = sub.add_parser("migrate-target", help="仅旧库初始化，只回填本次新增包中的未排期任务，默认预演")
    s.add_argument("--from-xlsx", required=True, help="矩阵 xlsx 路径（总览 seed + 包页回填数据源）")
    s.add_argument("--packs", default="", help="回填的包号列表（逗号分隔如 167,168；缺省=只 seed 不回填）")
    s.add_argument("--apply", action="store_true", help="真正执行（默认 dry-run；apply 前自动备份）")
    s.set_defaults(fn=cmd_migrate_target)
    return p


def main() -> int:
    global PAGE_HTML
    a = build().parse_args()
    if a.cmd == "export" and not a.no_html:
        a.html = True
    # 页面里的状态中文名从 CN 注入（单一来源，避免两处维护）
    _ensure_dir_override(a)
    PAGE_HTML = PAGE_HTML.replace("__CN__", json.dumps(CN, ensure_ascii=False))
    if getattr(a, "port", None) is None:
        a.port = DEFAULT_PORT
    rc = a.fn(a)
    _auto_board_refresh(a, rc)  # tl2363：写后自动刷新看板（纯优化层，失败不影响 rc）
    return rc


if __name__ == "__main__":
    raise SystemExit(main())
