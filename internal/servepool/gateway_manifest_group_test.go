package servepool

// tl2266 — /manifest project-group coverage. handleManifest resolves each
// ProjectState.Group live from the shared organization store
// (desktop-projects.json, read through internal/organization — the same store
// the desktop sidebar renders); the JSON key must be present on EVERY entry,
// "" included, because gc-line deserializes the manifest and branches on key
// presence (an omitted key reads as schema drift, not "ungrouped").
//
// Break-glass pair (破坏即红对偶):
//   - TestManifestCarriesProjectGroupTitles goes red if the
//     loadProjectGroupTitles overwrite loop in handleManifest disappears;
//   - TestManifestGroupKeyAlwaysPresent goes red if the `group` JSON tag
//     regains omitempty (empty group = missing key again).
//
// The fixtures pin desktop-projects.json mtimes explicitly: organization's
// LoadFileCached keys its cache on the file mtime, and two fixtures written
// within the same filesystem timestamp tick would otherwise serve the FIRST
// test's roster to the second.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/organization"
)

// writeOrganizationFixture persists a desktop-projects.json roster into a
// temp home dir and pins its mtime so LoadFileCached's mtime-keyed cache
// cannot serve a previous test's roster.
func writeOrganizationFixture(t *testing.T, home string, f organization.File, mtime time.Time) {
	t.Helper()
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, organization.ProjectsFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(home, organization.ProjectsFile), mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

// setOrganizationHome points the organization store at a temp home dir and
// restores the previous resolver on cleanup (servepool's test binary never
// sets one, so nil is the correct restore).
func setOrganizationHome(t *testing.T, home string) {
	t.Helper()
	organization.SetHomeDir(func() string { return home })
	t.Cleanup(func() { organization.SetHomeDir(nil) })
}

// manifestProjects GETs /manifest with the bearer token and returns both the
// typed rows and the raw JSON objects (key-presence checks need the map form:
// a typed struct unmarshal cannot distinguish `group: ""` from an omitted
// key after decode).
func manifestProjects(t *testing.T, g http.Handler) ([]ProjectState, []map[string]any) {
	t.Helper()
	ts := httptest.NewServer(g)
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/manifest", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("manifest status = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var rows []ProjectState
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatalf("manifest decode: %v (%s)", err, body)
	}
	var raw []map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("manifest raw decode: %v (%s)", err, body)
	}
	return rows, raw
}

// TestManifestCarriesProjectGroupTitles covers the positive half of the
// tl2266 acceptance matrix: a project filed under a catalog group carries the
// group TITLE (not the id), a dangling group reference degrades to the raw id
// (stable grouping key, defensive branch in loadProjectGroupTitles), and the
// ungrouped control still shows the key with an empty string. Deleting the
// overwrite loop in handleManifest turns the title assertion red.
func TestManifestCarriesProjectGroupTitles(t *testing.T) {
	home := t.TempDir()
	setOrganizationHome(t, home)
	writeOrganizationFixture(t, home, organization.File{
		ProjectGroups: []organization.ProjectGroup{
			{ID: "g-work", Title: "工作项目"},
			{ID: "g-cold", Title: "冷项目"},
		},
		Projects: []organization.Project{
			{Root: `C:\tl2266-alpha`, ProjectGroup: "g-work"},
			{Root: `C:\tl2266-beta`, ProjectGroup: "g-cold"},
			{Root: `C:\tl2266-gamma`, ProjectGroup: "dangling-id"},
			{Root: `C:\tl2266-delta`},
		},
	}, time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC))

	m, err := NewManager(Config{
		ReasonixBin:  "definitely-not-a-real-binary",
		ProjectRoots: []string{`C:\tl2266-alpha`, `C:\tl2266-beta`, `C:\tl2266-gamma`, `C:\tl2266-delta`},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	rows, _ := manifestProjects(t, NewGateway(m, "secret"))
	byRoot := map[string]ProjectState{}
	for _, r := range rows {
		byRoot[r.Root] = r
	}
	want := map[string]string{
		`C:\tl2266-alpha`: "工作项目",        // catalog reference resolves to the title
		`C:\tl2266-beta`:  "冷项目",         // second group, same mechanics
		`C:\tl2266-gamma`: "dangling-id", // dangling reference keeps the raw id
		`C:\tl2266-delta`: "",            // unfiled control: empty, key still present
	}
	for root, group := range want {
		r, ok := byRoot[root]
		if !ok {
			t.Fatalf("manifest missing project for root %q: %+v", root, rows)
		}
		if r.Group != group {
			t.Fatalf("root %q group = %q, want %q", root, r.Group, group)
		}
	}
}

// TestManifestGroupKeyAlwaysPresent covers the empty-roster half (the shape
// gc-line actually saw in the 20261216 integration pass): with NO group filed
// anywhere, every manifest entry still carries the `group` key with an empty
// string — including the virtual "global" scope. Re-adding omitempty to the
// Group JSON tag turns this red (key disappears); so does dropping the
// ProjectState.Group field.
func TestManifestGroupKeyAlwaysPresent(t *testing.T) {
	home := t.TempDir()
	setOrganizationHome(t, home)
	// Roster with real projects, none grouped — mirrors the production store
	// observed on 20261216 (catalog present, assignments absent).
	writeOrganizationFixture(t, home, organization.File{
		ProjectGroups: []organization.ProjectGroup{
			{ID: "g-work", Title: "工作项目"},
		},
		Projects: []organization.Project{
			{Root: `C:\tl2266-alpha`},
			{Root: `C:\tl2266-beta`},
		},
	}, time.Date(2026, 12, 16, 12, 30, 0, 0, time.UTC))

	m, err := NewManager(Config{
		ReasonixBin:  "definitely-not-a-real-binary",
		ProjectRoots: []string{`C:\tl2266-alpha`, `C:\tl2266-beta`},
		Virtual: []ProjectState{
			{ID: "global", Name: "Global", Root: "Global"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	rows, raw := manifestProjects(t, NewGateway(m, "secret"))
	if len(rows) != 3 {
		t.Fatalf("manifest rows = %d, want 3 (2 real + global)", len(rows))
	}
	if len(raw) != len(rows) {
		t.Fatalf("raw rows = %d, want %d", len(raw), len(rows))
	}
	for i := range raw {
		group, ok := raw[i]["group"]
		if !ok {
			t.Fatalf("manifest entry %d (%+v) has NO group key — omitempty regression", i, rows[i])
		}
		if s, isStr := group.(string); !isStr || s != "" {
			t.Fatalf("manifest entry %d group = %#v, want empty string", i, group)
		}
	}
}

// TestManifestGroupUnreadableStore covers the store-missing edge (A4): with
// no desktop-projects.json on disk the manifest still renders every entry
// with the group key present and empty — loadProjectGroupTitles's documented
// fall-back-to-empty behaviour, never a panic and never a dropped key.
func TestManifestGroupUnreadableStore(t *testing.T) {
	home := t.TempDir() // deliberately no fixture file
	setOrganizationHome(t, home)

	m, err := NewManager(Config{
		ReasonixBin:  "definitely-not-a-real-binary",
		ProjectRoots: []string{`C:\tl2266-alpha`},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	rows, raw := manifestProjects(t, NewGateway(m, "secret"))
	if len(rows) != 1 {
		t.Fatalf("manifest rows = %d, want 1", len(rows))
	}
	if _, ok := raw[0]["group"]; !ok {
		t.Fatalf("manifest entry has NO group key with an unreadable store")
	}
	if rows[0].Group != "" {
		t.Fatalf("group = %q, want empty when the roster is unreadable", rows[0].Group)
	}
}
