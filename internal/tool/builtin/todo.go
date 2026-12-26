package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"reasonix/internal/evidence"
	"reasonix/internal/tool"
)

func init() { tool.RegisterBuiltin(todoWrite{}) }

// todoWrite records the agent's running task list. It has no host side effects —
// the full list lives in the call's args (the model re-sends it whole on every
// update), which a frontend renders as a checklist. Execute validates serial
// shape and stable identities, then acks with a count. Progress is not a
// delivery receipt: complete_step remains the optional evidence sign-off.
type todoWrite struct{}

type todoItem struct {
	Content    string `json:"content"`
	Status     string `json:"status"`
	ActiveForm string `json:"activeForm,omitempty"`
	Level      int    `json:"level,omitempty"`
	StepID     string `json:"step_id,omitempty"`
	// Owner is metadata only. Running is the claim marker (tl2444): an
	// in_progress item with running=true is owned by a parallel executor —
	// no serial slot, may sit anywhere, still counts as unfinished work.
	Owner   string `json:"owner,omitempty"`
	Running bool   `json:"running,omitempty"`
	// ParentID (task 152) references the parent task's step_id. Empty = root
	// (or a flat/level list item). step_id stays the only identity.
	ParentID string `json:"parent_id,omitempty"`
	// PlanID (task 972) mirrors the top-level plan marker onto recorded items
	// (host-assigned; the model sends plan_id once per call, not per item).
	PlanID string `json:"plan_id,omitempty"`
}

func (todoWrite) Name() string { return "todo_write" }

// tl1838: structured for scanning, not one dense wall — quick rules first
// (the three the host rejects on, plus identity copy), then the loss-recovery
// posture, then the executable example, low-frequency details last.
func (todoWrite) Description() string {
	return "Record and update a structured task list for the current work; use it for multi-step work and progress, skip it for trivial single-step tasks.\n" +
		"\n" +
		"QUICK RULES (the host rejects a violating call):\n" +
		"1. OPS SHAPE — an ops element keeps `op`, `step_id` and `item` as SIBLINGS at the element's top level; step_id never goes inside `item`.\n" +
		"2. ONE in_progress — exactly one UNCLAIMED item is in_progress and it must be the FIRST unfinished item, so the list reads [completed, in_progress, pending]. Complete as they finish; don't batch. Exception: a parallel-claimed item (running=true) may be in_progress alongside it.\n" +
		"3. IDENTITY IS IMMOVABLE — a replace keeps the target's step_id exactly; to change an id, INSERT a new item with a fresh id and DELETE the old one.\n" +
		"4. COPY step_id VERBATIM — kept items re-send their original step_id; a new item gets a fresh unique id (e.g. \"plan_step_07\"); never reuse or renumber.\n" +
		"\n" +
		"LIST LOST? After a restart or context compaction the list may be gone from your view. Call todo_read FIRST and rebuild from its output — copy step_id/status verbatim, re-send the SAME plan_id it echoes; a completed entry rebuilt from memory is rejected as invented. If it answers \"no todo list is active\", no baseline exists: a fresh list with fresh step_ids is legal.\n" +
		"\n" +
		"EDITS — prefer `ops` (replace/insert/delete/move by step_id) after todo_read; if an ops call keeps being rejected, fall back to one wholesale rewrite: send the COMPLETE `todos` list with every kept item's original step_id.\n" +
		"Minimal ops example: {\"ops\":[{\"op\":\"replace\",\"step_id\":\"plan_step_01\",\"item\":{\"content\":\"Read config\",\"status\":\"completed\"}},{\"op\":\"insert\",\"after_step_id\":\"plan_step_06\",\"item\":{\"content\":\"Add the parser\",\"status\":\"in_progress\",\"step_id\":\"plan_step_07\"}}]}\n" +
		"\n" +
		"DETAILS — statuses: pending | in_progress | completed, plus abandoned (giving the item up — say so, don't leave it dangling) and archived (completed work kept for the record; only completed items may be archived). Levels: `level` 0 is a PHASE, 1 its concrete sub-step; omit for a flat list. Trees (rare): a sub-step carries `parent_id` = the parent's step_id (parent earlier in the list); a parent signs off only once every subtask under it is finished, abandoned, or archived. If the in_progress item lands behind pending work the host auto-reorders instead of rejecting, but send the correct order."
}

func (todoWrite) Schema() json.RawMessage {
	return json.RawMessage(`{
"type":"object",
"properties":{
  "todos":{
    "type":"array",
    "description":"The complete task list, in order. Replaces any previous list. Prefer ops for small edits; send this full list only for a wholesale rewrite (also the reliable fallback when an ops call keeps being rejected) — every kept item must carry its original step_id.",
    "items":{
      "type":"object",
      "properties":{
        "content":{"type":"string","description":"Imperative description of the task."},
        "status":{"type":"string","enum":["pending","in_progress","completed","abandoned","archived"],"description":"pending | in_progress | completed. Exactly one in_progress, and it must be the FIRST unfinished item ([completed, in_progress, pending]); if it lands behind pending work the host auto-reorders instead of rejecting, but send the correct order. abandoned = giving the item up; archived = completed work kept for the record (only completed items may be archived)."},
        "activeForm":{"type":"string","description":"Present-continuous form shown while the task is in progress (e.g. \"Running tests\")."},
        "level":{"type":"integer","enum":[0,1],"description":"Nesting level: 0 = phase/milestone, 1 = a sub-step of the phase above it. Omit for a flat list."},
        "parent_id":{"type":"string","description":"Tree mode (rare): step_id of the parent task; the parent must appear earlier in the list. A parent completes or archives only after every subtask under it is finished, abandoned, or archived."},
        "step_id":{"type":"string","description":"Stable identity, e.g. \"plan_step_02\". Copy it verbatim from the item's previous entry so completions stay attached across retitles, insertions, and reordering; a genuinely new item gets a fresh unique id. Also the handle other items' parent_id references."},
        "owner":{"type":"string","description":"Optional executor label (\"main\", \"subagent:api\", ...). Metadata only: never changes status; no validator reads it."},
        "running":{"type":"boolean","description":"Claim marker: a parallel executor is currently on this item. An in_progress item with running=true occupies no serial slot — it may sit alongside the single unclaimed current item (or after pending work), and a new parallel item may be inserted straight as in_progress+running=true. Still counts as unfinished work."}
      },
      "required":["content","status"]
    }
  },
  "ops":{
    "type":"array",
    "description":"Optional incremental edits applied to the current host list, then validated as a full list. Use after todo_read; omit when sending todos. An op element's target step_id sits at the ELEMENT'S TOP LEVEL, next to \"op\" and \"item\" — not inside \"item\". The value must be a real JSON array, never a quoted string.",
    "items":{
      "type":"object",
      "properties":{
        "op":{"type":"string","enum":["replace","insert","delete","move"]},
        "step_id":{"type":"string","description":"Target item identity (replace/delete/move; ignored for insert). Put it HERE, at the op element's top level next to \"op\" and \"item\" — not inside \"item\"."},
        "after_step_id":{"type":"string","description":"Insert/move: place after this step_id; empty = end of list. When inserting a child, place it after its parent's subtree so the parent stays earlier in the list."},
        "item":{"type":"object","description":"replace/insert payload (content,status,activeForm,level,step_id,parent_id). Its step_id is the ITEM's identity, not the op's target.","properties":{
          "content":{"type":"string"},"status":{"type":"string","enum":["pending","in_progress","completed","abandoned","archived"]},
          "activeForm":{"type":"string"},"level":{"type":"integer","enum":[0,1]},"step_id":{"type":"string","description":"This item's own identity — not the op's target. replace must keep it exactly (identity is immovable); to change an id, insert a new item with a fresh id and delete the old one."},
          "parent_id":{"type":"string","description":"Task 152 tree: parent task's step_id; the parent must appear earlier in the list."},
          "owner":{"type":"string"},"running":{"type":"boolean","description":"Claim marker: a parallel executor owns this item; in_progress+running may sit alongside the single unclaimed current item."}
        }}
      },
      "required":["op"]
    }
  },
  "plan_id":{"type":"string","description":"Plan marker. DESTRUCTIVE: sending a NEW value archives the ENTIRE current plan — the user's todo panel switches to a sealed/archived view (it empties). Never send a turn id, timestamp, or invented marker. Send a NEW value ONLY when genuinely starting a different plan (the write is then a legal wholesale replacement; the old plan is archived). If you switched by mistake, recover immediately: re-send the ORIGINAL full list with its ORIGINAL plan_id (todo_read echoes the current marker). Re-send the SAME value (or omit it) while working inside the current plan."}
}
}`)
}

// ReadOnly is true: todo_write only records a list (no filesystem or process
// effect), so it never needs approval and stays available in plan mode — where
// laying out a plan as todos is exactly the point.
func (todoWrite) ReadOnly() bool { return true }

func (todoWrite) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Todos  []todoItem `json:"todos"`
		Ops    []todoOp   `json:"ops"`
		PlanID string     `json:"plan_id"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	// tl1553: strip embedded control characters from step_id/parent_id on the
	// way in (tokenizer-emitted \r at snake_case split points, the tl1310
	// mechanism family — 2026-11-11 field case stored a polluted step_id that
	// byte matching could never hit again). Every validator below then runs on
	// clean identities, and the receipt parser applies the same cleanup so the
	// recorded baseline matches. Idempotent; clean ids pass byte-identical.
	for i := range p.Todos {
		if cleaned, stripped := evidence.SanitizeStepID(p.Todos[i].StepID); stripped {
			p.Todos[i].StepID = cleaned
		}
		if cleaned, stripped := evidence.SanitizeStepID(p.Todos[i].ParentID); stripped {
			p.Todos[i].ParentID = cleaned
		}
	}
	planID := strings.TrimSpace(p.PlanID)
	// Task 972: scope validation to one plan. A non-empty plan_id that differs
	// from the host's current plan marker declares a NEW plan — a wholesale
	// replacement is legal there (the old plan is archived, not forged), while
	// same-plan writes keep every continuity and anti-forgery check. An empty
	// plan_id means "continue the current plan" (backwards compatible).
	previous := todoBaseline(ctx)
	currentPlan := todoPlanMarker(previous)
	planSwitched := planID != "" && planID != currentPlan && len(previous) > 0
	// Ops path (task 68): apply to the host baseline, then validate the
	// resulting full list with the same five checks as a wholesale rewrite.
	if len(p.Ops) > 0 {
		if p.Todos != nil {
			return "", fmt.Errorf("send either todos (full list) or ops (incremental), not both")
		}
		if planSwitched {
			return "", fmt.Errorf("plan_id %q does not match the current plan; switching plans requires the full todos list — ops only edit the current plan", planID)
		}
		applied, err := applyTodoOps(previous, p.Ops)
		if err != nil {
			return "", err
		}
		p.Todos = applied
	}
	// An explicit empty todos array is still a legal wholesale rewrite (the
	// continuity validators decide whether clearing is allowed). A call with
	// neither field is a protocol error.
	if p.Todos == nil {
		return "", fmt.Errorf("todos is required (or ops that produce a list)")
	}
	// Task 972, fix 2: the host fills in stable step ids for items the model
	// sent without one — content hash plus collision counter, identical to the
	// ids the receipt parser assigns — so "create without id, complete later"
	// resolves by identity instead of dying on wording drift.
	assignStableTodoStepIDs(p.Todos)
	var done, active, pending, dropped int
	for i, t := range p.Todos {
		if t.Content == "" {
			return "", fmt.Errorf("todo %d: content is required", i+1)
		}
		if t.Level < 0 || t.Level > 1 {
			return "", fmt.Errorf("todo %d: invalid level %d (want 0 phase | 1 sub-step)", i+1, t.Level)
		}
		switch t.Status {
		case "completed", "archived":
			done++
		case "in_progress":
			active++
		case "abandoned":
			// Task 152: given-up work is terminal but not done — it gets its
			// own ack bucket so the model sees what it dropped.
			dropped++
		case "pending", "":
			pending++
		default:
			return "", fmt.Errorf("todo %d: invalid status %q (want pending|in_progress|completed|abandoned|archived)", i+1, t.Status)
		}
	}
	// tl1354: the "current item must be the first unfinished item" ordering slip
	// is the one failure the host repairs instead of rejecting — the agent used
	// to have to decode the rule text and retry (two same-day incidents). Every
	// other validation failure still rejects below; RepairSerialTodoCurrentOrder
	// only reorders, it never invents, promotes, or drops an item.
	reordered := false
	evTodos := toEvidenceTodos(p.Todos)
	if err := evidence.ValidateSerialTodos(evTodos); err != nil {
		repaired, ok := evidence.RepairSerialTodoCurrentOrder(evTodos)
		if !ok {
			// Task 23 P0-a: attach the host's current plan so a rejected write can be
			// repaired without guessing (upstream #10023). The rule text alone left
			// the model retrying the same invalid list.
			if snapshot := todoPlanSnapshot(previous); snapshot != "" {
				return "", fmt.Errorf("%w.%s", err, snapshot)
			}
			return "", err
		}
		p.Todos = fromEvidenceTodos(repaired)
		reordered = true
	}
	if err := verifyUniqueStepIDs(p.Todos); err != nil {
		return "", err
	}
	if planSwitched {
		// Task 972: a declared plan switch archives the old plan, so the
		// same-plan continuity checks (current-step preservation, kept
		// step_ids, completed positions) do not apply — the new list starts
		// from scratch. Structural serial-shape validation above still runs.
	} else {
		if !tool.HasPlanReplacementAuthorization(ctx) {
			if err := verifyTodoCurrentContinuity(ctx, p.Todos); err != nil {
				return "", err
			}
			if err := verifyStepIDsPreserved(ctx, p.Todos); err != nil {
				return "", err
			}
		}
		if err := verifyCompletedTodoPositions(ctx, p.Todos, p.Ops); err != nil {
			return "", err
		}
	}
	ack := fmt.Sprintf("Todos updated: %d total — %d completed, %d in progress, %d pending.",
		len(p.Todos), done, active, pending)
	if dropped > 0 {
		ack += fmt.Sprintf(" %d abandoned (given up; kept in the list as a record).", dropped)
	}
	if planSwitched {
		// tl1354: the archive is user-visible (the active panel seals), so the
		// ack must carry the recovery path — a mistaken switch (e.g. a turn id
		// pasted as plan_id) is undoable by replaying the original list with
		// its original marker, and the model needs to know that on the spot.
		ack += fmt.Sprintf(" 计划已切换，旧计划 %d 项已归档。若为误传（例如把 turn id 当作 plan_id），可立即恢复：用 todo_read 查回原 plan_id，重发原完整列表并带上该 plan_id。", len(previous))
	}
	if reordered {
		ack += " Note: the in_progress item was behind pending work; the host auto-reordered it to the first unfinished slot — send the [completed, in_progress, pending] shape next time."
	}
	return ack, nil
}

// todoPlanMarker reports the plan marker the host baseline carries (the first
// non-empty per-item plan_id). Empty means an unmarked plan.
func todoPlanMarker(baseline []evidence.TodoItem) string {
	for _, item := range baseline {
		if id := strings.TrimSpace(item.PlanID); id != "" {
			return id
		}
	}
	return ""
}

// assignStableTodoStepIDs is the tool-side twin of
// evidence.AssignStableTodoStepIDs (task 972, fix 2): same content hash, same
// collision counter, so the ids the validator sees match the ids the receipt
// parser will record.
func assignStableTodoStepIDs(todos []todoItem) {
	occurrences := make(map[string]int, len(todos))
	for i := range todos {
		// tl1553: a sanitized-empty id (control characters only) counts as
		// "no id sent" so the host mints a usable one instead of storing a
		// string that renders as nothing.
		if id, _ := evidence.SanitizeStepID(todos[i].StepID); id != "" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(todos[i].Content))
		if key == "" {
			continue
		}
		n := occurrences[key]
		occurrences[key] = n + 1
		todos[i].StepID = evidence.StableTodoStepID(todos[i].Content, n)
	}
}

// verifyUniqueStepIDs keeps a step id an identity: two items claiming the same
// id would make completion attribution ambiguous again, which is the whole
// problem ids exist to remove.
func verifyUniqueStepIDs(todos []todoItem) error {
	seen := make(map[string]int, len(todos))
	for i, todo := range todos {
		id := strings.TrimSpace(todo.StepID)
		if id == "" {
			continue
		}
		if prev, ok := seen[id]; ok {
			return fmt.Errorf("todo %d %q reuses step_id %q, already claimed by todo %d; give a new item its own id", i+1, todo.Content, id, prev+1)
		}
		seen[id] = i
	}
	return nil
}

// verifyStepIDsPreserved rejects a rewrite that keeps a step but drops the id it
// arrived with. Without this the model can silently return the list to
// title-and-position identity, which is exactly what a replan invalidates.
func verifyStepIDsPreserved(ctx context.Context, todos []todoItem) error {
	previous := todoBaseline(ctx)
	if len(previous) == 0 {
		return nil
	}
	next := toEvidenceTodos(todos)
	for _, todo := range previous {
		if todo.StepID == "" {
			continue
		}
		if _, ok := evidence.MatchStepID(todo.StepID, next); ok {
			continue
		}
		match, found := evidence.MatchTodoIdentity(todo, next)
		if !found {
			continue
		}
		// Task 972, fix 2: a host-assigned id (auto_ prefix) counts as "no id
		// sent" — the model dropped an explicit identity it was given, and the
		// host silently minting a content hash must not mask that.
		if match.StepID != "" && !(strings.HasPrefix(match.StepID, evidence.AutoStepIDPrefix) && !strings.HasPrefix(todo.StepID, evidence.AutoStepIDPrefix)) {
			continue
		}
		return fmt.Errorf("todo %d %q dropped its step_id %q; re-send it with step_id %q so its completion stays attached across retitles and reordering", match.Index, match.Content, todo.StepID, todo.StepID)
	}
	return nil
}

func verifyTodoCurrentContinuity(ctx context.Context, todos []todoItem) error {
	previous := todoBaseline(ctx)
	if len(previous) == 0 {
		return nil
	}
	next := toEvidenceTodos(todos)
	if len(next) == 0 {
		return fmt.Errorf("current todo cannot be cleared while the plan is active; get host approval to replace the plan")
	}
	inProgress := -1
	for i, todo := range next {
		if strings.TrimSpace(todo.Status) == "in_progress" {
			inProgress = i
			break
		}
	}
	for i, todo := range previous {
		if strings.TrimSpace(todo.Status) != "in_progress" {
			continue
		}
		match, found := evidence.MatchTodoIdentity(todo, next)
		if !found {
			// Fork: the model may rewrite the whole list (renamed or regrouped
			// steps). The plan still needs exactly one in_progress item, which
			// ValidateSerialTodos enforces, so a rewrite is not hard-rejected.
			continue
		}
		if match.Status == "pending" || match.Status == "" {
			// Task 152: in an explicit tree the current slot legitimately
			// DESCENDS — the parent steps aside while one of its own children
			// becomes the current item. Any other demotion stays rejected.
			if inProgress >= 0 && match.Index > 0 && evidence.TodoHasAncestor(next, inProgress, match.Index-1) {
				continue
			}
			return fmt.Errorf("current todo %d %q cannot move back to pending; keep it in_progress, mark it completed, or rewrite the list so another step is in_progress", i+1, todo.Content)
		}
		// Task 152: archived means completed work kept for the record — the
		// current step must actually finish before it can be archived.
		if match.Status == "archived" {
			return fmt.Errorf("current todo %d %q cannot jump from in_progress to archived; finish it (mark it completed) and archive it afterwards, or mark it abandoned if you are giving it up", i+1, todo.Content)
		}
	}
	return nil
}

// todoPlanSnapshot renders the host's current plan so a rejected todo_write
// can be repaired without guessing (#10023). tl2444 (D): prose listing →
// evidence.TodoAuthoritativeTable (step_id+status per item + guidance).
func todoPlanSnapshot(previous []evidence.TodoItem) string {
	return evidence.TodoAuthoritativeTable(previous)
}

// verifyCompletedTodoPositions rejects completed (and archived) entries that
// are neither in the plan nor inserted by this same ops batch (tl2444 A1:
// "create as already done" is an atomic legal combo for status "completed"
// only — a fresh "archived" entry still needs to be a real signed-off step).
func verifyCompletedTodoPositions(ctx context.Context, todos []todoItem, ops []todoOp) error {
	previous := todoBaseline(ctx)
	if len(previous) == 0 {
		return nil
	}
	batchInserted := batchInsertedIdentities(ops)
	snapshot := todoPlanSnapshot(previous)
	// Reordering is allowed, duplication is not: a completed step must stay a
	// single, unambiguous entry so later identity matching cannot pick the
	// wrong one. Task 152: archived items get the same treatment — they are
	// completed work kept for the record, so inventing or duplicating one is
	// rejected exactly like a completed invention.
	seenCompleted := make(map[string]struct{}, len(todos))
	for _, todo := range todos {
		if todo.Status != "completed" && todo.Status != "archived" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(todo.Content))
		if key == "" {
			continue
		}
		if _, dup := seenCompleted[key]; dup {
			return fmt.Errorf("completed todo %q appears more than once; keep exactly one entry per completed step", todo.Content)
		}
		seenCompleted[key] = struct{}{}
	}
	for _, todo := range todos {
		if todo.Status != "completed" && todo.Status != "archived" {
			continue
		}
		// tl2444 (A1): an item this same batch inserted may land directly
		// completed. Identities outside the batch and the baseline stay
		// rejected below — inventing a completed step remains impossible.
		if todo.Status == "completed" && batchInsertedCovers(todo, batchInserted) {
			continue
		}
		// Fork: completed items may be reordered or moved by later edits (the
		// model often rewrites the whole list); they must still be steps the
		// plan already had. Inventing a brand-new "completed" entry stays
		// rejected, as does letting a completed step regress (checked below).
		if _, found := evidence.MatchTodoIdentity(toEvidenceTodo(todo), previous); !found {
			// Task 972, fix 1: "no step_id" and "invented step" are different
			// failures and must not share one message. A host-assigned id
			// (auto_ prefix) means the model never sent a step_id for this
			// item, so the host cannot tell whether it is a real step; an
			// explicit unknown id is a genuine invention.
			if strings.HasPrefix(strings.TrimSpace(todo.StepID), evidence.AutoStepIDPrefix) {
				return fmt.Errorf("completed todo %q has no step_id; re-send it with the step_id from todo_read so the host can match it to a real step (completed items may be reordered, but a fabricated step is rejected — a missing step_id is not fabrication, it is just unverifiable).%s", todo.Content, snapshot)
			}
			return fmt.Errorf("completed todo %q is not a step from the current plan; completed items may be reordered, but not invented — keep the real step content or leave it out.%s", todo.Content, snapshot)
		}
	}
	// Task 152 lifecycle rule: only completed work may be archived. Archiving
	// a step the plan still shows as open would launder unfinished work into
	// the record (with no baseline there is no history to check against).
	for _, todo := range todos {
		if todo.Status != "archived" {
			continue
		}
		match, found := evidence.MatchTodoIdentity(toEvidenceTodo(todo), previous)
		if !found {
			continue
		}
		if match.Status == "pending" || match.Status == "" || match.Status == "in_progress" {
			return fmt.Errorf("todo %q cannot be archived straight from %q; finish it (mark it completed) and archive it afterwards, or mark it abandoned if you are giving it up.%s", todo.Content, match.Status, snapshot)
		}
	}
	if len(evidence.IncompleteTodos(previous)) > 0 && !evidence.PreservesCompletedTodoPositions(previous, toEvidenceTodos(todos)) {
		return fmt.Errorf("a completed step disappeared or regressed to unfinished while the plan is active; keep every completed item in the list with status completed (reordering and inserting new steps are allowed).%s", snapshot)
	}
	return nil
}

// batchInsertedIdentities collects the identities an ops batch inserts
// (tl2444 A1): sanitized step_id plus normalized content per insert payload
// (content prefixed "content:" so it can never collide with an id key).
func batchInsertedIdentities(ops []todoOp) map[string]struct{} {
	inserted := make(map[string]struct{})
	for _, op := range ops {
		if !strings.EqualFold(strings.TrimSpace(op.Op), "insert") || op.Item == nil {
			continue
		}
		if id, _ := evidence.SanitizeStepID(op.Item.StepID); id != "" {
			inserted[id] = struct{}{}
		}
		if key := strings.ToLower(strings.TrimSpace(op.Item.Content)); key != "" {
			inserted["content:"+key] = struct{}{}
		}
	}
	return inserted
}

// batchInsertedCovers reports whether a completed item's identity belongs to
// this ops batch's inserts: an explicit step_id must match a batch id
// verbatim (post-sanitize); a host-minted auto_ id is judged by content.
// An explicit id outside the batch falls to the caller's baseline match.
func batchInsertedCovers(todo todoItem, inserted map[string]struct{}) bool {
	if len(inserted) == 0 {
		return false
	}
	if id, _ := evidence.SanitizeStepID(todo.StepID); id != "" &&
		!strings.HasPrefix(strings.TrimSpace(todo.StepID), evidence.AutoStepIDPrefix) {
		_, ok := inserted[id]
		return ok
	}
	key := strings.ToLower(strings.TrimSpace(todo.Content))
	if key == "" {
		return false
	}
	_, ok := inserted["content:"+key]
	return ok
}

func todoBaseline(ctx context.Context) []evidence.TodoItem {
	if ledger, ok := evidence.FromContext(ctx); ok {
		if previous, ok := ledger.LatestTodos(); ok && len(previous) > 0 {
			return previous
		}
	}
	previous, _ := evidence.TodoStateFromContext(ctx)
	return previous
}

func toEvidenceTodos(todos []todoItem) []evidence.TodoItem {
	out := make([]evidence.TodoItem, 0, len(todos))
	for _, t := range todos {
		out = append(out, toEvidenceTodo(t))
	}
	return out
}

func toEvidenceTodo(todo todoItem) evidence.TodoItem {
	return evidence.TodoItem{
		Content:    todo.Content,
		Status:     todo.Status,
		ActiveForm: todo.ActiveForm,
		Level:      todo.Level,
		StepID:     strings.TrimSpace(todo.StepID),
		Owner:      strings.TrimSpace(todo.Owner),
		Running:    todo.Running,
		ParentID:   strings.TrimSpace(todo.ParentID),
	}
}

// fromEvidenceTodos is the inverse of toEvidenceTodos, used only by the
// tl1354 auto-reorder path: the repair works in the evidence shape, so the
// reordered list is converted back before the continuity checks run. PlanID is
// deliberately not carried over — the model never sends per-item plan ids (the
// host stamps them), and the later receipt path re-stamps them.
func fromEvidenceTodos(items []evidence.TodoItem) []todoItem {
	out := make([]todoItem, 0, len(items))
	for _, item := range items {
		out = append(out, todoItem{
			Content:    item.Content,
			Status:     item.Status,
			ActiveForm: item.ActiveForm,
			Level:      item.Level,
			StepID:     item.StepID,
			Owner:      item.Owner,
			Running:    item.Running,
			ParentID:   item.ParentID,
		})
	}
	return out
}
