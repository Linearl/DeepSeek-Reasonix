#!/usr/bin/env node
// merge-point-hint — 合并点受影响面提示 (tl2198 件4/A5 的提示级部件).
//
// 提示内容不拦截合并（实质判定归 integrity 门与各测试面）。两件事：
//   ① 锚触碰提示：diff 触及 fork-integrity 锚登记的文件（import { CHECKS }，
//      不新增真相源）→ 列出会受影响的锚条目，提醒「锚字面可能要换代」。
//      判例：pkg149 rx WIP 合入（5eb23255a9）把 experimentTiers 锚字面改掉，
//      漂移在 1 小时后的 build 轮次才暴露；有此提示则合并点当场说出口。
//      换锚仍人工（tl1864 竞品结论：永不静默自动再生）。
//   ② 受影响测试面/harness 提示：按 diff 路径映射到建议复跑面（go test 包、
//      前端门/harness、绑定面 regen 提示），供滚合会话逐项点名。
//
// 用法：node scripts/merge-point-hint.mjs --repo <path> --range <A..B>
//   range 缺省 HEAD~1..HEAD。正常提示和空差异退出 0，无法读取差异退出 2。

import { execFileSync } from "node:child_process";
import { CHECKS } from "./check-fork-integrity.mjs";

function git(repo, args) {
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

function main() {
	const argv = parseArgs(process.argv.slice(2));
	const repo = argv.repo ?? ".";
	const range = argv.range ?? "HEAD~1..HEAD";
	let diff;
	try {
		// -z 让 Git 原样返回中文技能路径，避免 core.quotePath 将路径转义。
		// 移出内置目录也会改变工具集，需要同时检查移动前后的路径。
		diff = git(repo, ["diff", "--name-only", "--no-renames", "-z", range]);
	} catch (e) {
		console.error(`merge-point-hint: cannot diff range '${range}' (${e.status ?? e.message})`);
		process.exitCode = 2;
		return;
	}
	const files = diff.split("\0").filter(Boolean);
	if (!files.length) {
		console.log("merge-point-hint: empty diff range — nothing to hint.");
		return;
	}
	const fileSet = new Set(files);

	// ① 锚触碰（CHECKS 是唯一真相源，零新登记面）
	const fileChecks = CHECKS.filter((c) => typeof c.file === "string");
	const skipped = CHECKS.length - fileChecks.length;
	if (skipped) console.log(`HINT[anchor-touch]: ${skipped} 项非文件锚已跳过。`);
	const touchedAnchors = new Map(); // file -> entries[]
	for (const c of fileChecks) {
		const f = c.file.replaceAll("\\", "/");
		if (fileSet.has(f)) {
			if (!touchedAnchors.has(f)) touchedAnchors.set(f, []);
			touchedAnchors.get(f).push(c);
		}
	}
	if (touchedAnchors.size) {
		let n = 0;
		for (const entries of touchedAnchors.values()) n += entries.length;
		console.log(`HINT[anchor-touch]: 本次改动触及 ${touchedAnchors.size} 个锚登记文件 / ${n} 条锚 — 锚字面可能需换代（换锚人工，tl1864 判例；integrity 门红前先知道）：`);
		for (const [f, entries] of touchedAnchors) {
			console.log(`  ${f}`);
			for (const c of entries) console.log(`    - ${c.feature} :: ${c.patterns[0]}${c.patterns.length > 1 ? ` (共 ${c.patterns.length} 个字面)` : ""}`);
		}
	} else {
		console.log("HINT[anchor-touch]: 本次改动未触及任何锚登记文件。");
	}

	// ② 受影响测试面/harness 提示
	const goPkgs = new Set();
	let frontendTouched = false;
	let desktopGo = false;
	let bridgeFace = false;
	let buildScripts = false;
	let bootGolden = false;
	for (const f of files) {
		if (!f.endsWith("_test.go") && (/^internal\/tool\/builtin\/[^/]+\.go$/.test(f) || f.startsWith("internal/skill/builtincontent/"))) {
			bootGolden = true;
		}
		if (/^desktop\/frontend\//.test(f)) frontendTouched = true;
		if (/^desktop\/.*\.go$/.test(f)) desktopGo = true;
		if (/^desktop\/(binds_.*\.go|.*app.*\.go|cmd\/.*\.go)$/.test(f)) bridgeFace = true;
		if (/^scripts\/(check-fork-integrity|check-bridge-signatures|verify-release-ancestry)/.test(f)) buildScripts = true;
		const m = /^(internal|cmd|pkg)\/([^/]+(?:\/[^/]+)*)\//.exec(f);
		if (m) goPkgs.add(`${m[1]}/${m[2]}`);
	}
	if (goPkgs.size) console.log(`HINT[surface]: Go 包改动 → 建议复跑: ${[...goPkgs].map((p) => `go test ./${p}/...`).join(" ; ")}`);
	if (bootGolden) console.log("HINT[surface]: internal/boot 黄金基线可能需要更新。请先运行 go test ./internal/boot/ -run TestGoldenBaseline -count=1，核对实际漂移和前缀缓存影响，再决定是否更新。");
	if (frontendTouched) console.log("HINT[surface]: 前端改动 → 合并点已跑 class-contract/display-consistency/tsc-test-gate；组件/状态面建议补跑对应 harness 定向测试");
	if (desktopGo) console.log("HINT[surface]: desktop Go 改动 → 建议复跑: go test ./desktop/...");
	if (bridgeFace) console.log("HINT[surface]: Go 绑定面改动 → bridge-signatures 已随 regen 复检；wire 方法面若有增删请随件登记任务号");
	if (buildScripts) console.log("HINT[surface]: 出包链脚本自身有改动 → 锚基数/注册表若有增删请同步登记（新增锚随件登记纪律）");
	console.log(`merge-point-hint: ${files.length} file(s) in range.`);
}

main();
