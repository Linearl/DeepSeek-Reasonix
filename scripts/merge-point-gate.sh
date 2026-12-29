#!/usr/bin/env bash
# merge-point-gate.sh — 合并点门禁一条命令 (tl2198 件4/A5).
#
# 判例：pkg148-r6/r7——滚合件没跑完整前端门（合并点清单当时只有 tsc-test-gate
# +CSS 三门），class-contract/display-consistency/bridge-signatures 三个红面
# 全部漏到 build 轮次里才炸（15 门并行 34.2s 白烧一轮 E1）。本命令把合并点必跑
# 清单收拢成一条命令：任何 merge 之后跑（含补滚、含别人的 WIP 合入——pkg149
# I1/I4 的锚漂移正是在这类合入后没跑 integrity 才漏到 build）。
#
# 清单（全部秒级，除条件 regen 约 75s）：
#   1. fork-integrity        锚漂移（877 锚任一缺失即红；pkg148-r3、pkg149-I1/I4 判例）
#   2. tsc-test-gate         TS 基线外诊断（AGENTS 纪律 10；随件报数口径）
#   3. class-contract        TSX 引用的类必须有 CSS 定义（pkg148-r6①②/r7① 判例）
#   4. display-consistency   单位/文案统一裁决（pkg148-r6① IEC 判例）
#   5. bridge-signatures     三层方法面一致；diff 触及 Go 绑定面时先自动 regen
#                            再检（tl2198 件1/A3 同机制；pkg148-r6③/r7②/pkg149-r11 判例）
#   6. merge-point-hint      提示级（内容不拦截）：diff 触及锚登记文件→「锚可能要
#                            换代」提示 + 受影响测试面/harness 清单
#
# 用法：scripts/merge-point-gate.sh [RANGE]
#   RANGE 默认 HEAD~1..HEAD；补滚/批量滚合传显式区间，如
#   scripts/merge-point-gate.sh 848700049a..HEAD
# 退出码：任一实质门红或提示脚本异常退出 → 1。
#
# 注意：注册表并账（models.ts namespace registry，pkg148-r7② 判例）在 bridge
# 门红时是「有意 API 面变更需显式登记」的人工语义——本命令只拦不改，修复靠
# 人工确认后改 EXPECTED_NAMESPACE_CLASS_COUNTS。

set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
RANGE="${1:-HEAD~1..HEAD}"
fail=0

run() {
	local name="$1"; shift
	echo "==> [merge-point] $name"
	if "$@"; then
		echo "    PASS: $name"
	else
		echo "    FAIL: $name"
		fail=1
	fi
}

echo "==> merge-point gate (tl2198 A5) — repo=$ROOT range=$RANGE"

# 1. 锚漂移门（秒级）
run "fork-integrity (锚漂移)" bash -c "cd '$ROOT' && node scripts/check-fork-integrity.mjs"

# 2. TS 基线外诊断门
run "tsc-test-gate (TS 基线外)" bash -c "cd '$ROOT/desktop/frontend' && node scripts/tsc-test-gate.mjs"

# 3. 类契约门
run "class-contract (类名差集)" bash -c "cd '$ROOT/desktop/frontend' && node scripts/check-class-contract.mjs"

# 4. 显示一致性门（IEC ruling 等）
run "display-consistency (单位统一裁决)" bash -c "cd '$ROOT/desktop/frontend' && node scripts/check-display-consistency.mjs"

# 5. 桥签名门（diff 触及 Go 绑定面 → 先 regen 再检；与 build 链 A3 同机制）
WAILS_BIN="${REASONIX_WAILS_BIN:-}"
[ -n "$WAILS_BIN" ] || WAILS_BIN="$(command -v wails 2>/dev/null || true)"
[ -n "$WAILS_BIN" ] || WAILS_BIN="C:/Users/yinji/go/bin/wails.exe"
BRIDGE_TOUCHED=0
if git -C "$ROOT" diff --name-only "$RANGE" 2>/dev/null | grep -qE '^desktop/(binds_.*\.go|.*app.*\.go|cmd/.*\.go)$'; then
	BRIDGE_TOUCHED=1
	echo "==> [merge-point] diff touches Go binding face -> wails generate module first ($WAILS_BIN)"
	( cd "$ROOT/desktop" && "$WAILS_BIN" generate module ) \
		|| { echo "    FAIL: wails regen"; fail=1; BRIDGE_TOUCHED=0; }
fi
if [ "$BRIDGE_TOUCHED" = "1" ]; then
	run "bridge-signatures (regen 后)" bash -c "cd '$ROOT' && node scripts/check-bridge-signatures.mjs '$ROOT'"
else
	run "bridge-signatures (无绑定面 diff，直接检)" bash -c "cd '$ROOT' && node scripts/check-bridge-signatures.mjs '$ROOT'"
fi

# 6. 提示内容不拦截，脚本崩溃必须在汇总中可见。
echo "==> [merge-point] 受影响面提示 (hint)"
if node "$ROOT/scripts/merge-point-hint.mjs" --repo "$ROOT" --range "$RANGE"; then
	echo "==> 提示门：正常"
else
	hint_rc=$?
	if [ "$hint_rc" -eq 2 ]; then
		echo "==> merge-point gate: FAILED — 提示门：无法读取差异（退出码 2，范围 $RANGE）"
	else
		echo "==> merge-point gate: FAILED — 提示门：崩溃（退出码 $hint_rc）"
	fi
	exit 1
fi

if [ "$fail" != "0" ]; then
	echo "==> merge-point gate: FAILED — 先修再滚下一支/再出包"
	exit 1
fi
echo "==> merge-point gate: ALL PASS"
