package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/sessiontemp"
	"reasonix/internal/tool"
)

const maxRecallPositions = 8

// RecallTool is the tl1691 readback half of the fold mechanism: bring folded
// conversation back by address or by search. Registered only while
// experimental_recall_tool is on (curate_context precedent: with the switch
// off the tool does not exist in the registry at all, so the model-visible
// surface stays byte-identical to the pre-tl1691 baseline).
type RecallTool struct{}

func (RecallTool) Name() string { return "recall" }

func (RecallTool) Description() string {
	return "Bring folded conversation back: read the #n positions listed under \"Folded work index\" in a compaction pointer, or search the whole folded region by query when no index line names what you need. Prefer re-reading a file over recalling it — a current copy beats a folded one. One budget per compaction covers both operations, and a request past it is refused whole, not truncated. Set output_mode to \"file\" to write a large recall to a session temporary file and get only its path back; read the file with read_file or search it with grep instead of pulling the whole recall into context."
}

func (RecallTool) Schema() json.RawMessage {
	return json.RawMessage(`{
"type":"object",
"additionalProperties":false,
"properties":{
  "positions":{"type":"array","minItems":1,"maxItems":8,"items":{"type":"integer","minimum":0},"description":"Read these #n addresses, from an index line or a search hit, without the '#'."},
  "query":{"type":"string","description":"Search for these words instead of reading an address. A tool result matches on its output and is addressed by the call that produced it."},
  "limit":{"type":"integer","minimum":1,"maximum":20,"description":"Search hits to return (default 8)."},
  "output_mode":{"type":"string","enum":["inline","file"],"description":"inline (default) returns the recalled content directly; file writes it to a session temporary file and returns only the path, for reading back in slices with read_file/grep. The same recall budget meters both."}
}
}`)
}

// ReadOnly is true in the permission/workspace sense: recall only reads this
// session's own canonical transcript.
func (RecallTool) ReadOnly() bool { return true }

func (RecallTool) PlanModeSafe() bool { return true }

func (RecallTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var request struct {
		Positions  []int  `json:"positions"`
		Query      string `json:"query"`
		Limit      int    `json:"limit"`
		OutputMode string `json:"output_mode"`
	}
	if err := json.Unmarshal(args, &request); err != nil {
		return "", fmt.Errorf("invalid recall args: %w", err)
	}
	// The arguments say which operation this is: positions read, a query
	// searches. Both together is refused rather than resolved, because either
	// way the tool would do something the caller did not ask for.
	query := strings.TrimSpace(request.Query)
	if query == "" && len(request.Positions) == 0 {
		return "", fmt.Errorf("recall: give positions to read, or a query to search for them")
	}
	if len(request.Positions) > maxRecallPositions {
		return "", fmt.Errorf("recall: at most %d positions per call", maxRecallPositions)
	}
	switch request.OutputMode {
	case "", "inline", "file":
	default:
		return "", fmt.Errorf("recall: unknown output_mode %q — use \"inline\" or \"file\"", request.OutputMode)
	}
	recaller, ok := tool.ContextRecallerFromContext(ctx)
	if !ok {
		return "", fmt.Errorf("recall is unavailable outside an active agent session")
	}
	result, err := recaller.RecallContext(ctx, tool.RecallRequest{
		Positions: request.Positions, Query: query, Limit: request.Limit, OutputMode: request.OutputMode,
	})
	if err != nil {
		return "", err
	}
	if request.OutputMode == "file" {
		return deliverRecallFile(ctx, result)
	}
	if query != "" {
		return renderRecallSearch(result), nil
	}
	return renderRecall(result), nil
}

// deliverRecallFile (tl1993) writes the recalled content to the logical
// session's private temporary directory and returns only the path, so a large
// recall is read back in slices instead of filling the window. The file rides
// the session temp lifecycle: it is removed when the session's controller
// releases its sessiontemp manager (and stale dirs sweep after 24h).
//
// Budget口径: the recall was already metered by the recaller exactly as in
// inline mode — file delivery changes the return shape, not the accounting
// (候拍板：若实测 file 模式频繁触顶再评估放宽口径，见交付报告 候拍板2).
func deliverRecallFile(ctx context.Context, result tool.RecallResult) (string, error) {
	manager := sessiontemp.FromContext(ctx)
	if manager == nil {
		return "", fmt.Errorf("recall output_mode=file needs a session temporary directory, which only exists inside an active session; drop output_mode to get the content inline")
	}
	lease, err := manager.Acquire()
	if err != nil {
		return "", fmt.Errorf("recall output_mode=file could not open the session temporary directory: %w", err)
	}
	defer lease.Release()
	dir := filepath.Join(lease.Dir(), "recall")
	// tl2021 (CodeQL go/path-injection #350/#351): dir rides the session
	// temporary root, which derives from the remote-tainted session path, and
	// both flagged sinks (os.MkdirAll here and the os.WriteFile on the path
	// joined below) sit downstream of it. filepath.Join cleans its result, so
	// a real dir can never contain ".." — but the query does not model Join's
	// clean (only Clean("/"+e)), so this explicit DotDotCheck-shaped guard is
	// the barrier form it recognizes (TaintedPathCustomizations.qll
	// DotDotCheck; same recipe as tl1999 #342). Guarding dir severs the taint
	// for both sinks; it is a no-op on every reachable input.
	if strings.Contains(dir, "..") {
		return "", fmt.Errorf(`recall output_mode=file resolved a session temporary path containing ".." segments`)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("recall output_mode=file could not create its directory: %w", err)
	}
	path := filepath.Join(dir, fmt.Sprintf("recall-%d.md", time.Now().UnixNano()))
	if err := os.WriteFile(path, []byte(result.Text), 0o600); err != nil {
		return "", fmt.Errorf("recall output_mode=file could not write the recall file: %w", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Recalled content written to %s", path)
	fmt.Fprintf(&b, "\n\n[%d tokens metered; %d left before the next compaction", result.Tokens, result.BudgetLeft)
	if len(result.Hits) > 0 {
		fmt.Fprintf(&b, "; %d hits: read them with recall positions, the file holds their content", len(result.Hits))
	}
	b.WriteString("]\nRead the file with read_file or search it with grep; it is a session temporary and disappears when the session closes.")
	return b.String(), nil
}

// renderRecallSearch keeps the same footer shape as a read: the model reads
// one accounting line whichever operation it ran.
func renderRecallSearch(res tool.RecallResult) string {
	var b strings.Builder
	b.WriteString(res.Text)
	fmt.Fprintf(&b, "\n\n[searched %d folded messages; %d tokens; %d left before the next compaction",
		res.Searched, res.Tokens, res.BudgetLeft)
	if len(res.Hits) > 0 {
		b.WriteString("; read them with positions")
	}
	b.WriteString("]")
	return b.String()
}

// renderRecall puts the accounting last: the content is what the model is here
// to read, and a footer keeps the budget visible without framing every line.
func renderRecall(res tool.RecallResult) string {
	var b strings.Builder
	b.WriteString(res.Text)
	if !strings.HasSuffix(res.Text, "\n") {
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\n[recalled %s; %d tokens; %d left before the next compaction",
		positionList(res.Recalled), res.Tokens, res.BudgetLeft)
	if len(res.Missing) > 0 {
		fmt.Fprintf(&b, "; no longer addressable: %s", positionList(res.Missing))
	}
	b.WriteString("]")
	return b.String()
}

func positionList(positions []int) string {
	if len(positions) == 0 {
		return "nothing"
	}
	parts := make([]string, len(positions))
	for i, p := range positions {
		parts[i] = fmt.Sprintf("#%d", p)
	}
	return strings.Join(parts, ", ")
}
