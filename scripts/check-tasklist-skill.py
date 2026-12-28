"""Check the shipped tasklist skill, optionally against a read-only installation."""

from __future__ import annotations

import argparse
import os
from pathlib import Path
import re
import sqlite3
import subprocess
import sys
from tempfile import TemporaryDirectory


BUILTIN = (Path(__file__).resolve().parents[1] / "internal" / "skill"
           / "builtincontent" / "ll-tasklist-management")
FILES = ("SKILL.md", "tl.py", "_tl_lock.py")


def check_migration(root, run):
    """Only use a synthetic workbook and a separate legacy database."""
    from openpyxl import Workbook

    book = Workbook()
    book.active.title = "总览"
    book.active.append(["标题"])
    book.active.append(["说明"])
    book.active.append(["包", "版本", "版本日期"])
    for pack in (167, 168):
        book.active.append([f"包{pack}", "待定", "待定", "", "", "开发中"])
        page = book.create_sheet(f"包{pack}")
        page["A4"] = "tl9001"
    book.active.append(["包169", "待定", "待定", "", "", "开发中"])
    workbook = root / "legacy.xlsx"
    book.save(workbook)
    book.close()
    legacy = root / "legacy"
    legacy.mkdir()
    db = legacy / "tasklist.db"
    conn = sqlite3.connect(db)
    try:
        conn.execute("CREATE TABLE tasks (num INTEGER PRIMARY KEY, status TEXT NOT NULL)")
        conn.execute("INSERT INTO tasks VALUES (9001, 'pending')")
        conn.commit()
    finally:
        conn.close()
    before = db.read_bytes()
    migrate = ("--dir", str(legacy), "migrate-target", "--from-xlsx", str(workbook),
               "--packs", "167,168")
    seed = ("--dir", str(legacy), "version", "seed", "--from-xlsx", str(workbook))
    run(*migrate)
    run(*seed)
    run(*migrate[:-1], "167,169", "--apply", reject="取消迁移")
    if db.read_bytes() != before:
        raise ValueError("preview changed the legacy database")
    run(*migrate, "--apply")
    conn = sqlite3.connect(db.as_uri() + "?mode=ro", uri=True)
    try:
        target = conn.execute("SELECT target_pack FROM tasks WHERE num=9001").fetchone()
        if target != (167,):
            raise ValueError(f"cross-pack duplicate did not keep first pack 167: {target}")
    finally:
        conn.close()
    run("--dir", str(legacy), "set", "9001", "--target", "168")
    run(*migrate, "--apply")
    conn = sqlite3.connect(db.as_uri() + "?mode=ro", uri=True)
    try:
        target = conn.execute("SELECT target_pack FROM tasks WHERE num=9001").fetchone()
        if target != (168,):
            raise ValueError(f"repeated import overwrote a changed assignment: {target}")
    finally:
        conn.close()
    run("--dir", str(legacy), "set", "9001", "--target", "clear")
    run("--dir", str(legacy), "version", "lock", "167", "--version", "kept")
    run(*seed, "--apply")
    run(*migrate, "--apply")
    conn = sqlite3.connect(db.as_uri() + "?mode=ro", uri=True)
    try:
        version = conn.execute("SELECT status, version FROM versions WHERE pack=167").fetchone()
        target = conn.execute("SELECT target_pack FROM tasks WHERE num=9001").fetchone()
        if version != ("released", "kept") or target != (None,):
            raise ValueError(f"repeated import overwrote a cleared assignment or release lock: {version}, {target}")
    finally:
        conn.close()


def check_rework(root: Path, run):
    """Keep tl2486 repair counts visible in fresh embedded skill installs."""
    tasks = {}
    for title in ("never-reworked", "once-reworked", "twice-reworked"):
        output = run("add", title, "--domain", "test", "--prio", "P2")
        matches = [line for line in output.splitlines()
                   if line.startswith("created: 任务 ") and line.endswith(" " + title)]
        if len(matches) != 1:
            raise ValueError(f"could not identify the created task {title!r}: {output}")
        num = matches[0].removeprefix("created: 任务 ").split(" ", 1)[0]
        if not num.isdigit():
            raise ValueError(f"invalid created task number for {title!r}: {matches[0]}")
        tasks[title] = num
    if len(set(tasks.values())) != 3:
        raise ValueError(f"sample tasks did not receive unique numbers: {tasks}")

    never_num = tasks["never-reworked"]
    once_num = tasks["once-reworked"]
    twice_num = tasks["twice-reworked"]
    run("set", once_num, "in_progress")
    run("set", once_num, "in_progress")
    run("set", once_num, "done")
    run("set", once_num, "in_progress", "--note", "returned with note")
    run("set", twice_num, "in_progress")
    run("set", twice_num, "done")
    run("set", twice_num, "in_progress")
    run("set", twice_num, "done")
    run("set", twice_num, "watching")
    run("set", twice_num, "in_progress")

    def rework_line(num: str) -> str:
        output = run("show", num)
        lines = [line for line in output.splitlines() if line.lstrip().startswith("rework")]
        if len(lines) != 1:
            raise ValueError(f"task {num} did not show one rework summary: {output}")
        return lines[0]

    def rework_counts(line: str) -> tuple[int, int, int, int | None]:
        match = re.fullmatch(
            r"\s*rework\s+(\d+) 次（done→in_progress (\d+) \+ watching→in_progress (\d+)）"
            r"(?:\s+🔁(\d+))?\s*", line,
        )
        if match is None:
            raise ValueError(f"unexpected rework summary format: {line}")
        total, done_count, watching_count, badge = match.groups()
        return int(total), int(done_count), int(watching_count), int(badge) if badge else None

    never = rework_line(never_num)
    once = rework_line(once_num)
    twice = rework_line(twice_num)
    if rework_counts(never) != (0, 0, 0, None):
        raise ValueError(f"unreworked task was counted or highlighted: {never}")
    if rework_counts(once) != (1, 1, 0, None):
        raise ValueError(f"single repair was counted or highlighted incorrectly: {once}")
    if rework_counts(twice) != (2, 1, 1, 2):
        raise ValueError(f"two repair sources were not counted and highlighted: {twice}")

    rows = run("list", "--limit", "0")
    by_title = {title: next((line for line in rows.splitlines() if title in line), "")
                for title in tasks}
    if not by_title["never-reworked"] or "🔁" in by_title["never-reworked"]:
        raise ValueError("unreworked task was missing or highlighted in list output")
    if not by_title["once-reworked"] or "🔁" in by_title["once-reworked"]:
        raise ValueError("single-repair task was missing or highlighted in list output")
    if "🔁2" not in by_title["twice-reworked"]:
        raise ValueError("two-repair task was not highlighted in list output")

    run("export", "--html", "--no-xlsx")
    html = (root / "data" / "tasklist.html").read_text(encoding="utf-8")
    tr_fragments = html.split("<tr ")
    for title, num, count, badge in (
            ("never-reworked", never_num, 0, False),
            ("once-reworked", once_num, 1, False),
            ("twice-reworked", twice_num, 2, True)):
        matches = [fragment.split("</tr>", 1)[0] for fragment in tr_fragments
                   if (f'<td class="c">{num}</td>' in fragment
                       or f'<td class="c">{num} <span class="rw"' in fragment)
                   and f'<td>{title}</td>' in fragment]
        if len(matches) != 1:
            raise ValueError(f"expected one board row for {title} (task {num}), found {len(matches)}")
        row = matches[0]
        marker_ok = f"🔁{count}</span>" in row if badge else "🔁" not in row
        if f'data-rw="{count}"' not in row or not marker_ok:
            raise ValueError(f"unexpected board repair data for {title} (task {num}): {row}")


def check(installed: Path | None, migration: bool) -> None:
    # Fresh installs render Markdown with LF even on Windows.
    contents = {name: (BUILTIN / name).read_text(encoding="utf-8") for name in FILES}
    if installed is not None:
        if installed.samefile(BUILTIN):
            raise ValueError("expected a separate installation, got the source directory")
        different = [name for name, text in contents.items()
                     if (installed / name).read_text(encoding="utf-8") != text]
        if different:
            raise ValueError(f"{installed} differs from {BUILTIN}: {', '.join(different)}")

    # Never execute a user's installed copy. Isolate both TL_DIR and the
    # script-relative lock, even when the developer has TL_DB configured.
    with TemporaryDirectory(prefix="rx-skill-check-") as tmp:
        root = Path(tmp)
        source = root / "skill"
        source.mkdir()
        for name, text in contents.items():
            (source / name).write_bytes(text.encode("utf-8"))
        env = {k: v for k, v in os.environ.items() if not k.upper().startswith("TL_")}
        env.update(TL_DIR=str(root / "data"), TL_NO_AUTO_BOARD="1", PYTHONUTF8="1")

        def run(*args: str, reject: str = "") -> str:
            result = subprocess.run(
                [sys.executable, "-B", str(source / "tl.py"), *args], cwd=root,
                env=env, capture_output=True, encoding="utf-8", timeout=30,
            )
            output = result.stdout + result.stderr
            if reject:
                if result.returncode == 1 and reject in output:
                    return output
            elif result.returncode == 0:
                return output
            raise ValueError(f"tl {args} exited {result.returncode}: {output.strip()}")

        run("version", "add", "1")
        run("version", "add", "2")
        run("add", "sample", "--domain", "test", "--prio", "P2")
        run("add", "outside", "--domain", "test", "--prio", "P2")
        run("set", "1", "--target", "1")
        assigned = run("list", "--target", "1", "--limit", "0")
        unassigned = run("list", "--target", "none", "--limit", "0")
        if ("sample" not in assigned or "outside" in assigned
                or "outside" not in unassigned or "sample" in unassigned):
            raise ValueError("pack filters did not separate assigned and unassigned tasks")
        check_rework(root, run)
        run("set", "1", "--note", "old-note")
        run("set", "1", "--note", "new-note")
        shown = run("show", "1")
        if "old-note" in shown or "new-note" not in shown or "(pending)" not in shown:
            raise ValueError("note replacement changed status or preserved stale content")
        run("version", "lock", "1", "--version", "sample", "--date", "2026-12-25")
        run("version", "set", "1", "--version", "replacement", "--date", "2026-12-26")
        if not any("replacement" in line and "released" in line
                   for line in run("version", "list").splitlines()):
            raise ValueError("the replacement release lost its lock")
        run("set", "1", "--target", "clear", reject="released")
        run("set", "1", "--target", "2", reject="released")
        run("set", "2", "--target", "1", reject="released")
        if "sample" not in run("list", "--target", "1") or "outside" not in run("list", "--target", "none"):
            raise ValueError("rejected assignment changed the database")
        if migration:
            check_migration(root, run)

    for marker in ("tasks.target_pack", "version lock", "--target", "Non-goals",
                   "返修 ≥2 次", "低于 2 次不标"):
        if marker not in contents["SKILL.md"]:
            raise ValueError(f"SKILL.md is missing {marker!r}")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--installed-dir", type=Path, help="compare these three files too")
    parser.add_argument("--migration", action="store_true", help="test legacy import with openpyxl")
    args = parser.parse_args()
    try:
        check(args.installed_dir, args.migration)
    except (OSError, ValueError, subprocess.TimeoutExpired, ImportError, sqlite3.Error) as exc:
        print(f"FAIL: {exc}", file=sys.stderr)
        return 1
    print(f"PASS: {BUILTIN} (isolated pack assignment, lock, and repair count)")
    if args.installed_dir is not None:
        print(f"PASS: {args.installed_dir} matches all three files")
    return 0


if __name__ == "__main__":
    sys.exit(main())
