# Desktop agent notes

## Local frontend regression scope

- For each change, compare against the relevant baseline. Exercise the affected
  components, production callers, existing regression cases and negative cases.
  Reproduce original failures first when testing a fix. At integration, rerun
  the affected paths including callers outside the new tests, and run frontend
  type checks across the whole project. Preserve package-level Go tests,
  build checks, bundle limits, real-data smoke tests and device acceptance.
- Run the full frontend suite locally only when the user requests it or the
  release plan identifies a specific risk that requires full coverage. Record
  the release, stable candidate commit, reason and scope. A merge, a large
  release, a shared file, an inconclusive selection or a previous handoff
  alone does not justify a full run. Reassess the delta after changes.
- Inspect uncertain dependencies and name the relevant tests explicitly.
  Verify actual hits. Record failures, skips and gaps separately. Label scoped
  results as scoped. Existing remote CI requirements remain in force.

## Go test budget (package-level 60m, tl1807)

This module's Go package (`.`) has a measured wall clock of 928s-2696s for a
full `-count=1` run: tl1789 baselines 928-1260s / 4558 tests; preexisting-red
sweep final run 1212.243s (exclusive machine); tl1807 verification run
2696.480s (contended machine, 3.5s under the 45m that batch originally
pinned — 45m only holds on an exclusive machine, hence 60m). Go's per-package
default is **10m**, so a bare `go test .` is a proven false kill: tl1775 filed
exactly that — `panic: test timed out after 10m` at 603.578s on a healthy
package (goroutine dump families all verified: stop channel / Close /
process-lifetime singleton; pure budget, not a leak — verdict and user-approved
remedy in `docs/reasonix/issues/reports/预存红集中清零-实施报告-20261124.md`,
item #5 and §八.1).

Rules:

- Run the package through `make desktop-test` / `desktop-test-short` /
  `desktop-test-times` / `desktop-test-triage` from the repo root; they carry
  `DESKTOP_TEST_TIMEOUT := 60m`.
- Any direct `go test` on this package must pass `-timeout 60m` (or higher
  when the machine is contended — 90m was used for the sweep final run; under
  extreme contention no fixed budget is safe, sweep attempt-1 died at 65min
  with no reading).
  Background long runs follow the workspace rule (`.cmd` wrapper + WMI
  `Win32_Process.Create` or a detached background shell, never a foreground
  bash call).
- A timeout panic is budget evidence first, leak evidence second: before
  filing a red, check whether the wall clock fits the measured envelope.
- Package-level load sensitivity is real: tl1807's contended full run saw
  TestStartTopicActivationFailureDetachesPreviousAndReattaches fail its event
  wait under load and pass 3/3 isolated (27.469s) — before filing, re-run the
  failing test alone with `-count=3`.

## UI design system

When generating or editing any UI in `frontend/`, read
[`frontend/DESIGN.md`](./frontend/DESIGN.md) **before** inventing new visual
rules. It is the concentrated design system for this fork (font-scale ladder,
theme-token discipline enforced by `check:theme-token`, radius/spacing tiers,
popup/menu/wall language, 383 three-layout verdict whitelist); violations are
design-system defects, not stylistic preferences (task 391).

## Transcript scroll discipline

The transcript (`frontend/src/components/Transcript.tsx`) is governed by
`TimelineProjection` and the generation-aware `TranscriptKernel`. Keep these
contracts when touching anything that can move the transcript viewport.

- **Stable identity**: one complete turn is the projection, anchor, and
  virtualization unit. Block keys come from backend entry/user identity, never
  array position. Prepend and content patches must not rename mounted blocks.
- **Stable viewport actions**: controls that can be activated while range or
  geometry state changes keep the same DOM identity. Visibility is state on a
  mounted action host; do not conditionally remount it across viewport commits.
- **Generation fence**: session/surface replacement increments the kernel
  generation. Every delayed measurement, timer, animation-frame callback, and
  write request carries that generation; stale work performs zero writes.
  Async paging owns a source-session request identity; question navigation owns
  generation plus interaction revision from request through positioned terminal
  state. Native takeover cancels navigation, not a valid source data load. Old
  completion/finally callbacks may release only their identical request.
- **Single writer**: only `frontend/src/lib/transcriptViewportWriter.ts` may
  mutate the transcript's native scroll position. Full-DOM, TanStack window,
  Markdown, selection, question navigation, prepend, composer resize, and tail
  follow all submit transactions to `TranscriptKernel`. The static gate in
  `frontend/scripts/check-single-scroll-writer.mjs` must reject any bypass.
- **Scroll provenance**: a physical writer offset remains pending until its
  matching native `scroll` event is consumed or a different offset proves
  input-owned user movement. No-op writes and input-lease renewal must not
  consume pending writer provenance. Layout scrolls without an input owner
  preserve logical intent, as do all structural geometry transactions. Touch
  momentum and native thumb release retain the existing quiet-period lease
  until their final native progress. Starting a gesture must not relabel a delayed writer event as
  native input, and top-edge pagination reacts only to native-owned upward
  movement, never a writer event or a reader moving away from the boundary.
- **Explicit terminal state**: every transaction ends committed, cancelled, or
  expired. User input and selection preempt lower-priority work; question jumps
  outrank display/prepend/restore/resize, which outrank tail follow.
- **Native geometry is authoritative**: bottom means
  `scrollHeight - scrollTop - clientHeight <= 4`. TanStack computes prefix
  sizes and mounted ranges only; its measurement compensation is disabled and
  its scroll callback must never bypass the writer.
- **Covered-range commit**: the Window Adapter may paint a TanStack candidate
  only when it covers the current native viewport. Retain the last covering
  geometry snapshot when a candidate is stale: mounted items, complete prefix, total extent,
  and scroll margin are one atomic value and must never come from different
  measurement generations. If a native jump invalidates both, rebuild once
  from the prefix-size ledger while preserving every protected block.
  Spend the bounded mount budget directionally: keep a reverse cushion, then
  allocate the remaining runway ahead of current native motion so asynchronous
  WebView scrolling cannot outrun the mounted range. Never exceed the completed
  block mount cap to hide coverage races. The cap belongs to the whole adapter,
  not only cold history: resident and protected blocks consume the same budget.
  Retire measured resident prefixes and trim optional overscan before declaring
  budget failure. Materialize third-party lazy cache views with `Array.from`;
  a Proxy over mutable typed-array sizes is not an immutable prefix snapshot.
  If no candidate, retained snapshot, or ledger reconstruction covers the
  viewport, fail closed through the shared full-DOM safety renderer before
  paint; never commit an uncovered range and detect the blank afterward.
  Unsolicited measurement notifications cannot replace the painted range while
  native input owns an unchanged viewport. An adapter-approved measurement batch
  must instead commit its complete prefix and covering range before paint; it
  cannot retain an older prefix and expose that growth during later native travel. Native viewport geometry is an
  external store: range renders must use its immutable snapshot so React
  cannot commit a range calculated before a newer compositor scroll offset.
  Window items use absolute layout `top`, not transforms that can put range
  position and native scroll state into independently committed compositor
  transactions.
- **Anchor-safe measurement commit**: DOM measurements enter a block-keyed
  staging ledger before they can change TanStack's prefix sizes. First
  materialization is distinct: each new native host must publish its real size
  and complete prefix before its first paint, not wait for gesture release.
  One generation-bound window origin can preserve common visible positions
  while new preceding blocks are measured. Translate positions, extent, range
  lookup and publication-frontier checks together; consume the origin
  continuously toward the native leading edge, never reset it abruptly at zero.
  Clear it using the committed prefix anchor in one prepaint commit after
  input ends; ordinary growth retains the input-captured Kernel anchor. Acknowledge geometry only after materialization finishes. For
  subsequent size changes, while native input owns reader intent, the entire painted viewport is immutable: both the pre-measurement
  prefix range and mounted DOM must place a block after the viewport before it
  becomes a publish boundary. The logical Kernel anchor may only move that
  boundary later. This prevents stale listeners, underestimated ranges, or
  lazy blocks from reflowing any content the reader can see. TanStack's
  `scrollMargin` is measured in the native scroller's coordinate space,
  including Transcript padding and any prefix. Earlier and visible sizes remain
  staged during native ownership; only post-viewport overscan may publish later
  changes. Newly materialized natural sizes follow the prepaint rule above.
  After ownership ends, publish staged DOM sizes under a Kernel logical-anchor
  restore transaction. Prefix layout and anchor correction must complete in
  one before-paint commit, cancelling any queued older geometry work.
  Preserve the first reading anchor, while allowing later
  blocks to move with actual content growth; freezing every old top would
  overlap expanded content. Observe mounted absolute blocks as well as the
  projection root, since local folds do not change the root extent. Tail intent
  does not refine subsequent invisible cold-history changes; first materialization
  still establishes real mounted sizes. The measurement ledger owns sizes only.
  Input leases belong to the Kernel and must not be duplicated in the window
  adapter. Re-read physical viewport geometry at measurement admission; both
  painted prefix and measured DOM must place the publication boundary beyond
  the viewport plus one viewport of runway. This reserve is not a bound on
  compositor travel. Never integrate wheel intent into a pending-distance
  barrier: a transient native backlog can exceed the mounted window and freeze
  every future measurement until release. Apply the same geometry boundary to
  wheel, touch, selection, keyboard and native-thumb ownership; the Kernel
  still rejects programmatic reader writes throughout those leases.
  Publish one immutable Reasonix snapshot, then transfer that exact published
  batch into TanStack's keyed size cache in the same browser task. Close the
  batch with a layout-effect state update and acknowledge that publication in
  the geometry commit; TanStack notification scheduling alone is insufficient. Never call
  TanStack `measure()` for a measurement publish: it clears the keyed cache and
  rebuilds the protected prefix. Never base correctness on an idle timeout,
  enable TanStack-owned ResizeObserver publication, or add platform-specific
  scroll compensation.
- **Resident active tail**: the active turn and at least the two newest
  completed turns stay in ordinary DOM. A resident block may enter windowed
  history only after it is a viewport away and owns no anchor, focus, or
  selection endpoint. Measure every contiguous leaving prefix into one ledger
  snapshot before changing the resident boundary; estimated-size migration is
  forbidden. Stream growth in reader intent performs zero writes.
- **Bounded safe mode**: two blank/invalid/correction anomalies without an
  intervening healthy frame in one generation switch that session to full DOM
  until the next surface generation. Do not add a second rendering stack or a
  persistent user flag. Normal full, windowed, and safety use one presentation
  and observer lifecycle. Immediate safety mounts all currently paged blocks
  with the last trusted cold prefix coordinates, retaining native keyed hosts,
  focus, selection, and reader offset without a structural write. It stops
  window eviction; it does not force offscreen history or large bodies to load.
- **One geometry scheduler**: full/windowed layout, ResizeObserver, surface
  paint, and auto-fill use cancellable Kernel frames. Observers bind generation
  at registration and reject queued notifications even after disconnection.
  Coalesce health validation and correction at one geometry entry; only one
  clock-owned re-observation may precede the second-fault safety latch.
- **Systemic fixes**: repair ownership, projection, measurement, or presentation
  invariants in their common layer. Do not accumulate scenario-specific retry
  branches, platform compensation, or progressively relaxed acceptance gates.
- **Deterministic clocks**: new scroll logic must go through the same
  injectable clock used by `TranscriptKernel` (`requestAnimationFrame`,
  `Date.now`, timer functions). No real sleeps or hidden retry clocks.
- **No redundant physical writes**: a transaction whose requested offset has
  already landed may commit as a no-op, but must not assign `scrollTop` again.
- **Race tests are mandatory**: any scroll-behavior change ships with a
  deterministic event sequence in `frontend/src/__tests__/transcript-kernel.test.ts`
  and, when relevant, a viewport/projection case. Run `pnpm test:transcript`
  before committing transcript changes.

## Lab feature switch retirement criterion (tl1901, 20261130)

Authority: `CONSTITUTION.md` 宪法 IV（减法优先，开关转正即删开关）and its
three terminal states. This section supplies the *entry test* for choosing
between terminal state 1 (转正 → 删开关) and terminal state 2 (保留 → 登记
owner + 守护用例); it does not add a third terminal state.

When a feature graduates to the `stable` tier in the lab (`experimentTiers.ts`
mirrored by `internal/config/render.go`'s `labFeatureTiers`), deciding whether
to **keep its switch** or **retire it into an unconditional-on path** is not a
matter of tier alone. tl1741 retired eight stable switches in one batch under
the assumption that only `fullAccess` deserved a switch; the user reviewed that
judgment on 20261130 and ruled it a **misjudgment of the criterion, not an
execution slip** ("1741 执行时我没看那么细…当时我认为只有完全访问这条需要保留
开关"). The rule that survives review:

- **Stable feature → clean the false branch and force it on.** Subtraction
  first. Keeping both a true and a false path means every later change has to
  maintain two code paths and two test sets for a capability the user is
  expected to run always.
- **Capability with a local attack surface, or with non-universal demand →
  keep the switch as Constitution IV's second terminal state ("保留 → 登记
  owner + 守护用例"), default off.** The owner is the class of users who need
  it (developer / automation tooling), not the shipping team. This is *not* the
  "永远默认关" that Constitution IV forbids — that clause targets switches
  nobody owns and nobody can turn on; a switch with a named owner class and a
  guard test is a registered retention.

Apply the second rule before the first when a feature matches it. The two
exceptions are independent of how stable the feature is: a feature can be fully
mature and still be wrong to enable unconditionally for every user.

**CDP debug endpoint is the worked example.** It was batched with the others as
"同上（开发者向，本就低频）" — but low frequency and developer-facing is exactly
why a switch belongs there, not why it should be deleted. After tl1741 it became
the only one of the eight with **no gate at all**:
`desktop/main.go:118` calls `prepareCDPDebugEndpoint()` unconditionally and
`desktop/cdp_debug_port.go:50-52` unconditionally returns
`--remote-debugging-port=0`. Every local process can read
`%APPDATA%\reasonix-desktop.exe\EBWebView/DevToolsActivePort` (observed port
56033 on 20261130) and then drive the live UI over 127.0.0.1 — a local
privilege-escalation / automation-abuse path that the other seven forced-on
features do not create (two are UI-visibility only, one is an internal pool, one
keeps a `max_runtime` guard: `desktop/app_tabs.go:242`). The user ruled on
20261130 that the other seven stay forced-on with no further change.

Restoring the switch is tl1901, and the user placed it **outside the lab**:
the lab's stable tier is the "always on, UI locked" display surface, so a
default-off switch does not belong there. It lands in the **local-server page**
(`desktop/frontend/src/components/LocalServerPage.tsx`), directly below the
resident-ACP-listener section, default off, carrying the stable tier badge —
the same page already hosts the equivalent ACP listener switch. The retired-key
WARN entry for it
(`internal/config/config_key_warn.go:49`) comes back out of the deprecated list
with it, because a live key must not warn.

Two cautions when applying this criterion:

- **Do not use "同上" in such a table.** A candidate list that groups items by
  "same as above" silently merges items with different natures. The CDP row was
  grouped with genuinely always-on capabilities and inherited their treatment.
- **Forced-on needs a guard, not just a deleted branch.** Retiring a switch
  means the capability's own safety rails must carry the load (autopilot's
  `max_runtime` check is the existing example). A retirement that leaves a
  feature bare is the defect this section exists to prevent.
- **A retained switch owes the registration Constitution IV demands.** Keeping
  it is only legitimate with a registered owner class and a guard test that
  fails if the switch silently reverts to unconditional-on (tl1901's test
  rewrite is exactly that guard: it pins the *switched* form, where the
  retired form pinned the opposite).

Related: the "stable tier" definition in `docs/PROJECT-BACKGROUND.zh-CN.md`
(推荐／可选／未稳定 three-badge display) is a *display* concern and does not
decide switch retirement; this section is the switch-retirement criterion.

## Desktop split discipline / App short-circuit ban (CONSTITUTION D14, tl1942/tl2010 20261205)

The `App` struct is a god-object: **2,188 methods scattered across 331 root files** (fork point 891/63 — the shell was born this way upstream, we out-grew it 2.5x during the fast-delivery window). The giant SCC cluster (310 mutually-blocked files) has its fabric exactly there, not in tool coupling: symbol/type sinks do not dissolve it (C-batch measured 310→309; 370 two-node cycles dissected).

Rules (authority: `CONSTITUTION.md` D14; domain summary here):

1. **New features default to `internal/desktop/<domain>/` subpackages.** Root binding shells (tabs.go / settings_app.go / app.go …) delegate only (3-5-line shell, evaluation report §4.0) — no domain logic moves in.
2. **Every new `func (a *App)` must be declared in the delivery report with its class**: binding-shell delegate or assembly. Anything else is a short-circuit violation and gets bounced. Mechanical pins are queued in pkg140: tl2026 (method-count ratchet, lock post-G value and ratchet down) + tl2027 (dependency-direction lint: orchestration→domain one-way, reverse/unregistered imports red, baseline ratchet after architecture-baseline shape).
3. **Acceptance criteria (tl2010 拍板口径)**: C-batch = four subpackages landed + tabs.go/app.go out-edges zero + cluster ≤ 250; **SCC < 100 is verified at G-batch** (shell collapse + binds.go merge = the last cut).

Migration guardrails (A-batch rework lessons, mandatory for every batch):

- converge loops must skip symbols that share the package name;
- re-diff HEAD string literals after every rewrite round (export loops mangle package names/literals);
- AST codemod pays for itself from segment 2 — batches D/E/F must carry it;
- test-follow ratio is 35-40% of the batch (move `_test.go` with its subject, always);
- companion re-pins after any line shift: `pending_state_manifest_tl1652.go` (judge = TestPendingStateManifestCoversRepository) + `check-fork-integrity.mjs` anchors (864) + source-scanning tests' relative paths.

### Target layering (direction of travel for batches D–G, ref: anc_host_rebuild_v2 three-layer model)

Direction rules, mirroring the reference project's ui→logic→algorithm model:

- **Composition root is assembly-only**: app.go keeps boot.Build + binding registration and nothing else (tl2010 拍板③ appruntime = interface injection, same Host shape). The reference project's anc_host.py is the pattern: it imports every layer, wires instances, and hands them to windows — windows never module-import the layers below.
- **One-way flow: binding shell (Wails) → orchestration (tabcore/appstate/appruntime) → domain services (internal/desktop/<domain>/ + internal/*)**. Domain services must never import shell files or frontend types (reference invariant: algorithm/ has zero Qt imports — the DSP core is pure functions loadable without the UI dependency chain; our procutil sink-family is the same shape).
- **tools/persistence are callee-side**: both shell and orchestration may call them; they call nothing above. `tools/repolint/layers.go` extension to enforce the desktop-internal direction is queued with tl2026 (mechanical pin, P3).

Known-deviation honesty: the reference project itself leaks in 4 spots (logic/* importing ui for dialog callbacks) — the rule is the standard; count and fix deviations, don't pretend they don't exist.
