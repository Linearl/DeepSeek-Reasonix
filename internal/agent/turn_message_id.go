package agent

import (
	"context"
	"sync"
)

// tl2256: the announce-then-append ordering bridge. The user_input announce
// (control layer) is emitted at admission — BEFORE the run loop appends the
// user message to the transcript — so the announce cannot read the message id
// off the transcript. The emitter mints the id once, carries it on the event
// (wire `messageId`), and stamps the SAME id here; the run loop takes it
// exactly once when building the user message (run_loop.go), which makes the
// live announce, the ledger replay and the hydrate page all surface one
// durable identity per message.
//
// Take-once is the load-bearing detail: goal auto-continuation derives later
// turns' contexts from the stamped ctx, and those turns append their OWN user
// messages. A persistent value would stamp the first turn's id onto a
// different message (duplicate id on distinct rows). The slot is consumed at
// the first turn boundary; continuation turns see empty and mint fresh.
type turnUserMessageIDKey struct{}

type turnUserMessageIDSlot struct {
	mu sync.Mutex
	id string
}

// WithTurnUserMessageID stamps the pre-minted transcript id for the next user
// message this ctx produces. Empty id is a no-op (callers without an announce
// keep the append-side mint).
func WithTurnUserMessageID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, turnUserMessageIDKey{}, &turnUserMessageIDSlot{id: id})
}

// TakeTurnUserMessageID consumes the stamped id exactly once. Empty when the
// caller never stamped one (legacy emit paths) or a previous turn already
// consumed it (goal continuation).
func TakeTurnUserMessageID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	slot, ok := ctx.Value(turnUserMessageIDKey{}).(*turnUserMessageIDSlot)
	if !ok || slot == nil {
		return ""
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	id := slot.id
	slot.id = ""
	return id
}

// PeekTurnUserMessageID reads the stamped id without consuming it (diagnostics
// only; the run loop must use Take).
func PeekTurnUserMessageID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	slot, ok := ctx.Value(turnUserMessageIDKey{}).(*turnUserMessageIDSlot)
	if !ok || slot == nil {
		return ""
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	return slot.id
}
