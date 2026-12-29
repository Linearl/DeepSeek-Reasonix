# Reasonix project memory

This file is loaded into every session's system prompt (the cache-stable prefix),
so keep it concise and durable — it is the project's standing instructions to the
agent. It is the Reasonix analog of Claude Code's CLAUDE.md.

## Conventions

- Go kernel under `internal/`; each package owns one concern; long explanations live in `doc.go`.
- One transport-agnostic `control.Controller` behind every frontend (chat TUI / HTTP+SSE / Wails desktop); add behavior there, not per-frontend.
- Layering (enforced by `tools/repolint/layers.go`): utility packages import nothing under `reasonix/`; only `cli/serve/acp/bot/botruntime/boot` + `cmd/`,`desktop/` may import `control`.
- Subagent delegation keeps five concepts apart — profile (how a worker thinks; ceilings only) / `TaskSpec` (this call) / `CapabilityGrant` (what it may touch) / `ContextRequest` (start state) / `SchedulerPolicy` (when). Field goes in whichever member decides its value. Enforced by `internal/agent/profile_boundary_test.go`.
- Cache-first: the system-prompt prefix (base prompt + tools + memory) must stay byte-stable across turns so DeepSeek's prefix cache stays warm; never mutate mid-session — ride the turn tail (`control.Compose`).
- Performance features land with an effect test at their final boundary (`internal/boot/effect_test.go` pattern): assert what reaches the provider request / frontend sink / trajectory through the real `boot.Build`. Component correctness is not system effectiveness.
- Error paths must log (stable greppable phrase, `slog` or `reportFrontendLog`): a wrap-return that reaches only the UI is not a full destination. Silent `desktop.log` means "did not happen" only where a tested log line exists; new silent channels are review findings (wording pinned in `*_test.go`).
- Async hops must stay attributable (identity from the chain: session key / turn ledger ids / contact-topic id / `feature=` log field). A hop that cannot name its owner is an unobservable channel — review finding.
- Match by identity, not path spelling: routing/binding/dedup/cache-reuse comparisons go through `sessionRuntimeKey` / `pathidentity.Canonical` / `sameProjectRoot`; raw path equality only where mismatch fails closed; path-derived cache keys carry content/generation guard (DAG load cache is the pattern).
- Session-loading changes touch both load semantics (DAG-cache hit materializes vs miss replays): state which semantics you touch; per-path budgets/judgments pin both with tests (496 slice-6 precedent).
- Mutex/atomic-guarded structs ratchet on **scalar** field count (`struct-state`): never fix a boundary case with one more `bool` — group by lifetime into a named sub-state (`agent.perTurnState` pattern).
- Desktop UI is gated by `desktop/frontend/DESIGN.md` (font-scale ladder / theme-token discipline `check:theme-token` / radius-spacing tiers / popup language / 383 layout whitelist). Violations are design-system defects (task 391).
- Structure changes are gated by the module registry: `node scripts/check-architecture.mjs --context <module-id>` before, `--changed` after (`docs/ARCHITECTURE_CONTEXT.md`); only new violations block (`architecture-baseline.json`).
- Every config experimental key reaching the render table needs a lab entry (rail card / merged row / `labNonFeatureKeys` exemption with reason). Gates: `internal/config/experimental_ledger_gate_test.go` + `desktop/frontend/src/__tests__/task562-experiment-tiers.test.ts`.
- Desktop god-object ban (D14): new desktop logic goes to `internal/desktop/<domain>/`, binding shells delegate only; new `func (a *App)` must be declared + classified in the delivery report (`CONSTITUTION.md` D14, `desktop/AGENTS.md` split-discipline section).
## Comments

Default is none — the code is the truth. Write one only when the **why** is
non-obvious: a hidden constraint, a workaround anchored to something verifiable,
an invariant the type system cannot express, or an external-protocol quirk.

- Declaration doc: ≤15 lines. Package comment: ≤8 lines, or ≤40 in a `doc.go`.
- Every other comment: ≤3 lines. Struct-field and trailing `//`: 1 line.
- Never: restatements of the code, phase/stage narrative, incident or
  conversation history, section banners, commented-out code, `@param` lists.
- `TODO(#nnn):` and `HACK(#nnn):` need the issue anchor. `FIXME` is banned.
- Keep one responsibility per file. Production files have an 800-line limit and test files a 1,500-line limit. Repolint tracks existing overages per file and in total.

`go run ./tools/repolint` enforces all of it against a ratchet baseline: recorded
debt is tolerated, anything new fails CI. Never widen the baseline to land a
change — fix the code. `-update` exists for carrying debt through a rename or an
extraction, and that diff must be justified in the PR.

## Memory

- Standing instructions are hierarchical: committed/shared `REASONIX.md`,
  `AGENTS.md`, and `CLAUDE.md`; personal `*.local.md` variants; matching files in
  ancestor directories; and user-global files under the memory state root
  (`REASONIX_STATE_HOME`, otherwise `REASONIX_HOME`, otherwise `~/.reasonix` on
  macOS/Linux or `%APPDATA%\reasonix` on Windows). All distinct supported files
  in a directory load; `AGENTS.md` is not merely a fallback.
- `@path` on its own line imports another file's contents.
- `#<note>` in chat quick-adds an always-on instruction. The `remember` tool
  instead saves a fallible background fact (frontmatter file + `MEMORY.md`
  index). Fact `type` classifies content; independent `scope` controls whether it
  is project-only (the default) or explicitly global. The index and pinned
  compatibility guidance load in a host-generated `session-context` snapshot
  before the next real user turn. Standing-doc edits still receive a temporary
  tail note and enter the system prompt after reload/new session.

## Local frontend regression

Select affected tests for development, fixes, integration and packaging. Run
the full frontend suite locally only for a specific release with an explicit
need. Follow `desktop/AGENTS.md` for scope and evidence. Existing CI stays intact.

## Pre-push CI simulation

Run before every commit（脚本封装：`scripts/pre-push-ci.sh`）：

```bash
gofmt -w . && go vet ./... && make lint && go test ./internal/tool/builtin/ ./internal/boot/
```

`make lint` = golangci-lint（版本钉在 `.golangci-version`）+ repolint + 结构门 + docs links。不要跳过：`modernize` 类发现只有 lint 能抓，CI 往返代价十分钟。
## Pre-existing failures

A failure that predates your change still has to be diagnosed and driven to zero.
"Pre-existing, not mine" records where it came from; it does not close it. Decide
**which side is wrong** and act on that verdict — never leave a known red test in
the suite, because on a fork branch the suite is the only guard against an
upstream cherry-pick or single-point absorption quietly overwriting our
behavior (see `docs/upstream-merge-checklist.md`), and a permanently red test
swallows the next real regression.

* **The test is stale** — the behavior it pins was deliberately changed and the
  new behavior is right → update the fixture or expectation, and say in the commit
  why the new behavior is correct. Never weaken an assertion just to pass.
* **The code is wrong** — the behavior regressed, or a helper went missing →
  fix the code, not the test.
* **The test is orphaned** — its subject was deleted and no script runs it →
  delete it, referencing the commit that removed the feature.

Confirm the failure is genuinely pre-existing first (`git stash` your change and
re-run); that check decides the framing, not whether the failure gets fixed.


The moving inventory of known reds lives in `scripts/known-failures.json`
(list: `python scripts/check-known-failures.py list`); record new findings
there, not here — this file is the cache-stable system-prompt prefix and must
not carry runtime data.
## Import cycle rule

Before importing a new internal package from a non-test file, run `go test ./path/to/target/` first: a `[setup failed]` means a cycle (test files already import back to you). Enforced by `tools/repolint/layers.go`.
## PR hygiene

- **One force-push per round of review feedback.** Multiple force-pushes destroy review history and confuse reviewers.
- **Keep the PR diff minimal.** Only the files relevant to the PR's purpose — no stray changes from other branches.
- **Amend, don't add commits, for review feedback** — keeps the commit history clean.
- **Add files by explicit path.** `git add <file1> <file2>` (or `git add -u` for tracked files only). Never `git add -A` / `git add .` — those stage other branches' or sessions' uncommitted work. Always run `git status --short` before committing and confirm the staged set matches what this PR is about.
- **Fork-only feature lands → register its anchor the same session.** Every feature/perf change that diverges from upstream gets a row in `scripts/check-fork-integrity.mjs` `CHECKS` in the same commit that lands it (see `docs/upstream-merge-checklist.md` §1.1). Anchors are semantic strings (assignment/call shape like `skipHistory: hasLocalItems`), not comments or bare symbol names — `33b6c32ec` was silently reverted by the 1.38.3 merge for a month because its function survived while its logic did not.

## Git discipline for parallel agents

Multiple subagents and Reasonix sessions may write to the same worktree at once. These rules keep that safe.

### Committing
- Commit only files you changed in this session.
- Always include `fixes #<n>` / `closes #<n>` in the commit message when an issue or PR exists.
- Stage files by explicit path (`git add internal/x/y.go internal/x/y_test.go`). Never `git add -A` / `git add .` — those sweep up other agents' uncommitted work.
- Run `git status --short` before committing and verify the staged set is only your files.

### Forbidden Git operations
- `git reset --hard` — destroys uncommitted changes
- `git checkout .` — destroys uncommitted changes
- `git clean -fd` — deletes untracked files
- `git stash` — stashes all changes including other agents' work
- `git add -A` / `git add .` — stages other agents' uncommitted work
- `git commit --no-verify` — bypasses required checks; never allowed

### Safe workflow
```bash
git status --short                          # 1. see what is yours
git add <file1> <file2> ...                  # 2. stage explicit paths only
git commit -m "fix(scope): description"      # 3. commit
git pull --rebase && git push                # 4. push (never reset/checkout)
```

### On rebase conflict
- Resolve conflicts only in files you modified.
- If the conflict is in a file you did not modify, abort and ask the user.
- Never force push.

### User override
If user instructions conflict with these rules, ask for confirmation before executing.

## PR metadata gates

Two CI guards read the PR body（脚本即真相源，本地可跑）：`scripts/check-cache-impact.sh`、`scripts/check-docs-impact.sh`。分隔符必须 ASCII `-` 或 `:`。

- **Cache-sensitive diffs**（清单见脚本）需两行：`Cache-impact: <none|low|medium|high> - <reason>` + `Cache-guard: <guard test/command>`；`none` 仅当 provider 可见前缀逐字节不变合法；空/todo/tbd 被拒。触碰 `internal/config|memory|outputstyle|skill|boot` 追加 `System-prompt-review: <reviewer>`（不接受 none/n/a）。
- **User-visible diffs**（`cmd/reasonix/`、`desktop/`、`npm/`、`internal/` 大部；测试与锁文件免）按是否同 PR 改 `docs/*.md` 二选一：`Documentation-impact: updated - <what changed>` 或 `Documentation-impact: none - <why>`。
## Working-lesson ratchet (absorbed 2026-09-24)

1. Tool-loop self-check: same command >=2 runs with no new output => switch strategy.
2. Before merging: `git branch --show-current` first (never merge toward the wrong base).
3. Cross-branch shared files (e.g. this file) merge with the reasoned side as authority; re-check `sort | uniq -d` after union-merging struct fields (265-entry duplicate => 5 red build rounds, 2026-09-24).
4. desktop is its own Go module: verify with `cd desktop && go build ./...`; pnpm/tsc does not cover it.
