package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"reasonix/internal/tool"
)

// writeAppendOnlyFixture builds a running-log-shaped file well past the
// detection sample, so every read of it takes the oversized snapshot path
// (tl2046).
func writeAppendOnlyFixture(t *testing.T, name string, lines int) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, name)
	var b strings.Builder
	for i := 1; i <= lines; i++ {
		fmt.Fprintf(&b, `{"seq":%d,"payload":"event body %06d padding padding padding padding"}`+"\n", i, i)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() <= int64(readFileDetectSample) {
		t.Fatalf("fixture size %d must exceed the detection sample %d", info.Size(), readFileDetectSample)
	}
	return dir, path
}

// TestOversizedAppendOnlyFileCarriesAPrefixAnchorSnapshot pins the tl2046
// unlock: a disk file past the detection sample must still establish a
// content version, so paged continuation can be bounded instead of blocked as
// an unversioned source. An unchanged append-only source hands the same
// version to every page, and the issued cursor must land the next page
// exactly where the previous one stopped.
func TestOversizedAppendOnlyFileCarriesAPrefixAnchorSnapshot(t *testing.T) {
	dir, path := writeAppendOnlyFixture(t, "events.jsonl", 20000)
	r := readFile{workDir: dir}
	_, env1, err := r.ExecuteRead(context.Background(), json.RawMessage(`{"path":"events.jsonl"}`))
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if !strings.HasPrefix(env1.Source.Identity, "prefix-sha256:") {
		t.Fatalf("oversized file identity = %q, want a prefix anchor", env1.Source.Identity)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if !strings.HasSuffix(env1.Source.Identity, ":"+strconv.FormatInt(info.Size(), 10)) {
		t.Fatalf("prefix anchor %q must pin the sampled size %d", env1.Source.Identity, info.Size())
	}
	if env1.Source.Snapshot == "" {
		t.Fatal("an oversized file must still carry a source snapshot; blocking its continuation as an unversioned source is the defect tl2046 fixes")
	}
	cursor, ok := tool.DecodeReadCursor(env1.NextCursor)
	if !ok || cursor.NextStart <= 0 {
		t.Fatalf("a paged oversized read must issue a continuation cursor, got %q (ok=%v)", env1.NextCursor, ok)
	}
	page2 := fmt.Sprintf(`{"path":"events.jsonl","offset":%d,"limit":2000}`, cursor.NextStart)
	out2, env2, err := r.ExecuteRead(context.Background(), json.RawMessage(page2))
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if env2.Source.Snapshot != env1.Source.Snapshot {
		t.Fatalf("unchanged append-only source changed version across pages: %q vs %q", env1.Source.Snapshot, env2.Source.Snapshot)
	}
	if !cursor.Matches(env2) {
		t.Fatalf("the issued cursor must match the continuation page: cursor %+v vs source %+v", cursor, env2.Source)
	}
	if len(env2.DeliveredRanges) != 1 || env2.DeliveredRanges[0].Start != cursor.NextStart {
		t.Fatalf("continuation page geometry = %+v, want it to start at %d", env2.DeliveredRanges, cursor.NextStart)
	}
	window, ok := tool.ParseReadWindow(out2)
	if !ok || len(window.Lines) == 0 {
		t.Fatalf("continuation page rendered no window: %q (ok=%v)", out2, ok)
	}
	if want := fmt.Sprintf(`{"seq":%d`, cursor.NextStart+1); !strings.HasPrefix(window.Lines[0], want) {
		t.Fatalf("continuation content misaligned: first line %q, want prefix %q", window.Lines[0], want)
	}
}

// TestPrefixAnchorMovesWhenTheSourceIsRewritten pins the protection side of
// tl2046: the anchor identifies one append-only version, so any rewrite the
// anchor can see — a changed head or a shrunken file — must move the version
// and invalidate cursors issued on the old one. Silently continuing an old
// read across a rewrite would stitch two contents into one coverage claim.
func TestPrefixAnchorMovesWhenTheSourceIsRewritten(t *testing.T) {
	dir, path := writeAppendOnlyFixture(t, "events.jsonl", 20000)
	r := readFile{workDir: dir}
	_, before, err := r.ExecuteRead(context.Background(), json.RawMessage(`{"path":"events.jsonl"}`))
	if err != nil {
		t.Fatalf("baseline read: %v", err)
	}
	if before.Source.Snapshot == "" {
		t.Fatal("baseline oversized read must carry a version")
	}
	_, stable, err := r.ExecuteRead(context.Background(), json.RawMessage(`{"path":"events.jsonl"}`))
	if err != nil {
		t.Fatalf("repeat read: %v", err)
	}
	if stable.Source.Snapshot != before.Source.Snapshot {
		t.Fatalf("an unchanged source must keep one version: %q vs %q", before.Source.Snapshot, stable.Source.Snapshot)
	}
	cursor, ok := tool.DecodeReadCursor(before.NextCursor)
	if !ok || cursor.NextStart <= 0 {
		t.Fatalf("baseline paged read must issue a cursor, got %q (ok=%v)", before.NextCursor, ok)
	}

	// A head rewrite is the in-place modification case: same size, first
	// bytes replaced.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	copy(raw, []byte(`{"rewritten":true,"payload":"head replaced by an in-place edit padding"}`))
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	_, rewritten, err := r.ExecuteRead(context.Background(), json.RawMessage(`{"path":"events.jsonl"}`))
	if err != nil {
		t.Fatalf("post-rewrite read: %v", err)
	}
	if rewritten.Source.Snapshot == before.Source.Snapshot {
		t.Fatal("a rewritten head must move the version so the old continuation stays blocked")
	}
	if cursor.Matches(rewritten) {
		t.Fatal("a cursor issued on the pre-rewrite version must not match the rewritten source")
	}

	// A shrink is the other rewrite the anchor must see: the old cursor would
	// read past the new end under the old version claim.
	if err := os.WriteFile(path, raw[:len(raw)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	_, shrunk, err := r.ExecuteRead(context.Background(), json.RawMessage(`{"path":"events.jsonl"}`))
	if err != nil {
		t.Fatalf("post-shrink read: %v", err)
	}
	if shrunk.Source.Snapshot == before.Source.Snapshot {
		t.Fatal("a shrunken source must move the version so the old continuation stays blocked")
	}
}

// TestSmallFileKeepsWholeFileIdentity pins the unchanged half of tl2046:
// files within the sample limit keep the exact whole-file digest identity,
// and the anchor never replaces it.
func TestSmallFileKeepsWholeFileIdentity(t *testing.T) {
	dir, _ := writeEnvelopeFixture(t, "a.go", 5)
	r := readFile{workDir: dir}
	env, _, ok := readEnvelope(t, r, `{"path":"a.go"}`)
	if !ok {
		t.Fatal("small read must produce an envelope")
	}
	if !strings.HasPrefix(env.Source.Identity, "raw-sha256:") {
		t.Fatalf("small file identity = %q, want the whole-file digest", env.Source.Identity)
	}
	if env.Source.Snapshot == "" {
		t.Fatal("small file must keep its snapshot")
	}
}
