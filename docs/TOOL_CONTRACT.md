# Tool Contract

Read coverage, source observation and per-operation write guards are separate.
Ordinary partial `inspect`/`range` reads do not block finalization; explicit
`intent=full` and host Stops remain bounded completion requirements. See
[Read evidence lifecycle](READ_EVIDENCE_LIFECYCLE.md) for recovery and compatibility.

<a href="./TOOL_CONTRACT.zh-CN.md">简体中文</a>

This table covers the compile-time inventory from `tool.BuiltinContractEntries()`. The `Read-only` column reports `ReadOnly()` for host scheduling. Registration, first-request visibility and permission to execute are separate decisions.

| Tool | Read-only | Description |
| --- | --- | --- |
| `bash` | false | Run a shell command and return combined stdout/stderr. In the main conversation, request writes outside the workspace with the smallest set of concrete `additional_write_dirs` and a `justification`. See the child restrictions below. |
| `bash_output` | true | Read new output from a background job started with bash(run_in_background=true) or task(run_in_background=true). Returns the output produced since the last bash_output call for that job, plus its status (running/done/failed/killed). Does not block. Waiting-family map: this is the non-blocking incremental read of your own background jobs — wait is the blocking full-result collector; for a collab peer's condition use event_wait, for a sent message's single reply talk_to_session(wait=true), for mailbox reads/writes mailbox. |
| `claim_check` | true | Verify an existence claim and return a structured verdict (CONFIRMED/REFUTED with evidence, hit counts, skipped count). Use it — or the packaged `reasonix claim-check` CLI — for every negative claim written into a deliverable; sampling queries (find/head/tail) are not valid existence evidence. Scope is existence-only; unreadable entries set uncertain=true instead of a clean answer. |
| `code_index` | true | Lightweight built-in code symbol index. Prefer lsp_* for language semantics and installed code graph MCP tools for call graph, impact, and architecture relationships; use this as the local fallback for file outlines and symbol definition candidates, then verify with read_file or grep. |
| `complete_step` | true | Record the evidence-backed completion of ONE step of an approved plan. Call it as you finish each step instead of silently moving on: it signs the step off with PROOF it is done - the verification you ran (command + result), the diff/files you changed, or a manual check. A completion with no evidence is REJECTED, so don't claim a step is done until you can show why. The host advances the task list for you when you sign off - it marks this step completed and moves the next to in_progress, so you don't need a separate todo_write to mark completions. Fields: `step` (which step - its title or number, matching the task list), `result` (what is now true/changed), `evidence` (>=1 item, each with `kind` = verification\|diff\|files\|manual and a `summary`, plus optional `command`/`paths`), and optional `notes`. |
| `compress` | true | Compress a selected part of the current model-visible conversation without deleting visible history. Use only when the user explicitly asks for context compression. Choose `before` to summarize everything before the uniquely matched user turn while keeping that turn and later context, or `after` to summarize from that turn through the last completed turn while keeping the active turn. The anchor must be an exact, unique excerpt from a real user message; use a longer excerpt if the tool reports multiple matches. |
| `create_goal` | true | Create a session goal on your own initiative — with or without goal mode. Use it for multi-turn objectives with an acceptance standard the user can watch in the sidebar (refactor X, investigate Y with evidence); do not use it for one-shot Q&A or work finished within this turn. Fields: `goal` (the objective as a task contract: what counts as done, constraints, output format) and `summary` (required: the tidied one-line digest shown in the sidebar, in the conversation's language). The install lands active+armed: the host continues the goal automatically after the creating turn ends; do not call update_goal for the turn that created the goal. If a live goal already exists the call is refused with a readable cause (only the user can replace it, or you may replace a completed goal) — surface the refusal instead of retrying. |
| `create_worktree` | false | Create a durable Git worktree for isolated parallel work; creates a reasonix/delivery-* branch from the source repository HEAD without modifying the source checkout. Returns worktree root, branch, and source identity. |
| `delete_range` | false | Delete a contiguous text range from a file using exact start/end text anchors. Each anchor must match exactly one line. Returns unified diff on success. Use for large deletions - smaller changes should use edit_file. |
| `delete_symbol` | false | Delete a named symbol (function, method, type, interface, const, var) from a Go source file using AST parsing. For non-Go files, use delete_range with manual anchors. |
| `edit_file` | false | Replace an exact string in a file with another. old_string must occur exactly once; add surrounding context to disambiguate. Use for targeted edits instead of rewriting the whole file. |
| `extend_research_budget` | true | Ask the host to double this turn's read-only research budget when the soft-budget nudge fired but deeper investigation is genuinely warranted. Only available after the nudge (10 -> 20 -> 40 -> 80 rounds, at most three extensions per turn); the reason is required and recorded. If the investigation does not actually need more rounds, converge and report the evidence you already have instead of calling this. |
| `glob` | true | Find files matching a glob pattern (e.g. "*.go", "internal/*/*.go", "**/*.test.ts"). Supports shell metacharacters * ? [] and the recursive ** pattern. Independent globs with no data dependency should be issued in the same round. |
| `grep` | true | Search for a regular expression in a file, or recursively under a directory (skips hidden files and files matched by .gitignore). Returns matching lines as path:line:text, capped at 200 matches. Independent searches with no data dependency should be issued in the same round. |
| `heartbeat_task_enable` | false | Enable or disable one scheduled heartbeat task by id; takes effect immediately in the running scheduler and is persisted. Requires expected_revision from the latest heartbeat_task_list; on mismatch the call fails with the current revision (read again, retry). |
| `heartbeat_task_list` | true | List the desktop app's scheduled heartbeat tasks with each task's parsed next run time, plus the config revision used as expected_revision by heartbeat_task_upsert / heartbeat_task_enable. Call it before any mutation. Field contract and revision semantics are included in the description. |
| `heartbeat_task_upsert` | false | Create or update one scheduled heartbeat task with merge semantics (sent fields overwrite, omitted fields keep their value). Invalid field names, engine-owned fields, or unparsable interval/approvalMode/scope fail immediately with the field named. Requires expected_revision from the latest heartbeat_task_list; success returns the parsed-interval receipt and the next run time. |
| `inspect_worktree_merge` | true | Inspect whether a Reasonix-managed worktree can merge back into its source branch. Reports blockers, dirty state, ahead/behind counts, changed files, and conflict files. |
| `kill_shell` | false | Terminate a running background job (bash or task) started with run_in_background. A no-op if the job has already finished or the id is unknown. |
| `ls` | true | List the entries of a directory. Directories are shown with a trailing slash; files show their byte size. Set recursive=true to list all nested files depth-first (skips .git/node_modules). Independent directory reads with no data dependency should be issued in the same round. |
| `merge_worktree_back` | false | Merge a Reasonix-managed worktree back into its source branch; requires the exact identities returned by prepare_worktree_merge so a drifted HEAD cannot silently become a different merge. |
| `move_file` | false | Move or rename a file from source_path to destination_path. Creates the destination parent directory as needed. Use instead of shell mv, Move-Item, or ren for file moves so workspace confinement and file-edit permissions apply. |
| `multi_edit` | false | Apply a list of edits to a single file atomically: each edit runs against the result of the previous one, all in memory; the file is rewritten only if every edit succeeds. Cheaper and safer than chaining edit_file calls - a failure in step 3 leaves the file untouched instead of half-edited. |
| `notebook_edit` | false | Edit one cell of a Jupyter notebook (.ipynb). Target a cell by 0-based cell_number (or cell_id). edit_mode: "replace" (default) swaps the cell's source; "insert" adds a new cell after cell_number (use -1 to prepend at the top), taking cell_type and new_source; "delete" removes the cell. cell_type is "code" or "markdown" (required for insert). Editing a code cell clears its outputs. Prefer this over edit_file for notebooks - it keeps the JSON valid. |
| `open_isolated_worktree_project` | false | Open a Reasonix-managed worktree as the session workspace so work happens inside the isolated checkout. |
| `prepare_worktree_merge` | true | Run a fresh merge inspection immediately before merging a worktree back; returns the exact identities merge_worktree_back requires, plus conflict files and blockers. |
| `read_file` | true | Read a text file with optional line offset/limit. Output prefixes each line with its 1-based number so subsequent edit_file calls can target exact lines. `intent` states why: `inspect` (default with no window, a bounded preview), `range` (default with offset/limit, one explicit window), `full` (scan the whole file, paging to the end). Use `offset` and `limit` to page through large files; the tool reports pagination hints in a trailer. Pass the `cursor` from a continuation result back unchanged to resume at the host's exact next position instead of computing an offset. Independent reads with no data dependency should be issued in the same round. |
| `screenshot` | false | Capture a top-level window (or the Reasonix window by default) to a PNG file. Requires the write path in `output`; optional `window_title` matches a visible window by case-insensitive substring. Windows: PrintWindow; other platforms return a named platform error. Gated by nothing; honors write access like write_file. |
| `set_quick_commands` | false | Manage the desktop composer's quick-command snippets. Actions: list (entries with 0-based indexes), set (replace the whole list), add (append one), edit (patch one by index), remove (delete one by index). Validation is the settings UI's own config chain (max 50 entries, title max 60 characters, text max 8192 bytes; oversized entries rejected, blank entries dropped); a failed validation writes nothing. Requires the desktop app (CLI/serve sessions get a named error). |
| `submit_feedback` | true | Submit user feedback about Reasonix to the built-in feedback store for later collection. |
| `todo_read` | true | Read the current structured task list (content, status, step_id, level) as JSON. Use this before todo_write ops or when the earlier todo_write call may have been compacted out of context, so you edit the real list instead of guessing. |
| `todo_write` | true | Record and update a structured task list for the current work. Prefer `ops` for small edits (replace/insert/delete/move by step_id) after calling todo_read; send the COMPLETE `todos` list only for a wholesale rewrite. Use it to plan multi-step work and show progress: keep exactly one item in_progress at a time, and flip an item to completed the moment it's done (don't batch completions). Skip it for trivial single-step tasks. Each item may also carry `owner` (which executor it belongs to) and `running` (a parallel executor is on it): coordination metadata only, which never changes a status or the serial rules. |
| `update_goal` | true | Report this turn's disposition for the active goal: `continue` (work is ongoing - give a concrete next_action), `complete` (the request is done and verification was attempted or reported unavailable), or `blocked` (only the user can unblock). An optional `completion` account may accompany `complete`: `verified` commands are reconciled against the session's real receipts, while `unverified` and `risks` are declarations the host cannot infer and do not block Light/Balanced completion. The host validates the claim against Delivery acceptance criteria and budget and decides whether to continue automatically. Outside an active goal turn the call fails closed without changing any state. |
| `view_image` | true | Read a local PNG, JPEG, GIF, or WebP image by path and return visual content through native vision or the configured image-understanding model. Use this for image paths instead of read_file. Maximum file size: 3 MiB; maximum dimensions: 40 million pixels. |
| `wait` | true | Block until background jobs finish, then return each job's status and final output/answer. Use to collect the result of a task(run_in_background) or bash(run_in_background) before continuing. Omit job_ids to wait for every running job. Waiting-family map: this is the blocking full-result read of your own background jobs — bash_output is the non-blocking incremental alternative; for a collab peer's condition use event_wait, for a sent message's single reply talk_to_session(wait=true), for mailbox reads/writes mailbox. |
| `web_fetch` | true | Fetch a URL over HTTPS/HTTP and return its text content. HTML pages are reduced to readable text; JSON / plain text / markdown bodies come back verbatim. Use to read documentation pages, API responses, or source files hosted somewhere the local filesystem can't reach. |
| `workflow_define` | false | Create or replace one workflow definition (declarative DAG: subagent nodes, deterministic shell gates with optional fix-until-pass loops, joins, phases, independent confirmations, salvage report). The engine validates the whole document before anything is stored — a rejected document names the offending field. |
| `workflow_get` | true | Fetch one stored workflow as its canonical JSON document — the exact contract the engine executes and the visualization panel renders. Read it back before editing with workflow_define. |
| `workflow_list` | true | List every stored workflow definition with its shape summary (node/gate/join/phase/confirm counts). Call it before workflow_get or workflow_run to see what exists. |
| `workflow_run` | false | Start one stored workflow on this session's sub-agent substrate. Returns immediately with a runId; node state events stream to this conversation (the workflow panel lights up live) and workflow_status reports progress and the final report. A run outlives the turn that started it. |
| `workflow_status` | true | Report workflow runs: per-node six-state progress (queued/running/completed/unconfirmed/failed/gate_passed with gate rounds), and for finished runs the engine report (conclusion, findings with verified/unconfirmed status, verified checks, not-covered list). With run_id: that run; without: recent runs, newest first. |
| `write_file` | false | Write content to a file at the given path (overwriting existing content). Creates parent directories as needed. |

## Schema Snapshot

Run `go test ./internal/tool -run TestBuiltinToolContractDocumentation` for both languages.
It compares names and read-only flags in both directions, checks nonempty descriptions and
canonical JSON, and injects missing, duplicate, retired and wrong-flag rows in memory.
Tool purposes are edited by hand. The live parameter contract comes from the registered schema.

## Default Full Boot Surface

`TestTL2456BootContracts` captures a local mock provider's first request and the complete
registry for base, economy, host callbacks and extended settings. The diagnostic identities
in `tool.KnownToolNames()` also include conditional tools, aliases and role-specific names.
Recognition alone grants no access. The base and economy fixtures register 100 tools and expose the same 17 names on the first request.

`agent`, `ask`, `bash`, `bash_output`, `complete_step`, `compress`, `create_goal`, `edit_file`, `kill_shell`, `read_file`, `session_hub`, `todo_write`, `update_goal`, `use_capability`, `view_image`, `wait`, `write_file`

The request depends on the enabled tools and turn context. Background jobs need a job manager,
`create_goal` needs a creator, `update_goal` needs an active goal recorder and `complete_step`
is hidden during planning. `web_search` needs an eligible search model, online mode and an
allowlist that permits it. A registration can also be used on demand through `use_capability`.

`multi_edit` belongs to the base registry. For the main conversation,
`experimental_multi_edit_injection` controls direct exposure at startup. If omitted it inherits
`experimental_tool_optimizations`. With both keys absent, use `tool:multi_edit` through
`use_capability`. Turning off injection keeps the registered tool and its write checks.
An explicit tool allowlist or role restriction can still exclude it.

### Conditional registrations

These are additions to the base registry in each fixture. The host fixture supplies local
callbacks and enables the create and delete gates. The extended fixture enables settings
without those callbacks. Only `restart_update` in this table joins the direct request.
The extended request also includes the already registered `multi_edit`. The host fixture has 108 registrations and 17 direct tools. The extended fixture has 112 and 19 respectively.

| Fixture | Tool | Read-only | Registration condition and purpose |
| --- | --- | --- | --- |
| host | `create_collab_session` | false | `OnCreateCollabSession` + `session_collab_allow_create` enable `session_hub` creation. |
| host | `delete_session` | false | `OnDeleteSession` + `session_collab_allow_delete` enable session removal. |
| host | `manage_sessions` | false | `OnManageSessions` enables session and group management. |
| host | `move_topic_to_group` | false | `OnMoveTopicToGroup` moves a topic into a group. |
| host | `rename_session` | false | `OnRenameSession` enables the alias for `rename(action=session)`. |
| host | `rename_topic` | false | `OnRenameSession` enables the alias for `rename(action=topic)`. |
| host | `trash_list` | true | Requires the delete gate and `OnTrashList` to list trash. |
| host | `trash_restore` | false | Requires the delete gate and `OnTrashRestore` to restore items. |
| extended | `compress_ranges` | true | `experimental_model_ranges_compact` registers range folding. Execution also requires `experimental_ranges_compact`. |
| extended | `curate_context` | true | `experimental_curate_context` allows replacing processed results with notes. |
| extended | `decision_pattern_solidify` | false | `experimental_decision_patterns` enables recording decision patterns. |
| extended | `drain_inbox` | false | `experimental_collab_background_delivery` enables the alias for `mailbox(action=drain)`. |
| extended | `generate_image` | false | `desktop.experimental_image_gen` enables image generation. |
| extended | `generate_speech` | false | `desktop.experimental_tts` enables speech synthesis. |
| extended | `read_session_tail` | true | `session_collab_allow_read_tail` enables reading another session’s tail. |
| extended | `recall` | true | `experimental_recall_tool` enables reading folded content. |
| extended | `restart_update` | false | `desktop.experimental_autonomous_update` registers and exposes the update tool. |
| extended | `session_control` | false | `experimental_session_control` enables stopping a session or changing its model. |
| extended | `session_release` | false | `experimental_session_control` enables releasing a session. |
| extended | `ui_interact` | false | `experimental_ui_driver` registers controlled window actions. Only Windows supports execution. |

`subscribe_session` also needs `experimental_event_trigger`. This separate service is outside
the four fixtures. Image and speech generation require a suitable connection at execution time.

### Roles and actions

| Tool and field | Recognized values | Usage |
| --- | --- | --- |
| `use_capability.action` | `list`, `search`, `inspect`, `call`, `decline` | Prefer `search` then `inspect` before a call. |
| `agent.action` | `dispatch`, `list` | Dispatch a child or inspect the available types. |
| `history.operation` | `search`, `around` | Find a hit, then read its surrounding messages. |
| `docs.operation` | `search`, `read`, `list` | Find or read embedded documentation. |
| `memory.operation` | `search`, `read`, `list` | Search or read stored facts. |
| `mailbox.action` | `peek`, `drain`, `query`, `batch_dispose` | Only the designated consumer may drain. |
| `mailbox.mode` | `archive`, `delete` | Applies to `batch_dispose` only. |
| `rename.action` | `session`, `topic`, `self` | The first two actions need a host callback. |
| `session_hub.mode` | `full`, `outline` | Applies to `tail` only when that action is available. |

- Main `bash` accepts `command`, `description`, `timeout`, `run_in_background`,
  `preserve_background_processes`, `additional_write_dirs` and `justification`.
  Request only concrete directories without globs. A nonempty directory list requires a reason.
- Writer and read-only children receive only foreground `command` when `bash` is present.
  Ask the parent agent to obtain any additional directory access. Read-only commands must
  pass the permission classifier. Explicit `write_paths` can remove `bash` on hosts without
  sandbox enforcement. The optional read-only fallback retains the classifier.
  After a sandbox write denial, give the parent the required directories. After a timeout,
  use shorter foreground commands or let the parent run the longer command.
- The planner gets `submit_plan`, read-only research tools and no `bash` or file writers.
  `complete_subtask` is a child reporting tool. `review_report` belongs to the review workflow.
- `session_hub.action` lists only registered targets. `tail` needs `read_session_tail`,
  `create` needs `create_collab_session`. Only the parent can use `rename.action=self`
  with a bound title writer.
  Actions `session` and `topic` require the host rename callback.
- `mailbox.action` supports `peek`, `query` and `batch_dispose` with cleanup `mode` of
  `archive` or `delete`. Keep `dry_run=true` for a preview. With background delivery off
  (default), the host pump is the sole consumer. `drain` remains a recognized input so
  existing callers receive the specific refusal and the `peek` alternative. With delivery
  enabled at startup, `drain` consumes by default and `settle=false` leaves the cursor intact.

## Unified Boot Surface

The host checks evidence for writes and verification. A closed-loop change requires
post-change review, verification and an evidence-backed `complete_step`. Required Skill/MCP
routes also apply to read-only answers. Structured review paths must have host-observed
read or diff evidence.

The two-model Planner and all task/fleet sub-agents also use `use_capability`
(and never direct `mcp__*` schemas). Planner and ordinary writer-capable
sub-agents may call installed or project-configured MCP without
`readOnlyHint`; Planner leaves `destructiveHint` tools for the Executor, while
ordinary sub-agents use the trusted MCP path (live authorization plus explicit
deny only). Writer/destructive calls are still serialized and recorded as
mutations for evidence, workspace leases, and closed-loop guards. Strict read-only sub-agents
share the same proxy schema and Host connections but still require
`readOnlyHint` and non-destructive at execution time. Dual-model
attaches independent proxy frontends to both Planner and Executor so a
capability discovered during planning remains directly callable after handoff;
their ledgers/audits are isolated while Host connections are shared. A
single-model session has no independent Planner.

`use_capability` is a fixed-schema proxy: prefer `search(query)` then `inspect`
one exact id then `call`. `action=list` is a compact diagnostic inventory.
Independent `list`/`search`/`inspect` calls are read-only and may be issued
together. Resolution is side-effect free: `action=list` returns compact,
sorted configured MCP server summaries without expanding every cached tool
description or starting any server. Use `action=inspect` on one enabled
`mcp-server:<name>` to read that server's live or cached tool directory without
starting it. `action=call` on a
not-yet-connected server resolves to a deferred target, Plan re-checks only an
explicit phase opt-out on the real target, and the server process starts only
after the permission gate and PreToolUse hooks approve the call. On-demand children
share the session lifetime (they outlive the starting call and exit with the
session); `action=inspect` lists live tools for connected servers and cached
schemas otherwise, never starting a process. First discovery of a server with
no schema cache goes through `action=call` on the `mcp-server:` id itself: it
resolves to a gated connect (permission name = the server's dedicated
`mcp_connect__<server>` identity, so an exact rule such as
`deny = ["mcp_connect__github"]` blocks process startup) that connects after
approval and returns the live tool directory. MCP tool rules remain exact;
`mcp__github__*` is not a tool-name glob. Installing an MCP authorizes the
Planner to use its non-destructive tools; third-party servers that omit
`destructiveHint` are treated as user-install trust. Before every connect or
`tools/call`, the frontend re-checks the current runtime enablement,
authorization, and exact Host connection identity; another project/tab's
same-name shared client is rejected without process, network, or tool dispatch.

The fixed proxy's provider-visible name, description, schema, and ordering do
not change when MCP inventory changes.

When the current frontend has a session reader, the same fixed proxy also lists
the read-only `session:tool_result` capability. It pages the complete local copy
of one tool result by UTF-8 byte offset without adding a top-level schema. Calls
require `tool_call_id`; new truncation markers also provide a stable
`result_ref`, which is required to disambiguate repeated call IDs. `offset`
defaults to 0, `limit` defaults to 16KiB and is capped at 24KiB. Each response
starts with `result_ref`, actual offset, `next_offset`, `total_bytes`, full
SHA-256, and `complete`, followed by the raw page. The reader is bound to the
current Agent session and is not inherited from a parent when a capability
frontend is cloned. A restricted child that already has `use_capability` may
read only its own results; an allowed-tools profile without the proxy is not
widened.

### On-demand tools and compatibility names

Base host tools include session queries (`history`, `list_sessions`, `read_session`), product
help (`docs`), memory (`memory`, `remember`, `forget`), task lookup (`tasklist`), commands
(`slash_command`), source and skill management (`install_source`, `install_skill`, `read_skill`,
`run_skill`, `read_only_skill`), and delegation (`task`, `read_only_task`, `parallel_tasks`,
`fleet`, `read_subagent_result`, `explore`, `research`, `review`, `security_review`).
`send_message` needs subagent messaging and a session directory. Child agents do not inherit it.

`session_hub` groups `talk_to_session`, `list_addressable_sessions`, `get_session_status`,
`set_session_purpose`, `get_message_status`, `task_card` and `extend_research_budget`, plus
the conditional tail and creation tools. `event_wait` waits for a peer and `read_collab_status`
reads collaboration events. `get_session_info`, `list_session_versions`, `adopt_session_version`
and `session_remind` serve metadata, versions and reminders.

Use `mailbox` for the `peek_own_inbox` and `query_collab_mail` aliases, `rename` for
`set_session_title`, `lsp` for `lsp_definition`, `lsp_diagnostics`, `lsp_hover`, `lsp_references`,
and `channel` for `channel_create`, `channel_list`, `channel_read`, `channel_send`,
`channel_cancel`, `channel_invite` and `channel_set_deputy`. The conditional aliases are listed
above. The retired `connect_tool_source` path is no longer registered.

`parallel_tasks` and `fleet` keep their combined result below the single-tool
output limit by returning a fair preview and a stable `Subagent reference` for
every persisted child. `read_subagent_result` pages through one referenced
final answer by UTF-8 byte offset, so long parallel research remains lossless
without injecting every report into the parent context at once. References are
restricted to the current conversation lineage and workspace.

Persisted child results also carry an explicit `status` (`completed`, `partial`,
`failed`, or `cancelled`) and `retryable` flag. A partial or failed child may
include its last visible answer and reference; use `read_subagent_result` for
inspection and the original `task`/`run_skill` `continue_from` parameter for a
retryable continuation. `session:tool_result` is only for ordinary tool output.

`TestBootToolContractMatchesProviderVisibleSurface` compares the visible registry with the actual request by name, description and canonical schema. Read-only flags come from the registry.

## Invalid arguments and recovery

The host validates concrete tool arguments before extension interception,
permission prompts, hooks, write leases, subagent execution, or tool dispatch.
An extension replacement is resolved and validated again. Invalid arguments are
an unexecuted tool error, not a permission refusal: correcting the input can
succeed on any subsequent call without an inspect action or a new user turn.
Normal permission and execution checks still apply to a corrected call.

Errors retain the target name, schema fingerprint, violation paths, and
`argument_validation:<tool>:<fingerprint>:<category>` diagnostic signature.
Feedback identifies whether parameters belong at the direct tool's input root
or inside a capability call's `arguments`. A conservative, value-free hint may
identify a single redundant `arguments` wrapper when the inner object satisfies
the concrete contract, including conditional validation. This is advice only:
the host never unwraps, coerces, fills, or executes the supplied parameters as
part of diagnosis. Legitimate `arguments` fields and nested skill contracts are
preserved. Empty/null validation compatibility remains unchanged.

Input errors returned before capability resolution also receive contract
feedback when the outer schema establishes the error. Successful resolution is
not subjected to a new envelope gate; unavailable targets and authorization
errors keep their own reasons. A malformed host schema is a configuration
problem, not something the model can fix by rewriting arguments. Existing
third-party MCP schema-compilation fallback remains unchanged.

`inspect` remains a contract discovery operation, not an unlock requirement.
There is no schema-specific error counter or third-failure tool lock. The shared
storm breaker gives a soft convergence hint after three consecutive equivalent
failed batches; multiple calls in one batch do not add multiple rounds, and a
successful result resets the existing failure streak. Parameter-only failures
receive correction advice rather than instructions about bypassing permissions.
If correction remains unsuccessful, the model may report tool argument
generation failure and unfinished work. This does not mark the work completed.
Real permission, Plan-mode, hook, and write-loop restrictions remain enforced.

Convergence is advisory. With `MaxSteps=0` and no explicit budget, there is no
fixed-round hard stop; configured step/spend limits and cancellation still work.
No extra repair-model request, provider-specific switch, or tool-schema change
is introduced. Feedback is bounded to 4 KiB and appended to the failed tool
result without rewriting prior messages or the stable provider prefix. Additional
feedback consumes context tokens; historical error messages are left intact.

Argument validation/failure/skip/remote-dispatch counters retain their meaning;
internal wrapper checks do not count as additional calls. The legacy
`capability_loop_guard.RepeatFailures` and `BlockedCalls` fields remain in metrics
for compatibility but are no longer incremented by new runs. They are not
repurposed as storm-intervention counters; existing `loop_guard` notices describe
those interventions. No session/config migration is required. Downgrading restores
the older error-recovery behavior without changing the stored conversation.
