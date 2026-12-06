package session

// session_catalog_topic_rows_test.go — 包143 ①catalog 簇 C1b 随件（破坏即红）。
//
// 迁入本包的话题行纯装配函数的机制钉（根包端到端回归保持：TestOrdinaryTreeHidesBlankShellIsPure
// 等经根侧委托/直改调用点继续在岗）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/sessioncatalog"
)

func TestNormalizeDesktopTopicScopeCanonicalizes(t *testing.T) {
	if scope, root := NormalizeDesktopTopicScope("", "x"); scope != "global" || root != "" {
		t.Fatalf("blank scope = (%q, %q), want (global, \"\")", scope, root)
	}
	if scope, root := NormalizeDesktopTopicScope("  global ", "x"); scope != "global" || root != "" {
		t.Fatalf("global scope = (%q, %q), want (global, \"\")", scope, root)
	}
	// The check is the exact literal "project": anything else folds to global.
	if scope, _ := NormalizeDesktopTopicScope("PROJECT", "x"); scope != "global" {
		t.Fatalf("uppercase scope folded to %q, want global (exact-literal match)", scope)
	}
	if scope, root := NormalizeDesktopTopicScope("project", "  root  "); scope != "project" || root != "root" {
		t.Fatalf("project scope = (%q, %q), want (project, \"root\")", scope, root)
	}
	if _, root := NormalizeDesktopTopicScope("project", "   "); root != "" {
		t.Fatalf("project scope with blank root = %q, want \"\"", root)
	}
}

func TestProjectTopicSortValuePrefersActivityByDefault(t *testing.T) {
	const created, activity = int64(100), int64(200)
	if got := ProjectTopicSortValue(created, activity, ""); got != activity {
		t.Fatalf("default mode = %d, want last activity %d", got, activity)
	}
	if got := ProjectTopicSortValue(created, 0, ""); got != created {
		t.Fatalf("default mode without activity = %d, want creation %d", got, created)
	}
	if got := ProjectTopicSortValue(created, activity, " created "); got != created {
		t.Fatalf("created mode = %d, want creation %d", got, created)
	}
	if got := ProjectTopicSortValue(0, activity, "created"); got != activity {
		t.Fatalf("created mode without creation = %d, want last activity %d", got, activity)
	}
}

func TestTopicSummaryFromCatalogTopicClassifiesSessions(t *testing.T) {
	if got := TopicSummaryFromCatalogTopic(sessioncatalog.TopicRecord{RecoveryState: "recovery_only"}, nil); !got.HasRecoveryOnly {
		t.Fatalf("recovery-only topic without visible sessions = %+v, want HasRecoveryOnly", got)
	}
	normal := sessioncatalog.TopicRecord{RecoveryState: "recovery_only"}
	got := TopicSummaryFromCatalogTopic(normal, []sessioncatalog.SessionRecord{{RecoveryCopy: true}, {Recovered: true, Turns: 3}, {Recovered: true, Turns: 5}})
	if !got.HasRecoveryOnly || !got.HasAdoptedRecovery || got.AdoptedRecoveryTurns != 5 {
		t.Fatalf("mixed copies and adopted = %+v, want recovery-only + adopted with max turns 5", got)
	}
	got = TopicSummaryFromCatalogTopic(normal, []sessioncatalog.SessionRecord{{Turns: 1}})
	if !got.HasNormalSession || got.HasRecoveryOnly {
		t.Fatalf("a normal session clears the recovery-only flag: %+v", got)
	}
	got = TopicSummaryFromCatalogTopic(sessioncatalog.TopicRecord{}, []sessioncatalog.SessionRecord{{RecoveryDigest: "  x "}})
	if !got.HasAdoptedRecovery {
		t.Fatalf("a non-blank recovery digest counts as adopted: %+v", got)
	}
}

func TestCachedSessionMetaModelCachesPerPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "20261206-130000-m.jsonl")
	if err := agent.SaveBranchMeta(path, agent.BranchMeta{ID: "m", Model: " model-x "}); err != nil {
		t.Fatalf("save meta: %v", err)
	}
	if got := CachedSessionMetaModel(path); got != "model-x" {
		t.Fatalf("model = %q, want the trimmed creation-time model", got)
	}
	// Cache hit: the answer survives deleting the sidecar.
	if err := os.Remove(path + ".meta"); err != nil {
		t.Fatalf("remove meta: %v", err)
	}
	if got := CachedSessionMetaModel(path); got != "model-x" {
		t.Fatalf("after sidecar removal = %q, want the cached creation-time model", got)
	}
	// A blank model is never cached: a fresh path with no model reads "".
	empty := filepath.Join(dir, "20261206-130001-e.jsonl")
	if err := agent.SaveBranchMeta(empty, agent.BranchMeta{ID: "e"}); err != nil {
		t.Fatalf("save meta: %v", err)
	}
	if got := CachedSessionMetaModel(empty); got != "" {
		t.Fatalf("model-less session = %q, want \"\"", got)
	}
	if got := CachedSessionMetaModel(filepath.Join(dir, "absent.jsonl")); got != "" {
		t.Fatalf("unreadable session = %q, want \"\"", got)
	}
}

func TestRuntimeSessionTranscriptBlankReadsFileShape(t *testing.T) {
	dir := t.TempDir()
	if !RuntimeSessionTranscriptBlank("") || !RuntimeSessionTranscriptBlank("   ") {
		t.Fatalf("a blank path is blank")
	}
	missing := filepath.Join(dir, "20261206-130002-x.jsonl")
	if !RuntimeSessionTranscriptBlank(missing) {
		t.Fatalf("a missing transcript is blank (fresh rotation)")
	}
	zero := filepath.Join(dir, "20261206-130003-z.jsonl")
	if err := os.WriteFile(zero, nil, 0o644); err != nil {
		t.Fatalf("write zero-byte: %v", err)
	}
	if !RuntimeSessionTranscriptBlank(zero) {
		t.Fatalf("a zero-byte transcript is blank (never-used tab stub)")
	}
	if err := os.Mkdir(filepath.Join(dir, "20261206-130004-d.jsonl"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if RuntimeSessionTranscriptBlank(filepath.Join(dir, "20261206-130004-d.jsonl")) {
		t.Fatalf("a directory is not blank")
	}
	garbage := filepath.Join(dir, "20261206-130005-g.jsonl")
	if err := os.WriteFile(garbage, []byte{0x00, 0xff, 0x7f}, 0o644); err != nil {
		t.Fatalf("write garbage: %v", err)
	}
	if RuntimeSessionTranscriptBlank(garbage) {
		t.Fatalf("an undecodable transcript keeps the row (conservative)")
	}
}

func defaultTitleRecord() sessioncatalog.TopicRecord {
	return sessioncatalog.TopicRecord{Title: tabcore.DefaultTopicTitle}
}

func TestOrdinaryTreeHidesBlankShellIsTotal(t *testing.T) {
	cases := []struct {
		name    string
		topic   sessioncatalog.TopicRecord
		running bool
		want    bool
	}{
		{"pinned rows stay", func() sessioncatalog.TopicRecord { r := defaultTitleRecord(); r.Pinned = true; return r }(), false, false},
		{"talked topics stay", func() sessioncatalog.TopicRecord { r := defaultTitleRecord(); r.Turns = 1; return r }(), false, false},
		{"running topics stay", defaultTitleRecord(), true, false},
		{"named topics stay", sessioncatalog.TopicRecord{Title: "my plan"}, false, false},
		{"blank-shell default topic hides", defaultTitleRecord(), false, true},
		{"blank-shell zh-TW default hides", sessioncatalog.TopicRecord{Title: tabcore.DefaultTopicTitleZhTW}, false, true},
		{"a session with preview keeps the row", func() sessioncatalog.TopicRecord {
			r := defaultTitleRecord()
			r.Sessions = []sessioncatalog.SessionRecord{{Preview: "hello"}}
			return r
		}(), false, false},
		{"a session with turns keeps the row", func() sessioncatalog.TopicRecord {
			r := defaultTitleRecord()
			r.Sessions = []sessioncatalog.SessionRecord{{Turns: 2}}
			return r
		}(), false, false},
	}
	for _, tc := range cases {
		if got := OrdinaryTreeHidesBlankShell(tc.topic, tc.running); got != tc.want {
			t.Errorf("%s: hide = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func page(items ...tabcore.ProjectNode) ProjectTopicPage {
	return ProjectTopicPage{Items: items}
}

func node(id string) tabcore.ProjectNode {
	return tabcore.ProjectNode{TopicID: id}
}

func TestApplyManualOrderFallbackRanksAndSinksUnknown(t *testing.T) {
	f := tabcore.DesktopProjectFile{
		GlobalManualTopicOrder: true,
		GlobalTopics:           []string{"b", "a"},
	}
	got := ApplyManualOrderFallback(ProjectTopicPageRequest{Scope: "global"}, page(node("a"), node("b"), node("c")), f)
	if len(got.Items) != 3 || got.Items[0].TopicID != "b" || got.Items[1].TopicID != "a" || got.Items[2].TopicID != "c" {
		t.Fatalf("manual order = %v, want [b a c] with the unlisted row sunk to the tail", ids(got.Items))
	}
	if got := ApplyManualOrderFallback(ProjectTopicPageRequest{Scope: "global"}, page(node("a"), node("b")), tabcore.DesktopProjectFile{GlobalTopics: []string{"b"}}); ids(got.Items)[0] != "a" {
		t.Fatalf("without the manual flag the page passes through: %v", ids(got.Items))
	}
	if got := ApplyManualOrderFallback(ProjectTopicPageRequest{Scope: "global", Cursor: "x"}, page(node("a"), node("b")), f); ids(got.Items)[0] != "a" {
		t.Fatalf("a cursor page passes through: %v", ids(got.Items))
	}
	if got := ApplyManualOrderFallback(ProjectTopicPageRequest{Scope: "global"}, page(node("a")), f); ids(got.Items)[0] != "a" {
		t.Fatalf("a single row passes through: %v", ids(got.Items))
	}
	// Project scope matches the root case-insensitively and takes that project's order.
	pf := tabcore.DesktopProjectFile{Projects: []tabcore.DesktopProject{{Root: "R:", Topics: []string{"y", "x"}, ManualTopicOrder: true}}}
	got = ApplyManualOrderFallback(ProjectTopicPageRequest{Scope: "project", WorkspaceRoot: "r:"}, page(node("x"), node("y")), pf)
	if got.Items[0].TopicID != "y" {
		t.Fatalf("project manual order = %v, want [y x]", ids(got.Items))
	}
}

func ids(items []tabcore.ProjectNode) []string {
	out := make([]string, 0, len(items))
	for _, n := range items {
		out = append(out, n.TopicID)
	}
	return out
}

func TestProjectTreePathHelpers(t *testing.T) {
	if got := NormalizeProjectRoot("  x  "); !filepath.IsAbs(got) || !strings.HasSuffix(got, "x") {
		t.Fatalf("NormalizeProjectRoot = %q, want an absolute path ending in x", got)
	}
	if NormalizeProjectRoot("") != "" {
		t.Fatalf("a blank root stays blank")
	}
	if !SameProjectRoot("x", " X ") {
		t.Fatalf("equivalent roots must match (trim/abs/case-fold per platform)")
	}
	if SameProjectRoot("C:\\a", "C:\\b") {
		t.Fatalf("different roots must not match")
	}
	for _, title := range []string{tabcore.DefaultTopicTitle, tabcore.DefaultTopicTitleEn, tabcore.DefaultTopicTitleZhTW, " 新的会话 "} {
		if !IsDefaultTopicTitle(title) {
			t.Errorf("IsDefaultTopicTitle(%q) = false, want true", title)
		}
	}
	for _, title := range []string{"", "   ", "my plan"} {
		if IsDefaultTopicTitle(title) {
			t.Errorf("IsDefaultTopicTitle(%q) = true, want false", title)
		}
	}
	dir := t.TempDir()
	if p, ok := PinnedTabSessionPath(dir, "  "); ok || p != "" {
		t.Fatalf("a blank session path resolves: (%q, %v)", p, ok)
	}
	if _, ok := PinnedTabSessionPath(dir, "note.txt"); ok {
		t.Fatalf("a non-transcript name resolves")
	}
	if _, ok := PinnedTabSessionPath("", "x.jsonl"); ok {
		t.Fatalf("a blank directory resolves")
	}
	name := "20261206-130006-p.jsonl"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	p, ok := PinnedTabSessionPath(dir, name)
	if !ok || p != filepath.Join(dir, name) {
		t.Fatalf("a bare transcript name resolves against its directory: (%q, %v)", p, ok)
	}
}
