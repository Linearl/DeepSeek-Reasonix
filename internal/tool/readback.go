package tool

import (
	"context"
)

// ReadBackObservation is the host-only record of the window an edit tool read
// back to the model after a successful write (task 603). It files exactly the
// lines the readBack section rendered — no source text is retained, only the
// canonical path, 1-based start line, and SHA-256 line digests — so the write
// gate can treat the returned window as fresh read evidence. Snapshot binds
// the window to the post-write content version, computed by the writer from
// the bytes it actually wrote; a later change anywhere else still fails the
// coverage match, so stale detection keeps working.
//
// tl2250 adds the evidence face below the rendered one. The edit writers match
// old_string against the whole file before they write, so they have read the
// full content by their own tool semantics; EvidenceLineHashes carries the
// whole post-write file (1-based start line 1) so the NEXT same-file edit is
// authorized everywhere in the file, not only inside the ±20-line rendered
// window. The rendered fields keep their model-visible meaning unchanged, and
// consumers fall back to them when the evidence face is absent (bash keeps
// filing only what it read).
type ReadBackObservation struct {
	Path       string
	StartLine  int
	LineHashes []string
	Snapshot   string
	// EvidenceStartLine / EvidenceLineHashes are the write-gate authorization
	// window (tl2250): the whole post-write content for the edit writers, empty
	// for callers that only read part of the file. Empty falls back to the
	// rendered window above.
	EvidenceStartLine  int
	EvidenceLineHashes []string
	// WindowOnly marks an observation whose hashes prove read coverage for
	// ranged edit declarations only (tl2250). A whole-file writer — write_file
	// over an existing file — must not accept it: a bash cat or an edit's
	// read-back does not put the model in the "has seen every line" position
	// the full-replace authorization requires (#9994/#9995 keep their own
	// evidence bar). A write_file observation (the model wrote the whole
	// content itself) is not WindowOnly.
	WindowOnly bool
}

// EvidenceWindow returns the authorization window the gate should file. The
// evidence face wins when present; otherwise the rendered window stands (the
// pre-tl2250 behavior, byte for byte).
func (o *ReadBackObservation) EvidenceWindow() (int, []string, bool) {
	if o == nil {
		return 0, nil, false
	}
	if o.EvidenceStartLine >= 1 && len(o.EvidenceLineHashes) > 0 {
		return o.EvidenceStartLine, o.EvidenceLineHashes, true
	}
	if o.StartLine >= 1 && len(o.LineHashes) > 0 {
		return o.StartLine, o.LineHashes, true
	}
	return 0, nil, false
}

type readBackKey struct{}

// WithReadBackCollector attaches an observation collector the executing edit
// tool fills in. Contexts are immutable, so the callee cannot hand a value
// back by deriving a new ctx; the collector is a shared cell the caller reads
// after the call. Returns the collector alongside the derived context
// (WithMCPAppCollector pattern). A nil collector means nobody records: tools
// skip the filing and keep their plain result.
func WithReadBackCollector(ctx context.Context) (context.Context, *ReadBackObservation) {
	if ctx == nil {
		ctx = context.Background()
	}
	sink := &ReadBackObservation{}
	return context.WithValue(ctx, readBackKey{}, sink), sink
}

// CollectReadBackObservation fills the call's collector. Only a fully
// observed window is accepted: an empty path or no line hashes (a failed or
// skipped read-back) never reaches the gate as evidence.
func CollectReadBackObservation(ctx context.Context, o *ReadBackObservation) {
	if ctx == nil || o == nil || o.Path == "" {
		return
	}
	if (o.EvidenceStartLine < 1 || len(o.EvidenceLineHashes) == 0) && (o.StartLine < 1 || len(o.LineHashes) == 0) {
		return
	}
	if sink, ok := ctx.Value(readBackKey{}).(*ReadBackObservation); ok && sink != nil {
		*sink = *o
	}
}

// ReadBackCollected returns the observation the executed call filed, or nil
// when the call carried no read-back (default path, switch off, or a failed
// write).
func ReadBackCollected(ctx context.Context) *ReadBackObservation {
	if ctx == nil {
		return nil
	}
	if sink, ok := ctx.Value(readBackKey{}).(*ReadBackObservation); ok {
		return sink
	}
	return nil
}
