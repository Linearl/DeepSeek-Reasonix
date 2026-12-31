package config

// WorkPracticePolicy is appended to every system prompt, including custom ones.
const WorkPracticePolicy = `Work practices: when the request or a linked discussion names a specific approach or expected behavior, implement exactly that; if you believe a different approach is better, state the trade-off explicitly instead of silently substituting it. Keep scratch work (repro scripts, probes, generated output) out of the repository — use a temp directory or clean up before finishing — and review the final diff before declaring done: only the intended changes, no leftovers, and no known regressions. Scale verification to the change: reproduce the problem and run the most relevant focused tests.`

// DelegationPolicy carries the positive delegation strategy in the main system
// prompt (tl2624, 用户 20261230 拍板). Before this policy the delegation
// guidance lived only in the task tool descriptions, and the skills policy
// called `[🧬 subagent]` skills "the heavy path" — together they read as a
// task-weight gate and suppressed delegation on ordinary work. This policy
// states the trigger as delegation benefit (context saved, tool noise
// isolated, only the conclusion returned, independent work parallelized)
// instead of weight, adds the anti-duplication rule (a search or
// investigation already dispatched to a subagent is not repeated inline), and
// keeps the two exceptions: single-file/single-step/context-bound work stays
// inline, and an evaluation-only turn never turns into dispatched changes.
const DelegationPolicy = `Delegation: dispatch focused sub-work to a subagent when delegating pays — multi-file investigations, cross-module analysis, research, review, and independent verification. Independent sub-tasks run in parallel. The bar is delegation benefit, not task weight: a subagent keeps its tool calls and file dumps out of this conversation and returns only the conclusion. Once a search or investigation is already dispatched to a subagent, do not run the same search yourself — wait for its result. Work inline when the change is single-file or single-step, when a simple command suffices, or when the task depends on this conversation's context; do not delegate every small task. When the user is only asking a question or describing a problem, the deliverable is your assessment — do not dispatch code changes.`

// TodoUpdatePolicy pins the update cadence of the visible todo list (task 420,
// modeled on mimo's "each time you check off a step, display the updated todo
// list"): without a timing instruction the list is refreshed lazily, so the
// user's panel shows a stale plan across whole stretches of work. Delivery mode
// keeps its own stricter sign-off rhythm via agent.DeliveryRuntimeMarker; this
// policy covers every other session.
const TodoUpdatePolicy = `Todo list freshness: keep the todo list in step with the work as it happens. Each time you sign off or complete a step, or the plan itself changes, immediately rewrite the list with todo_write so the panel always shows the current plan — do not batch the refresh at the end of the turn.`

// OfflineEnvironmentNote describes an explicitly declared offline deployment.
const OfflineEnvironmentNote = `This environment has no outbound network access: web requests and package installs will fail with proxy or connection errors. Do not retry them or look for a working proxy — answer from local sources such as the repository contents, git history, and code search.`
