#!/usr/bin/env node
// gen-release-claims — claims 行自动生成器 + 定稿预检 (tl2198 件3/A2).
//
// 背景（判例账）：claims 行此前靠手写，三包错了三轮——
//   pkg148-r2  漏滚（claims 写了 feat-tl2172，主线没滚进构建点 → MISSING）
//   pkg148-r4  分支名笔误（fix-tl2175/fix-tl2132 均不可解析 → ERROR；r2 已报 r4 才修）
//   pkg149-r10 虚胖（初稿 16 支混入基线已滚 10 支 → EMPTY×9+ERROR×1，瘦身定稿 6 支）
// 定稿口径（pkg150 r1 一次过实证）：claims 只列「基线之后真滚进构建点」的支。
//
// 两个子命令：
//   gen   —— 从滚合记录自动产出 claims 草稿行。候选来源（两路并采）：
//            A) `git log --first-parent baseline..head` 里 `滚合 <branch>:` 消息族
//               的 merge commit 标题（任务书口径）；
//            B) 本地 refs/heads 里 ^(fix|feat)-tl 分支：是 head 的祖先、且不是
//               baseline 的祖先（补 fast-forward 直滚的支，判例 fix-tl2177——
//               包149 窗口它是 p=1 直接提交，纯 merge 标题法会漏）。
//            非 tl 号支（golden/wip-* 随件、rx WIP 合入）刻意不进草稿——宁缺勿错，
//            由人工补（线A §5.1 A2 注）。
//   check —— 读 notes 的 `<!-- claims: ... -->` 行，对每支做 merge-base
//            is-ancestor 校验，在写 notes 的时点（而非 build 轮次里）报出：
//            MISSING=声称了但不在构建点（漏滚）/ EMPTY=基线已含（虚胖）/
//            ERROR=分支名不可解析（笔误）。任一非 OK 即退出码 2。
//
// 用法：
//   node scripts/gen-release-claims.mjs gen   --baseline <sha> [--head <sha>=HEAD] [--repo <path>]
//   node scripts/gen-release-claims.mjs check --notes <file> --baseline <sha> [--head <sha>=HEAD] [--repo <path>]
//
// 退出码：0=全 OK（gen=草稿已产出）；2=有 MISSING/EMPTY/ERROR（check）；
//         1=用法/基础设施错误。gen 永不因候选问题失败（草稿+人核）。

import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";

const TL_BRANCH = /^(fix|feat)-tl[0-9]/;
const CLAIMS_LINE = /<!--\s*claims:\s*([^>]*?)-->/;

function git(repo, args) {
	// execFileSync with encoding returns stdout as a string directly.
	return execFileSync("git", ["-C", repo, ...args], { encoding: "utf8", maxBuffer: 64 * 1024 * 1024 });
}

function parseArgs(argv) {
	const out = { _: [] };
	for (let i = 0; i < argv.length; i++) {
		const a = argv[i];
		if (a.startsWith("--")) {
			const eq = a.indexOf("=");
			if (eq > 0) out[a.slice(2, eq)] = a.slice(eq + 1);
			else { out[a.slice(2)] = argv[i + 1] ?? ""; i++; }
		} else out._.push(a);
	}
	return out;
}

// execFileSync 对非零退出会 throw，包装成布尔。
function gitOk(repo, args) {
	try { execFileSync("git", ["-C", repo, ...args], { stdio: "pipe" }); return true; }
	catch { return false; }
}

function classify(repo, name, head, baseline) {
	if (!gitOk(repo, ["rev-parse", "--verify", "--quiet", `${name}^{commit}`])) {
		return { name, status: "ERROR", why: "branch unresolvable（分支名笔误判例 pkg148-r4）" };
	}
	const inHead = gitOk(repo, ["merge-base", "--is-ancestor", name, head]);
	if (!inHead) return { name, status: "MISSING", why: "claimed but not an ancestor of the build point（漏滚判例 pkg148-r2）" };
	const inBaseline = gitOk(repo, ["merge-base", "--is-ancestor", name, baseline]);
	if (inBaseline) return { name, status: "EMPTY", why: "already contained in the baseline（虚胖判例 pkg149-r10）" };
	return { name, status: "OK" };
}

// 候选池 A：滚合 merge commit 消息族（`滚合 <branch>: ...`）。
function candidatesFromRollupSubjects(repo, baseline, head) {
	const subjects = git(repo, ["log", "--first-parent", "--format=%s", `${baseline}..${head}`]);
	const names = [];
	for (const line of subjects.split(/\r?\n/)) {
		const m = /^滚合\s+(\S+?):/.exec(line.trim());
		if (m && TL_BRANCH.test(m[1]) && !names.includes(m[1])) names.push(m[1]);
	}
	return names;
}

// 候选池 B：本地分支枚举 + 祖先窗口裁剪（fast-forward 直滚判例 fix-tl2177）。
// --merged=<head> ∩ --no-merged=<baseline> = head 的祖先且非 baseline 的祖先，
// 单次 for-each-ref 拿全（本地 400+ 支逐支 merge-base 会到分钟级）。
function candidatesFromLocalBranches(repo, baseline, head) {
	const refs = git(repo, ["for-each-ref",
		"--format=%(refname:short)",
		`--merged=${head}`,
		`--no-merged=${baseline}`,
		"refs/heads"]);
	return refs.split(/\r?\n/).map((s) => s.trim()).filter((n) => TL_BRANCH.test(n));
}

function main() {
	const argv = parseArgs(process.argv.slice(2));
	const cmd = argv._[0];
	const repo = argv.repo ?? ".";
	const baseline = argv.baseline;
	const head = argv.head ?? "HEAD";
	if (!cmd || !["gen", "check"].includes(cmd) || !baseline) {
		console.error("Usage: gen-release-claims.mjs gen|check --baseline <sha> [--head <sha>] [--repo <path>] (check adds --notes <file>)");
		process.exit(1);
	}
	try { git(repo, ["rev-parse", "--verify", "--quiet", `${baseline}^{commit}`]); }
	catch { console.error(`gen-release-claims: baseline not resolvable: ${baseline}`); process.exit(1); }

	if (cmd === "gen") {
		const poolA = candidatesFromRollupSubjects(repo, baseline, head);
		const poolB = candidatesFromLocalBranches(repo, baseline, head);
		const names = [...poolA];
		for (const n of poolB) if (!names.includes(n)) names.push(n);
		const rows = names.map((n) => classify(repo, n, head, baseline));
		const ok = rows.filter((r) => r.status === "OK").map((r) => r.name);
		const dropped = rows.filter((r) => r.status !== "OK");
		console.log("<!-- claims: " + ok.join(",") + " -->");
		console.log(`# gen summary: candidates=${names.length} ok=${ok.length} (poolA rollup-merge=${poolA.length}, poolB ff/local-branch=+${poolB.length - poolA.filter((n) => poolB.includes(n)).length})`);
		if (dropped.length) {
			console.log("# dropped/non-OK candidates (人工核对):");
			for (const r of dropped) console.log(`#   ${r.status} ${r.name} — ${r.why ?? ""}`);
		}
		console.log("# 人工补漏口径：非 tl 号随件支（golden/wip-*、rx 合入）不入草稿，宁缺勿错。");
		return;
	}

	// check
	const notes = argv.notes;
	if (!notes) { console.error("check requires --notes <file>"); process.exit(1); }
	let text;
	try { text = readFileSync(notes, "utf8"); }
	catch (e) { console.error(`gen-release-claims: notes unreadable: ${notes} (${e.code ?? e.message})`); process.exit(1); }
	const m = CLAIMS_LINE.exec(text);
	if (!m) { console.error(`gen-release-claims: no <!-- claims: ... --> line found in ${notes}`); process.exit(1); }
	const claimed = m[1].split(",").map((s) => s.trim()).filter(Boolean);
	if (!claimed.length) { console.error("gen-release-claims: claims line is empty"); process.exit(2); }
	const rows = claimed.map((n) => classify(repo, n, head, baseline));
	console.log(`gen-release-claims check: notes=${notes} baseline=${baseline} head=${head === "HEAD" ? git(repo, ["rev-parse", "--short", "HEAD"]).trim() : head}`);
	for (const r of rows) {
		console.log(`  ${r.status.padEnd(7)} ${r.name}${r.why ? " — " + r.why : ""}`);
	}
	const okN = rows.filter((r) => r.status === "OK").length;
	const badN = rows.length - okN;
	console.log(`gen-release-claims check: ok=${okN} missing=${rows.filter((r) => r.status === "MISSING").length} empty=${rows.filter((r) => r.status === "EMPTY").length} error=${rows.filter((r) => r.status === "ERROR").length}`);
	if (badN > 0) {
		console.error("gen-release-claims check: FAILED — 修 claims 或补滚后再出包（在 notes 定稿时点拦下，不等 build 轮次）。");
		process.exit(2);
	}
	console.log("gen-release-claims check: ALL OK");
}

main();
