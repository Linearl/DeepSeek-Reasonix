package evidence

// tl2444 (C): running=true is the claim marker — the item is owned by a
// parallel executor, so it is real unfinished work everywhere but occupies
// no serial slot in the todo state machines.

// todoClaimed reports whether an in_progress item carries the running=true
// claim marker (tl2444): owned by a parallel executor, so it stays real
// unfinished work everywhere but occupies no serial slot.
func todoClaimed(todo TodoItem) bool {
	return todoStatus(todo.Status) == "in_progress" && todo.Running
}

// todoRewritable adds the tl2444 claim marker to the legacy-rewrite check: a
// claimed item is in flight out-of-band — demoting it would drop the claim.
func todoRewritable(todo TodoItem) bool {
	if todoClaimed(todo) {
		return false
	}
	return todoRewritableStatus(todo.Status)
}
