#!/usr/bin/env bash
# build-local-installer.test.sh — tl2385 出包门 fail-closed（默认启用）行为级测试
# + tl2397 真实数据冒烟门（存在性/越线）行为级测试。
#
# 破坏即红口径（tl2385 验收4）：场景 1 断言「notes 在、未传 baseline 必须 FATAL
# 非零退出」。若有人删掉脚本里的默认启用分支（门回到 tl2385 之前的 opt-in：不传
# --verify-baseline 就静默跳过），本场景会 exit 0 → 本测试变红。这正是包164/165
# 首发漏传参数=门未启用的形态回归检测。
#
# tl2397 场景（5~8）破坏即红口径：删掉脚本里的冒烟门块 → 场景 5 的 PASSED 行
# 消失变红；把门挪到 PREFLIGHT-ONLY 出口之后 → preflight-only 不再跑冒烟门，
# 场景 5 同样变红（接缝错位检测）；删掉 --no-realdata-smoke 分支 → 场景 8 变红。
#
# 运行方式（无外部依赖，git+node 即可；fixture 仓+桩 integrity 门+桩 go，不碰
# 真实仓、不真跑 go test——fixture 仓无 go.mod）：
#   bash scripts/build-local-installer.test.sh
# 场景：
#   1. notes 自动采用 + 未传 baseline            → FATAL 非零退出，文案含取法
#   2. --verify-baseline auto                    → 推导上一包 notes 入库提交，
#                                                  门 OK(ancestor=yes)，preflight-only 退 0
#   3. --no-ancestry                             → WARN 越线跳过门，preflight-only 退 0
#   4. notes 缺失（无 --verify-notes）           → FATAL（notes 出包必备件, 纪律 8）
#   5. tl2397 冒烟源目录存在 + 冒烟测试过        → PASSED 行 + preflight-only 四门退 0
#   6. tl2397 冒烟测试失败                       → FATAL 中止出包（含读法+越线文案）
#   7. tl2397 冒烟源目录不存在                   → WARN「真实数据冒烟跳过」后继续
#   8. --no-realdata-smoke                       → WARN 越线跳过门，preflight-only 退 0
set -euo pipefail

repo_root="$(git rev-parse --show-toplevel)"
build_script="$repo_root/scripts/build-local-installer.sh"
ancestry_script="$repo_root/scripts/verify-release-ancestry.mjs"
test_root="$(mktemp -d "${TMPDIR:-/tmp}/reasonix-build-gate-test.XXXXXX")"
cleanup() {
	case "$test_root" in
	*/reasonix-build-gate-test.*) rm -rf -- "$test_root" ;;
	*) echo "refusing to clean unexpected test directory: $test_root" >&2 ;;
	esac
}
trap cleanup EXIT

# ── fixture 仓：模拟出包构建树语义 ────────────────────────────────────────────
# 历史：base → 上一包 notes 入库(prev) → 支 fix-tl9901 提交 → 滚合 merge →
# 本包 notes 入库(HEAD=构建点)。claims=fix-tl9901 相对 prev 交付 1 支且全进
# 构建点 → 场景 2 门应 OK。
fixture="$test_root/fixture"
mkdir -p "$fixture/scripts" "$fixture/release-notes" "$fixture/logs"
git init -q -b main-v2-stable "$fixture"
git -C "$fixture" config user.name tl2385-test
git -C "$fixture" config user.email tl2385-test@example.invalid
git -C "$fixture" config core.autocrlf false

echo base >"$fixture/README.md"
git -C "$fixture" add README.md
git -C "$fixture" commit -q -m base

cat >"$fixture/release-notes/FORK-1.38.3-20260101-0900.md" <<'EOF'
# 上一包（fixture）
<!-- claims: fix-tl0001 -->
EOF
git -C "$fixture" add release-notes/FORK-1.38.3-20260101-0900.md
git -C "$fixture" commit -q -m "prev package notes (上一包 notes 入库提交)"
prev_sha="$(git -C "$fixture" rev-parse HEAD)"

git -C "$fixture" checkout -q -b fix-tl9901
echo fix >"$fixture/fix.txt"
git -C "$fixture" add fix.txt
git -C "$fixture" commit -q -m "fix-tl9901 fixture claim"

git -C "$fixture" checkout -q main-v2-stable
git -C "$fixture" merge -q --no-ff fix-tl9901 -m "滚合 fix-tl9901: fixture claim"

cat >"$fixture/release-notes/FORK-1.38.3-20260101-1100.md" <<'EOF'
# 本包（fixture）
<!-- claims: fix-tl9901 -->
EOF
git -C "$fixture" add release-notes/FORK-1.38.3-20260101-1100.md
git -C "$fixture" commit -q -m "current package notes (本包构建点)"

# 门执行体用真件，integrity 门打桩（888 锚只对真实仓有意义，此处只验门序接线）。
# tl2397: go 也打桩——fixture 仓无 go.mod，真 go test 必败；冒烟门行为（跑/不跑/
# 红绿）由桩 go 的退出码承载（FAKE_GO_SMOKE_FAIL=1 → 桩返回 1 模拟冒烟测试红）。
cp "$build_script" "$fixture/scripts/"
cp "$ancestry_script" "$fixture/scripts/"
printf 'process.exit(0);\n' >"$fixture/scripts/check-fork-integrity.mjs"

fakebin="$test_root/fakebin"
mkdir -p "$fakebin"
cat >"$fakebin/go" <<'EOF'
#!/usr/bin/env bash
# fixture stub go: only the realdata-smoke gate invocation shape is expected.
case "$*" in
  *-run=TestStartupReadPathRealDataSmoke*)
    if [ -n "${FAKE_GO_SMOKE_FAIL:-}" ]; then
      echo "--- FAIL: TestStartupReadPathRealDataSmoke (stub forced failure)"
      echo "FAIL	reasonix/internal/agent	1.0s"
      exit 1
    fi
    echo "=== RUN   TestStartupReadPathRealDataSmoke"
    echo "--- PASS: TestStartupReadPathRealDataSmoke (stub)"
    echo "ok 	reasonix/internal/agent	1.0s"
    exit 0 ;;
  *)
    echo "fake go: unexpected invocation: $*" >&2
    exit 99 ;;
esac
EOF
chmod +x "$fakebin/go"

# tl2397 冒烟门两组源目录：存在（场景 5/6/8 走门体）/不存在（场景 7 与默认场景走 WARN 跳过）。
mkdir -p "$test_root/fake-smoke-src/proj/sessions"
smoke_src_present="$test_root/fake-smoke-src"
smoke_src_missing="$test_root/no-such-projects"

# preflight-only 运行器：进 fixture 根目录跑（与真实用法 cwd=仓根一致）。
# PATH 注入桩 go（真 go 不参与）；REASONIX_REALDATA_SMOKE_SRC 缺省指向不存在
# 目录 → 冒烟门 WARN 跳过（tl2385 场景 1~4 与本测试机有真实数据与否无关）。
run_gate() {
	( cd "$fixture" && \
		PATH="$fakebin:$PATH" \
		REASONIX_BUILD_LOG_DIR="$fixture/logs" \
		REASONIX_REALDATA_SMOKE_SRC="${TL2397_SMOKE_SRC:-$smoke_src_missing}" \
		REASONIX_BUILD_PREFLIGHT_ONLY=1 \
		bash "$fixture/scripts/build-local-installer.sh" "$@" )
}

fail() { echo "build-local-installer.test: $1" >&2; exit 1; }

# ── 场景 1（破坏即红主体）：notes 自动采用 + 未传 baseline → FATAL 非零 ────────
if out="$(run_gate 1.38.3-20260101-1100 2>&1)"; then
	fail "scenario1 unexpectedly passed — ancestry gate default-on branch deleted (opt-in regression, 包164/165 形态)?"
fi
grep -q "notes auto-adopted (tl2385): release-notes/FORK-1.38.3-20260101-1100.md" <<<"$out" \
	|| fail "scenario1: notes auto-adopt line missing"
grep -q "FATAL\[preflight\]: --verify-baseline missing" <<<"$out" \
	|| fail "scenario1: baseline-missing FATAL missing"
grep -q "git log -1 --format=%H -- release-notes/FORK-<上一版>.md" <<<"$out" \
	|| fail "scenario1: 取法 hint missing"

# ── 场景 2：--verify-baseline auto → 推导=上一包 notes 入库提交，门 OK 退 0 ───
out="$(run_gate 1.38.3-20260101-1100 --verify-baseline auto 2>&1)" \
	|| fail "scenario2 unexpectedly failed:
$out"
grep -q "baseline auto (tl2385): $prev_sha" <<<"$out" \
	|| fail "scenario2: derived baseline != prev notes commit ($prev_sha)"
grep -q "derived from: release-notes/FORK-1.38.3-20260101-0900.md" <<<"$out" \
	|| fail "scenario2: derivation basis (prev notes file) not printed"
grep -qE "^  OK +fix-tl9901 .*ancestor=yes" <<<"$out" \
	|| fail "scenario2: ancestry verdict OK(ancestor=yes) missing"
grep -q "PREFLIGHT-ONLY" <<<"$out" \
	|| fail "scenario2: preflight-only exit marker missing"

# ── 场景 3：--no-ancestry → WARN 越线跳过门，退 0 ─────────────────────────────
out="$(run_gate 1.38.3-20260101-1100 --no-ancestry 2>&1)" \
	|| fail "scenario3 unexpectedly failed:
$out"
grep -q "WARN\[preflight\]: --no-ancestry in effect" <<<"$out" \
	|| fail "scenario3: no-ancestry WARN missing"
grep -q "skipping the ancestry gate" <<<"$out" \
	|| fail "scenario3: gate-skip message missing"
grep -q "PREFLIGHT-ONLY" <<<"$out" \
	|| fail "scenario3: preflight-only exit marker missing"
if grep -q "Ancestry gate:" <<<"$out"; then
	fail "scenario3: ancestry gate must not run under --no-ancestry"
fi

# ── 场景 4：notes 缺失（版本无 notes 且未传 --verify-notes）→ FATAL ──────────
if out="$(run_gate 1.38.3-20260101-1300 2>&1)"; then
	fail "scenario4 unexpectedly passed — missing notes must FATAL (AGENTS.md 纪律 8)"
fi
grep -q "release-notes/FORK-1.38.3-20260101-1300.md not found" <<<"$out" \
	|| fail "scenario4: missing-notes FATAL missing"

# ── 场景 5（tl2397 存在性主体）：冒烟源目录在 + 冒烟测试过 → PASSED + 四门退 0 ─
# 破坏即红：删掉脚本里的冒烟门块、或把门挪到 PREFLIGHT-ONLY 出口之后（preflight-
# only 不再跑门=接缝错位），本场景的 PASSED 行即消失变红。
out="$(TL2397_SMOKE_SRC="$smoke_src_present" run_gate 1.38.3-20260101-1100 --verify-baseline auto 2>&1)" \
	|| fail "scenario5 unexpectedly failed:
$out"
grep -q "Real-data smoke gate (tl2397): src=" <<<"$out" \
	|| fail "scenario5: smoke gate start line missing (门块被删或未接线?)"
grep -q "Real-data smoke gate PASSED (tl2397)" <<<"$out" \
	|| fail "scenario5: smoke PASSED line missing (门挪到 PREFLIGHT-ONLY 出口之后?)"
grep -q "preflight+integrity+ancestry+realdata-smoke gates passed" <<<"$out" \
	|| fail "scenario5: preflight-only exit line does not include realdata-smoke (四门口径缺失)"
grep -q -- "--- PASS: TestStartupReadPathRealDataSmoke (stub)" <<<"$out" \
	|| fail "scenario5: stub go test PASS output missing"

# ── 场景 6（tl2397 破坏即红主体）：冒烟测试失败 → FATAL 中止出包 ────────────────
if out="$(FAKE_GO_SMOKE_FAIL=1 TL2397_SMOKE_SRC="$smoke_src_present" run_gate 1.38.3-20260101-1100 --verify-baseline auto 2>&1)"; then
	fail "scenario6 unexpectedly passed — failing realdata smoke must abort the build (tl2397 门体被删或退出码被吞?)"
fi
grep -q "Real-data smoke gate FAILED — build aborted (tl2397)" <<<"$out" \
	|| fail "scenario6: smoke FAILED FATAL missing"
grep -q -- "--no-realdata-smoke" <<<"$out" \
	|| fail "scenario6:越线提示 missing"
grep -q "PREFLIGHT-ONLY" <<<"$out" \
	&& fail "scenario6: must not reach the preflight-only exit after a smoke gate failure"

# ── 场景 7：冒烟源目录不存在（CI/其它机器）→ WARN「真实数据冒烟跳过」后继续 ────
out="$(run_gate 1.38.3-20260101-1100 --verify-baseline auto 2>&1)" \
	|| fail "scenario7 unexpectedly failed:
$out"
grep -q "WARN\[realdata-smoke\]: 真实数据冒烟跳过：本机无真实会话目录" <<<"$out" \
	|| fail "scenario7: no-source WARN missing"
grep -q "PREFLIGHT-ONLY" <<<"$out" \
	|| fail "scenario7: preflight-only exit missing (无数据目录不该拦出包)"
if grep -q "Real-data smoke gate PASSED" <<<"$out"; then
	fail "scenario7: gate must not run when no source dir"
fi

# ── 场景 8：--no-realdata-smoke → WARN 越线跳过门，退 0 ────────────────────────
out="$(FAKE_GO_SMOKE_FAIL=1 TL2397_SMOKE_SRC="$smoke_src_present" run_gate 1.38.3-20260101-1100 --verify-baseline auto --no-realdata-smoke 2>&1)" \
	|| fail "scenario8 unexpectedly failed:
$out"
grep -q "WARN\[preflight\]: --no-realdata-smoke in effect" <<<"$out" \
	|| fail "scenario8: no-realdata-smoke WARN missing"
grep -q "skipping the real-data smoke gate" <<<"$out" \
	|| fail "scenario8: gate-skip message missing"
grep -q "PREFLIGHT-ONLY" <<<"$out" \
	|| fail "scenario8: preflight-only exit missing"
if grep -q "Real-data smoke gate (tl2397)" <<<"$out"; then
	fail "scenario8: smoke gate must not run under --no-realdata-smoke"
fi

echo "build-local-installer gate tests: PASS (tl2385 fail-closed + tl2397 realdata-smoke, 8 scenarios)"
