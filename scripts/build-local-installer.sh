#!/bin/bash
# build-local-installer.sh — local Windows installer build (win-amd64).
#
# NOTE on icon/version resources (2026-09-07):
#   The main reasonix-desktop.exe gets its icon embedded by wails itself
#   (build/windows/icon.ico), so runtime/taskbar icons are correct.
#   CI stamps version resources via cmd/windows-resource, which is NOT
#   committed to the repo (upstream build.sh references an untracked tool),
#   so local builds carry no version resource — cosmetic only.
#   Icon/version embedding: upstream stamps via cmd/windows-resource (never
#   committed). goversioninfo .syso does NOT link on go1.26 ("unknown
#   relocation type 7"), but github.com/akavel/rsrc works (pixel-verified
#   2026-09-08) — this script embeds icon.ico into all four helpers via rsrc.
#   Shortcuts in project.nsi also point their icon at the main exe.
#
# Usage:
#   scripts/build-local-installer.sh [VERSION] [--keep N] [--verify-notes FILE]
#                                    [--verify-baseline auto|COMMIT] [--no-ancestry]
#                                    [--no-realdata-smoke]
#     VERSION defaults to 1.38.3-<timestamp> (see below); --keep N (or env
#     REASONIX_VERSIONS_KEEP, default 5) sets how many newest versions/ trees
#     survive the post-build prune (task 411).
#   Release gates (tl2385: opt-in 改 fail-closed, 默认启用——包164/165 首发漏传
#   参数=门未启用的判例, 改为不显式越线就必然过门):
#     - notes 自动采用: --verify-notes 未传时自动采用 release-notes/FORK-<VERSION>.md
#       (notes 是出包必备件, AGENTS.md 纪律 8); 该文件也不存在 = FATAL。
#     - ancestry 门 (tl1760) 默认启用: --verify-baseline 缺省即 FATAL。取法:
#       上一包构建点 = 上一包 notes 入库提交
#         git log -1 --format=%H -- release-notes/FORK-<上一版>.md
#       或传 --verify-baseline auto 自动推导（排除本包 notes 后最新的日期形包
#       notes 的入库提交; 推导不到 = FATAL）。显式越线 = --no-ancestry（WARN 后
#       继续, 与 --allow-dirty / --allow-stale-notes 同款越线风格）。
#     - 真实数据冒烟门 (tl2397, 包165 出厂启动必崩的机制修复④) 默认启用: 在
#       ancestry 门后、构建段前, 用本机真实会话的只读副本跑一遍启动读路径冒烟
#       (TestStartupReadPathRealDataSmoke), 非零即 FATAL。源目录缺省探测
#       %APPDATA%/reasonix/projects (可用 REASONIX_REALDATA_SMOKE_SRC 覆盖);
#       不存在 (CI/其它机器) = 一行 WARN 后继续。显式越线 = --no-realdata-smoke
#       (WARN, 同款越线风格)。
#   REASONIX_BUILD_PREFLIGHT_ONLY=1: 只跑 preflight + fork-integrity + ancestry
#     + 真实数据冒烟四门, 门全绿即 exit 0 不进入构建（tl2385; 验门红绿不烧十分钟
#     构建, tl2397 冒烟门在该出口前接入——它本身就是门, preflight-only 照跑）。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CHANNEL="${REASONIX_CHANNEL:-stable}"

# --- version: first non-flag arg overrides desktop/wails.json productVersion;
# --- --keep N / REASONIX_VERSIONS_KEEP set the versions/ retention count.
VER=""
KEEP="${REASONIX_VERSIONS_KEEP:-5}"
VERIFY_NOTES=""
VERIFY_BASELINE=""
ALLOW_DIRTY=0
ALLOW_STALE_NOTES=0
SKIP_ANCESTRY=0
SKIP_REALDATA_SMOKE=0
while [ $# -gt 0 ]; do
	case "$1" in
		--keep)
			[ -n "${2:-}" ] || { echo "ERROR: --keep needs a number" >&2; exit 1; }
			KEEP="$2"; shift 2 ;;
		--keep=*)
			KEEP="${1#--keep=}"; shift ;;
		--verify-notes)
			[ -n "${2:-}" ] || { echo "ERROR: --verify-notes needs a release-notes file" >&2; exit 1; }
			VERIFY_NOTES="$2"; shift 2 ;;
		--verify-baseline)
			[ -n "${2:-}" ] || { echo "ERROR: --verify-baseline needs a commit (previous package build point) or 'auto'" >&2; exit 1; }
			VERIFY_BASELINE="$2"; shift 2 ;;
		--no-ancestry)
			SKIP_ANCESTRY=1; shift ;;
		--no-realdata-smoke)
			SKIP_REALDATA_SMOKE=1; shift ;;
		--allow-dirty)
			ALLOW_DIRTY=1; shift ;;
		--allow-stale-notes)
			ALLOW_STALE_NOTES=1; shift ;;
		*)
			if [ -z "$VER" ]; then VER="$1"; fi; shift ;;
	esac
done
if [ -z "$VER" ]; then
	# Task 171 batch lesson: a bare productVersion ("1.38.3") makes every build
	# overwrite the same staging/version.txt, so RestartAndUpdate has no unique
	# version to publish and the quick-switch list never grows. Auto-timestamp
	# instead — pass an explicit VERSION to override.
	VER="1.38.3-$(date +%Y%m%d-%H%M)"
fi
if [ -z "${VER:-}" ]; then
	echo "ERROR: could not resolve version (pass one: $0 1.34.0)" >&2
	exit 1
fi
# Task 180 hard gate: a bare productVersion (no timestamp suffix) would make every
# build overwrite the same staging/version.txt and break RestartAndUpdate + the
# quick-switch list. Refuse anything that does not carry a -YYYYMMDD-HHMM suffix.
case "$VER" in
	*[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]-[0-9][0-9][0-9][0-9]) ;;
	*)
		echo "ERROR: version '$VER' has no -YYYYMMDD-HHMM timestamp suffix (task 180)." >&2
		echo "       pass an explicit one: $0 1.38.3-$(date +%Y%m%d-%H%M)" >&2
		exit 1
		;;
esac

# ── 拦截日志自动归档（tl2198 件5）: persistent per-round build log ────────────
# 判例：包149 r2~r9 八轮明细未留档（tmp 手工命名日志被清理），判例复盘只能靠
# 文件名考古。每轮全量 tee 到持久目录（含 preflight FATAL 在内的失败轮天然留档）。
# 目录设计：<LOG_BASE>/<VER>/r<N>-<HHMMSS>.log（VER=campaign，同一版本反复重跑
# 轮次号自动递增）。
# 轮转策略（防无限增长）：
#   ① 版本目录 mtime 超过 REASONIX_BUILD_LOG_KEEP_DAYS（默认 90 天）→ 整目录删；
#   ② 总量超 REASONIX_BUILD_LOG_MAX_MB（默认 256MB）→ 从最旧版本目录起删，
#     本次 campaign 目录绝不删；
#   ③ 目录默认落 workspace 持久区 docs/reasonix/build-logs/（判例账可考、tmp
#     清理不可达），APPDATA 不可用时回退仓内 build-logs/（.gitignore 已收录）。
LOG_BASE="${REASONIX_BUILD_LOG_DIR:-${APPDATA:-}/reasonix/global-workspace/docs/reasonix/build-logs}"
case "$LOG_BASE" in
	/*) ;;  # MSYS 绝对路径，直接用
	# Git Bash 的 APPDATA 是 C:\... 盘符形（非 /*），归一化为 MSYS 路径再用
	[A-Za-z]:*) LOG_BASE="$(cygpath -u "$LOG_BASE" 2>/dev/null || printf '%s' "$LOG_BASE")" ;;
	*) LOG_BASE="$ROOT/build-logs" ;;
esac
mkdir -p "$LOG_BASE" 2>/dev/null || { LOG_BASE="$ROOT/build-logs"; mkdir -p "$LOG_BASE"; }
KEEP_DAYS="${REASONIX_BUILD_LOG_KEEP_DAYS:-90}"
MAX_MB="${REASONIX_BUILD_LOG_MAX_MB:-256}"
find "$LOG_BASE" -mindepth 1 -maxdepth 1 -type d -name "[0-9]*" -mtime "+$KEEP_DAYS" -exec rm -rf {} + 2>/dev/null || true
while :; do
	total_kb="$(du -sk "$LOG_BASE" 2>/dev/null | cut -f1)"
	if [ -z "$total_kb" ]; then break; fi
	if [ "$total_kb" -le $((MAX_MB * 1024)) ]; then break; fi
	oldest_dir="$(ls -1t "$LOG_BASE" 2>/dev/null | tail -1)"
	if [ -z "$oldest_dir" ] || [ "$oldest_dir" = "$VER" ]; then break; fi
	rm -rf "$LOG_BASE/$oldest_dir"
done
LOGDIR="$LOG_BASE/$VER"
mkdir -p "$LOGDIR"
ROUND_N="$(ls "$LOGDIR" 2>/dev/null | grep -cE '^r[0-9]+-[0-9]{6}\.log$' || true)"
ROUND_N=$((ROUND_N + 1))
BUILD_LOG="$LOGDIR/r$ROUND_N-$(date +%H%M%S).log"
echo "==> build log (tl2198 件5): $BUILD_LOG (round $ROUND_N; rotation keep=${KEEP_DAYS}d cap=${MAX_MB}MB)"
exec > >(tee "$BUILD_LOG") 2>&1
trap 'BUILD_EXIT_RC=$?; printf "BUILD-LOG-SUMMARY: rc=%s round=%s log=%s\n" "$BUILD_EXIT_RC" "$ROUND_N" "$BUILD_LOG" >> "$BUILD_LOG"; exit $BUILD_EXIT_RC' EXIT

# ── [0/3] preflight (tl2198 件2/A1): build 前秒级断言，全部先于任何 build 工作 ──
# 判例：pkg148-r1（主仓 rx WIP 污染 integrity 门）/ pkg148-r5（E1b 守卫排在
# rsrc+4 个 go build 之后白跑约 1 分钟）/ pkg149-wtf（notes 不在本 checkout，
# 烧完 integrity 才在 ancestry 门报 ENOENT）/ pkg149 误调用 I2（沿用上一包参数，
# notes 不是最新一份）。这些门的输入在滚合时点即存在，任何一项不符即 FATAL
# 早退——把「错误树/错误参数上的白跑轮」压到秒级。
# ① 分支守卫（自中段 [1.5/3] 前移至此；E1b 1458 判例。原位置的迟到版已删，
#    只挪不复制，防双真相源）
CUR_BRANCH="$(git -C "$ROOT" branch --show-current 2>/dev/null || echo unknown)"
if [ "$CUR_BRANCH" != "main-v2-stable" ]; then
	echo "FATAL[preflight]: checkout is '$CUR_BRANCH', must be main-v2-stable (E1b, 1458 判例)"
	echo "  HEAD=$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null)  main-v2-stable=$(git -C "$ROOT" rev-parse --short main-v2-stable 2>/dev/null)"
	echo "  修法：主仓 git checkout --detach；构建 wt 里 git checkout main-v2-stable（wt 顶名判例）"
	exit 1
fi
# ② 工作树干净门（pkg148-r1 判例）：integrity 门读工作树，未提交 WIP 既造伪影，
#    不碰锚的 WIP 更会被静默打进包（真实风险不是门红而是静默混入）。
#    受控白名单=构建自身会翻动的 desktop/frontend/dist/.gitkeep；untracked 只警告
#    （不进 git 源；desktop/ 下杂散 .go 会被编译，警告文案点名此风险）。
if [ "$ALLOW_DIRTY" = "1" ]; then
	echo "WARN[preflight]: --allow-dirty in effect — skipping the dirty-tree gate (not recommended)"
else
	DIRTY="$(git -C "$ROOT" status --porcelain | grep -v '^??' | grep -v ' M desktop/frontend/dist/.gitkeep' || true)"
	if [ -n "$DIRTY" ]; then
		echo "FATAL[preflight]: working tree dirty — uncommitted changes would be built into the package (pkg148-r1 判例)"
		echo "$DIRTY"
		echo "  修法：commit/stash 后重跑，或换干净 wt；确要带 WIP 出包用 --allow-dirty 显式越线。"
		exit 1
	fi
fi
UNTRACKED="$(git -C "$ROOT" status --porcelain | grep '^??' || true)"
if [ -n "$UNTRACKED" ]; then
	echo "WARN[preflight]: untracked files present（不进 git 源；但 desktop/ 下杂散 .go 会被编译，源文件请清走）:"
	echo "$UNTRACKED"
fi
# ③ notes 必备件（tl2385 fail-closed 第一半）：--verify-notes 未传时自动采用
#    release-notes/FORK-$VER.md（notes 是出包必备件, AGENTS.md 纪律 8）；两者皆无
#    即 FATAL。旧口径「不传参=notes/门都不管」正是包164/165 首发门未启用的形态。
if [ -z "$VERIFY_NOTES" ]; then
	if [ -f "$ROOT/release-notes/FORK-$VER.md" ]; then
		VERIFY_NOTES="release-notes/FORK-$VER.md"
		echo "==> preflight: notes auto-adopted (tl2385): $VERIFY_NOTES"
	else
		echo "FATAL[preflight]: release-notes/FORK-$VER.md not found and --verify-notes not passed (tl2385: notes 是出包必备件, AGENTS.md 纪律 8)"
		echo "  修法：先写 release-notes/FORK-$VER.md（含 <!-- claims: ... --> 行）再出包；写作规范见 release-notes/WRITING-GUIDE.md。"
		exit 1
	fi
fi
# ③b notes 必须在本 checkout 内（pkg149-wtf ENOENT 判例）且是最新一份（pkg149
#    误调用判例：沿用上一包参数时 notes 与构建点不配对，ANCESTRY 必白拦一轮）。
if [ -n "$VERIFY_NOTES" ]; then
	if [ ! -f "$VERIFY_NOTES" ] && [ -f "$ROOT/$VERIFY_NOTES" ]; then
		VERIFY_NOTES="$ROOT/$VERIFY_NOTES"
	fi
	if [ ! -f "$VERIFY_NOTES" ]; then
		echo "FATAL[preflight]: notes not found in this checkout: $VERIFY_NOTES (wt 是否停在旧 tip？pkg149-wtf 判例)"
		exit 1
	fi
	LATEST_NOTES="$(ls "$ROOT"/release-notes/FORK-*.md 2>/dev/null | grep -E 'FORK-[0-9.]+-[0-9]{8}-[0-9]{4}\.md$' | sort | tail -1 || true)"
	# 陈旧比对只对「日期形包 notes」生效（release-notes/ 下另有非包 notes 的
	# FORK-* 指南文件，不能进「最新包」口径——20261212 现场实测抓出的误报源）。
	case "$VERIFY_NOTES" in
		*FORK-*-[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]-[0-9][0-9][0-9][0-9].md)
			if [ -n "$LATEST_NOTES" ] && [ "$ALLOW_STALE_NOTES" != "1" ]; then
				NOTES_CANON="$(realpath -m "$VERIFY_NOTES" 2>/dev/null || printf '%s' "$VERIFY_NOTES")"
				LATEST_CANON="$(realpath -m "$LATEST_NOTES" 2>/dev/null || printf '%s' "$LATEST_NOTES")"
				if [ "$NOTES_CANON" != "$LATEST_CANON" ]; then
					echo "FATAL[preflight]: --verify-notes is not the newest notes in this checkout — 疑似沿用上一包命令模板（pkg149 误调用判例）"
					echo "  got    = $VERIFY_NOTES"
					echo "  latest = $LATEST_NOTES"
					echo "  确要核旧包（重验历史轮）用 --allow-stale-notes 显式越线。"
					exit 1
				fi
			fi ;;
	esac
fi
echo "==> [0/3] preflight ✓ (branch=$CUR_BRANCH, tree clean, notes ok)"

# Fork integrity gate (tl1819 出包硬门,与 tl1760 ancestry 门并排):fork-only
# 锚清单(见 scripts/check-fork-integrity.mjs CHECKS)任一缺失即中止建包——
# 此前锚清单只在 CI lint 与上游合并检查单跑,本地出包可静默带着丢锚树出包。
# 无条件门,非零即中止。
echo "==> Fork integrity gate (tl1819)"
( cd "$ROOT" && node scripts/check-fork-integrity.mjs ) || {
	echo "==> Fork integrity gate FAILED — build aborted: fork-only feature anchors missing from tree." >&2
	exit 1
}

# Ancestry gate (tl1760 防线接线,20261124 包112 补滚事故判例;tl2385 改默认启用):
# tl1760 的门此前只挂 fork-release.sh,实际出包路径(本脚本)无门——包112 notes 预写
# 三支未滚合支(tl1786/1788/1789)虚报,防线空转;包164/165 首发再次漏传参数=门未启用
# (opt-in 是同族第二次,按失败模式总纲⑥治标复发转源头改 fail-closed)。默认启用后:
# notes 自动采用/必须显式给出,claims 行 "<!-- claims: feat-a,... -->" 是唯一声称源,
# --verify-baseline 缺省即 FATAL(取法见文案)或传 auto 自动推导;门拒
# MISSING/EMPTY/ERROR(any 非零即中止建包);唯一越线口=--no-ancestry(WARN)。
if [ "$SKIP_ANCESTRY" = "1" ]; then
	echo "WARN[preflight]: --no-ancestry in effect — skipping the ancestry gate (tl2385 显式越线; 请在出包台账写明理由)"
elif [ -z "$VERIFY_NOTES" ]; then
	# 理论不可达:③ 已保证 VERIFY_NOTES 非空(自动采用或 FATAL)。留此兜底防
	# 上游改动掏空 ③ 后门静默消失(失败模式④假绿防线)。
	echo "FATAL[preflight]: ancestry gate (tl2385 default-on) has no notes to verify — expected unreachable, check preflight ③"
	exit 1
else
	if [ "$VERIFY_BASELINE" = "auto" ]; then
		# tl2385: 上一包构建点 = 上一包 notes 入库提交。推导=release-notes/ 内
		# 日期形包 notes,排除本包那份,取最新一份,取其最后入库提交。
		CUR_NOTES_NAME="$(basename "$VERIFY_NOTES")"
		PREV_NOTES="$(ls "$ROOT"/release-notes/FORK-*.md 2>/dev/null | grep -E 'FORK-[0-9.]+-[0-9]{8}-[0-9]{4}\.md$' | grep -vF -- "/$CUR_NOTES_NAME" | sort | tail -1 || true)"
		if [ -z "$PREV_NOTES" ]; then
			echo "FATAL[preflight]: --verify-baseline auto: checkout 内没有其它日期形包 notes,推导不到上一包构建点 (tl2385)"
			echo "  修法：手工传上一包 notes 入库提交："
			echo "    git log -1 --format=%H -- release-notes/FORK-<上一版>.md"
			exit 1
		fi
		PREV_NOTES_REL="${PREV_NOTES#"$ROOT"/}"
		PREV_BASELINE="$(git -C "$ROOT" log -1 --format=%H -- "$PREV_NOTES_REL")"
		if [ -z "$PREV_BASELINE" ]; then
			echo "FATAL[preflight]: --verify-baseline auto: $PREV_NOTES_REL 无入库提交(untracked?) — 推导不到上一包构建点 (tl2385)"
			exit 1
		fi
		echo "==> preflight: baseline auto (tl2385): $PREV_BASELINE"
		echo "    derived from: $PREV_NOTES_REL (git log -1 --format=%H — 上一包 notes 入库提交)"
		echo "    subject: $(git -C "$ROOT" log -1 --format=%s -- "$PREV_NOTES_REL")"
		VERIFY_BASELINE="$PREV_BASELINE"
	fi
	if [ -z "$VERIFY_BASELINE" ]; then
		echo "FATAL[preflight]: --verify-baseline missing — ancestry gate is default-on since tl2385 (包164/165 首发漏传=门未启用, opt-in 改 fail-closed)"
		echo "  取法：上一包构建点 = 上一包 notes 入库提交："
		echo "    git log -1 --format=%H -- release-notes/FORK-<上一版>.md"
		echo "  或传 --verify-baseline auto 自动推导；显式越线 --no-ancestry（须在出包台账写明理由）。"
		exit 1
	fi
	echo "==> Ancestry gate: notes=$VERIFY_NOTES baseline=$VERIFY_BASELINE build-point=$(git rev-parse HEAD)"
	node "$ROOT/scripts/verify-release-ancestry.mjs" \
		--build-point "$(git rev-parse HEAD)" \
		--baseline "$VERIFY_BASELINE" \
		--repo "$ROOT" \
		--notes "$VERIFY_NOTES" || {
		echo "==> Ancestry gate FAILED — release aborted: fix notes claims or roll up missing branches before building (tl1760 判例)." >&2
		exit 1
	}
fi

# ── 真实数据冒烟门（tl2397，包165 出厂启动必崩的机制修复④）────────────────────
# 事故判例：包165（1.38.3-20261220-1031）出包时门禁全绿, 装机启动必崩——出包链
# 此前没有任何一步「用真实会话数据跑一遍启动读路径」, 合成夹具覆盖不到真实数据
# 形态, 第一次真实运行就是用户装机（事后对照: 18 个带 cursor 的真实会话旧代码
# 18/18 panic）。内部出包线就跑在日常使用机上, 真实会话数据现成可得: 本门在
# ancestry 门后、构建段前, 用本机真实会话的只读副本（保留 mtime, 源目录零写入,
# 测试内自带跑前跑后 size+mtime 对账）跑一遍启动读路径冒烟。
#   - 源目录: REASONIX_REALDATA_SMOKE_SRC 显式传入, 缺省探测 %APPDATA%/reasonix/
#     projects; 不存在（CI/其它机器）→ 一行 WARN 后继续, 不拦无人能跑的门。
#   - 测试非零（panic/断言红/对账红）→ FATAL 中止出包。
#   - 显式越线 = --no-realdata-smoke（WARN, 与 --allow-dirty 同款风格; 须在出包
#     台账写明理由）。红了的读法见 FAILED 文案。
if [ "$SKIP_REALDATA_SMOKE" = "1" ]; then
	echo "WARN[preflight]: --no-realdata-smoke in effect — skipping the real-data smoke gate (tl2397 显式越线; 请在出包台账写明理由)"
else
	SMOKE_SRC="${REASONIX_REALDATA_SMOKE_SRC:-}"
	if [ -z "$SMOKE_SRC" ]; then
		for cand in "${APPDATA:-}/reasonix/projects" "$HOME/AppData/Roaming/reasonix/projects"; do
			if [ -d "$cand" ]; then SMOKE_SRC="$cand"; break; fi
		done
	fi
	if [ -z "$SMOKE_SRC" ] || [ ! -d "$SMOKE_SRC" ]; then
		echo "WARN[realdata-smoke]: 真实数据冒烟跳过：本机无真实会话目录（CI/其它机器属预期; 可用 REASONIX_REALDATA_SMOKE_SRC 显式指定）"
	else
		echo "==> Real-data smoke gate (tl2397): src=$SMOKE_SRC"
		SMOKE_SRC_WIN="$(cygpath -m "$SMOKE_SRC" 2>/dev/null || printf '%s' "$SMOKE_SRC")"
		if ( cd "$ROOT" && REASONIX_REALDATA_SMOKE_SRC="$SMOKE_SRC_WIN" go test ./internal/agent/ -run=TestStartupReadPathRealDataSmoke -count=1 -timeout 10m -v ); then
			echo "==> Real-data smoke gate PASSED (tl2397)"
		else
			echo "==> Real-data smoke gate FAILED — build aborted (tl2397): 启动读路径在本机真实会话数据上失败, 修复前不得出包。" >&2
			echo "  读法: 测试输出 [smoke] FAIL 行=断言红（按行修）; panic 栈=崩溃形态（对齐包165 判例）; " >&2
			echo "       「零写入红线」行且 reasonix-desktop 在跑=活跃会话并发写, 退出桌面重跑确认（读路径红不会因此消失）。" >&2
			echo "  显式越线 = --no-realdata-smoke（须在出包台账写明理由）。" >&2
			exit 1
		fi
	fi
fi

# ── PREFLIGHT-ONLY 出口（tl2385 件5；tl2397 冒烟门在其前接入，本出口=四门全绿）──
# REASONIX_BUILD_PREFLIGHT_ONLY=1 → 跑完 preflight + fork-integrity + ancestry +
# 真实数据冒烟（tl2397; 无数据目录时 WARN 跳过亦视为过）即退, 不进入构建。用途=
# 验门红绿不烧十分钟构建。门全绿时 echo+exit 0。
if [ "${REASONIX_BUILD_PREFLIGHT_ONLY:-0}" = "1" ]; then
	echo "==> PREFLIGHT-ONLY (REASONIX_BUILD_PREFLIGHT_ONLY=1): preflight+integrity+ancestry+realdata-smoke gates passed, build skipped (tl2385+tl2397)"
	exit 0
fi

export HTTP_PROXY="${HTTP_PROXY:-http://127.0.0.1:10808}"
export HTTPS_PROXY="${HTTPS_PROXY:-http://127.0.0.1:10808}"
export PATH="$(go env GOPATH)/bin:${LOCALAPPDATA:-$HOME/AppData/Local}/reasonix-nsis/nsis-3.12:$PATH"
export REASONIX_CHANNEL="$CHANNEL"
# Task 598: a local installer build IS the "local build" for the chime assets —
# without this the vite define __CHIME_LOCAL_ASSETS__ stays false, the settings
# dropdown hides Mario and the guarded wav is tree-shaken out. Default on; set
# REASONIX_CHIME_LOCAL_ASSETS=0 to rehearse the public-build flavor locally.
# CI public packaging never runs this script (desktop-build.sh), so the var
# cannot leak into public artifacts.
export REASONIX_CHIME_LOCAL_ASSETS="${REASONIX_CHIME_LOCAL_ASSETS:-1}"

INS="$ROOT/desktop/build/windows/installer"
mkdir -p "$INS"

echo "==> [1/3] rsrc icon resources + prebuilt helpers (VER=$VER)"
RSRC="$(go env GOPATH)/bin/rsrc.exe"
[ -x "$RSRC" ] || go install github.com/akavel/rsrc@v0.10.2
for pkg in cmd/reasonix-legacy-migrator cmd/reasonix-launcher desktop/cmd/update-helper cmd/reasonix; do
	( cd "$ROOT/$pkg" && "$RSRC" -ico "$ROOT/desktop/build/windows/icon.ico" -o resource.syso )
done
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
	-ldflags="-s -w -X main.version=$VER" -o "$INS/reasonix-guard.exe" ./cmd/reasonix-legacy-migrator
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
	-ldflags="-s -w -H windowsgui -X main.version=$VER" -o "$INS/reasonix-launcher.exe" ./cmd/reasonix-launcher
(cd desktop && GOOS=windows GOARCH=amd64 go build -trimpath \
	-ldflags="-s -w" -o "$INS/reasonix-update-helper.exe" ./cmd/update-helper)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
	-ldflags="-s -w -X main.version=$VER -X main.channel=$CHANNEL" -o "$INS/reasonix-cli.exe" ./cmd/reasonix

for pkg in cmd/reasonix-legacy-migrator cmd/reasonix-launcher desktop/cmd/update-helper cmd/reasonix; do
	rm -f "$ROOT/$pkg/resource.syso"
done
# [E1b branch guard moved to [0/3] preflight, tl2198 件2/A1] The late copy here
# (post rsrc + 4 go builds, pkg148-r5 wasted-round 判例) was removed — the guard
# now runs in seconds at the very top of the script. One guard, one location.

# ── [1.55/3] bridge freshness: conditional wailsjs regen (tl2198 件1/A3) ──
# wailsjs bindings are gitignored generated artifacts, so a reused wt silently
# carries the previous package's bindings (pkg148-r6/r7, pkg149-r11 判例:
# bridge-signatures stayed red until a manual `wails generate module`; CI
# regenerates before every frontend build — ci.yml "Build frontend" — but the
# local chain never did). Check first (seconds); on drift/missing regenerate
# with the wails CLI and re-check. A failure AFTER regen is a real contract
# mismatch (e.g. models.ts namespace registry并账, pkg148-r7 判例 — deliberately
# manual so intentional API-face changes cannot be silently absorbed) and still
# fails the build, just later and with a precise message.
WAILS_BIN="${REASONIX_WAILS_BIN:-}"
[ -n "$WAILS_BIN" ] || WAILS_BIN="$(command -v wails 2>/dev/null || true)"
# pkg149-r11 判例: the wails CLI is frequently absent from PATH — fall back to
# the machine-local GOPATH install (full path) before giving up.
[ -n "$WAILS_BIN" ] || WAILS_BIN="C:/Users/yinji/go/bin/wails.exe"
[ -x "$WAILS_BIN" ] || { echo "FATAL(A3): wails CLI not found (tried PATH + C:/Users/yinji/go/bin/wails.exe; set REASONIX_WAILS_BIN to override)"; exit 1; }
echo "==> [1.55/3] bridge freshness check (tl2198 A3)"
if node "$ROOT/scripts/check-bridge-signatures.mjs" "$ROOT"; then
	echo "    bridge signatures already fresh — regen skipped"
else
	echo "    bridge drift/missing detected -> regenerating wailsjs ($WAILS_BIN generate module)"
	( cd "$ROOT/desktop" && "$WAILS_BIN" generate module ) || { echo "FATAL(A3): wails generate module failed — refusing to build on stale wailsjs (pkg149-r11 判例)"; exit 1; }
	node "$ROOT/scripts/check-bridge-signatures.mjs" "$ROOT" || { echo "FATAL(A3): bridge drift persists after regen — real contract mismatch (e.g. models.ts namespace registry并账, pkg148-r7 判例; fix manually, do not auto-edit the registry)"; exit 1; }
	echo "    wailsjs regenerated + bridge signatures re-checked OK"
fi

# [E1 guard v2, 2026-09-24] wails swallows frontend:build failures (1255 shipped a
# stale dist when pnpm failed under a broken node_modules). Run the frontend build
# here first and fail closed; wails will run pnpm build again (cwd=frontend is
# correct there) but by then we know the sources compile.
echo "==> [1.6/3] frontend build (explicit, fail-closed — E1 guard v2)"
( cd "$ROOT/desktop/frontend" && pnpm build ) || { echo "FATAL: frontend build failed — refusing to package (E1)"; exit 1; }

echo "==> [2/3] archive previous artifacts + wails build"
cd "$ROOT/desktop"
# Move the previous build aside so a new build never silently overwrites an
# installer the user may still be testing. Timestamped, so several runs coexist.
# bin-old 只放「被替换的历史版」；最新版常驻 build/bin 不入档（用户 20261231 口径）。
# 上一轮已归档过的最新版目录（同版本号重复构建）跳过重复归档。
if [ -d build/bin ] && [ -n "$(ls -A build/bin 2>/dev/null)" ]; then
	PREV_VER="$(cat build/bin/version.txt 2>/dev/null | tr -d '
' || true)"
	ARCHIVE=""
	if [ -n "$PREV_VER" ] && [ "$PREV_VER" != "$VER" ]; then
		ARCHIVE="build/bin-old/$(date +%Y%m%d%H%M%S)_v$PREV_VER"
		mkdir -p "$ARCHIVE"
		mv build/bin/* "$ARCHIVE"/ 2>/dev/null || true
		echo "    previous $PREV_VER -> $ARCHIVE"
	elif [ "$PREV_VER" = "$VER" ]; then
		echo "    previous artifacts are same version ($VER); not archiving"
	fi
fi
	# 滚动留档配置（用户 20261231 口径）：keep 版数读 scripts/local-archive-config.json，
	# 缺省 3；配置文件缺失或坏 JSON 时回退默认并告警。
	KEEP_OLD=3
	CFG="$ROOT/scripts/local-archive-config.json"
	if command -v python >/dev/null 2>&1 && [ -f "$CFG" ]; then
		cfgv=$(python -c "import json,sys;print(json.load(open(sys.argv[1],encoding='utf-8')).get('keep_versions',3))" "$CFG" 2>/dev/null) || cfgv=3
		case "$cfgv" in ''|*[!0-9]*) cfgv=3;; esac
		KEEP_OLD=$cfgv
	else
		echo "    WARN: 留档配置 $CFG 缺失，回退 keep=3"
	fi
	echo "    bin-old keep=$KEEP_OLD (config: $(basename "$CFG"))"
	ls -1dt build/bin-old/*/ 2>/dev/null | tail -n +$((KEEP_OLD + 1)) | while read -r old; do
		rm -rf "${old%/}" && echo "    bin-old prune: ${old%/}"
	done
fi
# Inject the version: without it the About box and update checks see "dev".
BUILD_TS="$(date +%Y-%m-%dT%H:%M:%S%z)"
# [E1 guard superseded] pnpm step moved into wails.json frontend:build (cd frontend) —
# wails owns the generate→frontend→go order; running pnpm before wails broke bindings.
wails build -clean -platform windows/amd64 -nsis -webview2 embed -ldflags "-X main.version=$VER -X main.buildTime=$BUILD_TS"

echo "==> [3/3] artifacts"
ls -la build/bin/ | grep -Ei "installer|reasonix-desktop"
echo "    (previous builds archived under desktop/build/bin-old/)"

# --- stage for RestartAndUpdate (task 81) ---
# The experimental "restart and update" button reads InstallRoot/staging/
# (4 binaries). A local build only produces build/bin + installer helpers,
# so copy them into the staging directory when an InstallRoot can be found.
#
# InstallRoot detection order:
#   1. REASONIX_INSTALL_ROOT env var (explicit override)
#   2. Walk up from the running desktop exe (if any) looking for current.json
#   3. Common install locations that contain current.json
#
# If no versioned InstallRoot is found, the desktop cannot use RestartAndUpdate
# anyway (it requires a versioned layout with current.json), so we only print
# the path and do not fail the build.
BIN="$ROOT/desktop/build/bin"
STAGE_MEMBERS=(
  "reasonix-desktop.exe:$BIN/reasonix-desktop.exe"
  "reasonix-cli.exe:$INS/reasonix-cli.exe"
  "reasonix-update-helper.exe:$INS/reasonix-update-helper.exe"
  "reasonix-launcher.exe:$INS/reasonix-launcher.exe"
)

detect_install_root() {
  # 1) explicit override
  if [ -n "${REASONIX_INSTALL_ROOT:-}" ]; then
    echo "$REASONIX_INSTALL_ROOT"
    return 0
  fi
  # 2) walk up from running desktop process
  local exe=""
  if command -v powershell >/dev/null 2>&1; then
    # Some instances expose an empty Path (elevated / other session). Filter them
    # out, otherwise the first hit blanks out detection and staging is silently skipped.
    exe=$(powershell -NoProfile -Command "(Get-Process reasonix-desktop -ErrorAction SilentlyContinue | Where-Object { $_.Path } | Select-Object -First 1).Path" 2>/dev/null | tr -d '\r' | head -1)
  fi
  if [ -n "$exe" ]; then
    # powershell returns a Windows path; MSYS dirname/[ -f ] reject backslashes.
    if command -v cygpath >/dev/null 2>&1; then
      exe=$(cygpath -u "$exe" 2>/dev/null || printf '%s' "$exe")
    fi
  fi
  if [ -n "$exe" ] && [ -f "$exe" ]; then
    local d
    d=$(dirname "$exe")
    while [ "$d" != "/" ] && [ "$d" != "." ]; do
      if [ -f "$d/current.json" ]; then
        echo "$d"
        return 0
      fi
      d=$(dirname "$d")
    done
  fi
  # 3) common locations
  # LOCALAPPDATA/PROGRAMFILES arrive as Windows paths (backslashes) which MSYS
  # file tests reject, so normalise through cygpath first. The per-user NSIS
  # install also nests one extra "Programs" level under AppData/Local.
  local cand raw
  for raw in \
    "${LOCALAPPDATA:-$HOME/AppData/Local}/Programs/Reasonix" \
    "${LOCALAPPDATA:-$HOME/AppData/Local}/Reasonix" \
    "${PROGRAMFILES:-C:/Program Files}/Reasonix" \
    "${PROGRAMFILES:-C:/Program Files}/Reasonix Studio" \
    "${PROGRAMFILES_X86:-C:/Program Files (x86)}/Reasonix"
  do
    cand="$raw"
    if command -v cygpath >/dev/null 2>&1; then
      cand=$(cygpath -u "$raw" 2>/dev/null || printf '%s' "$raw")
    fi
    if [ -f "$cand/current.json" ]; then
      echo "$cand"
      return 0
    fi
  done
  return 1
}

STAGING_DIR=""
if INSTALL_ROOT=$(detect_install_root); then
  STAGING_DIR="$INSTALL_ROOT/staging"
  mkdir -p "$STAGING_DIR"
  echo "==> staging for RestartAndUpdate -> $STAGING_DIR"
  for entry in "${STAGE_MEMBERS[@]}"; do
    name="${entry%%:*}"
    src="${entry#*:}"
    if [ -f "$src" ]; then
      cp -f "$src" "$STAGING_DIR/$name"
      echo "    staged $name"
    else
      echo "    WARN missing $src (skip $name)" >&2
    fi
  done
  # The button sends no version: a local build carries it in the payload instead
  # (desktop/restart_update.go reads this file when the caller passes none).
  if [ -n "$VER" ]; then
    printf "%s" "$VER" > "$STAGING_DIR/version.txt"
    echo "    staged version.txt ($VER)"
  else
    echo "    WARN no product version resolved; version.txt not written" >&2
  fi
  echo "    RestartAndUpdate can now publish from: $STAGING_DIR"
else
  echo "==> no versioned InstallRoot found (no current.json)."
  echo "    RestartAndUpdate requires a versioned install. To enable it:"
  echo "    1. Install the NSIS installer (or set REASONIX_INSTALL_ROOT)"
  echo "    2. Re-run this script so binaries are copied to <InstallRoot>/staging/"
fi

# --- prune old versions (task 411) ---
# Every build publishes a new tree and nothing deleted the old ones: versions/
# regrew to 40 trees / 6.2GB between manual cleanups (user report 2026-09-30).
# After a successful build-and-stage, apply the retention rule — keep the
# newest KEEP trees plus whatever current.json points at (hard-skipped even if
# it is the oldest). The rule lives in internal/installlayout.PruneVersionTrees
# (unit-tested there); bash only forwards -root/-keep so there is no retention
# logic to test here. Prune failure is a warning, never a failed build.
if [ -n "$STAGING_DIR" ]; then
	INSTALL_ROOT="$(dirname "$STAGING_DIR")"
	echo "==> pruning versions/ (keep=$KEEP; the current.json target is always kept)"
	if (cd "$ROOT" && go run ./tools/prune-versions -root "$INSTALL_ROOT" -keep "$KEEP"); then
		:
	else
		echo "WARN: versions prune failed (non-fatal; versions/ left untouched)" >&2
	fi
fi

echo "DONE: desktop/build/bin/reasonix-desktop-amd64-installer.exe (v$VER)"
if [ -n "$STAGING_DIR" ]; then
  echo "STAGED: $STAGING_DIR (v$VER) — open Settings → Experimental → enable restart-and-update"
fi
