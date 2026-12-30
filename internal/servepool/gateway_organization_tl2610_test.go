package servepool

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/organization"
)

// tl2610 servepool-side protocol v2 tests: the gateway answers GET
// /organization from the same shared projection the desktop bridge and the
// project /sessions rows use, a stopped project's /p/<id>/sessions hook rows
// pass the organization object through untouched, and both wire structs keep
// the organization key contract (present with six subkeys when projected,
// absent when the roster is missing).

func writeRosterTL2610(t *testing.T, storeDir string) {
	t.Helper()
	f := organization.File{
		GlobalGroups: []organization.Group{
			{ID: "g-root", Title: "1.常用", TopicIDs: []string{"t-hot"}},
			{ID: "g-child", Title: "子组", Parent: "g-root"},
		},
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeDir, organization.ProjectsFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	organization.SetHomeDir(func() string { return storeDir })
	t.Cleanup(func() { organization.SetHomeDir(nil) })
}

// TestGatewayOrganizationTreeTL2610: GET /organization over the real gateway
// returns the planted tree; without a roster it answers {"groups":[]} with
// 200 (缺名单 contract — never an error, never fabricated nodes).
func TestGatewayOrganizationTreeTL2610(t *testing.T) {
	storeDir := t.TempDir()
	writeRosterTL2610(t, storeDir)
	_, ts := newTabsTestGatewayTL2222(t, nil)
	resp, body := tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/organization", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/organization = %d (%s), want 200", resp.StatusCode, body)
	}
	var tree struct {
		Groups []map[string]any `json:"groups"`
	}
	if err := json.Unmarshal([]byte(body), &tree); err != nil {
		t.Fatalf("organization body not a tree: %v (%s)", err, body)
	}
	if len(tree.Groups) != 2 {
		t.Fatalf("groups = %d (%s), want the two planted global groups", len(tree.Groups), body)
	}
	byID := map[string]map[string]any{}
	for _, g := range tree.Groups {
		byID[g["id"].(string)] = g
	}
	child := byID["g-child"]
	if child == nil || child["parentId"] != "g-root" || child["order"] != float64(0) || child["scope"] != "global" || child["workspaceRoot"] != nil {
		t.Fatalf("g-child = %v, want parent g-root order 0 global null-root", child)
	}
	if root := byID["g-root"]; root == nil || root["title"] != "1.常用" {
		t.Fatalf("g-root = %v, want 1.常用", root)
	}

	// Missing roster: empty tree, still 200.
	organization.SetHomeDir(func() string { return t.TempDir() })
	resp, body = tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/organization", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/organization without roster = %d (%s), want 200", resp.StatusCode, body)
	}
	if strings.TrimSpace(body) != `{"groups":[]}` {
		t.Fatalf("missing-roster body = %q, want {\"groups\":[]}", body)
	}
}

// TestStoppedProjectSessionsPassOrganizationThroughTL2610 pins the
// /p/<id>/sessions hook path (the desktop servePoolSessionsForRoot rows): the
// gateway serializes SessionEntry.Organization verbatim — all six subkeys on
// a projected row; dropping the struct field or its tag deletes the key and
// goes red.
func TestStoppedProjectSessionsPassOrganizationThroughTL2610(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, root)
	id := WorkspaceSlug(root)
	org := &organization.SessionOrg{
		GroupID:            ptrStringTL2610("gp-1"),
		GroupParentID:      nil,
		GroupOrder:         nil,
		TopicOrder:         3,
		GroupScope:         "project",
		GroupWorkspaceRoot: ptrStringTL2610(root),
	}
	probe := &hookProbe{rows: []SessionEntry{{
		Name:         "sess-org",
		Path:         filepath.Join(root, "sessions", "sess-org.jsonl"),
		Group:        "项目组",
		Organization: org,
	}, {
		Name: "sess-plain",
		Path: filepath.Join(root, "sessions", "sess-plain.jsonl"),
	}}}
	g := NewGateway(m, "s")
	g.SetProjectSessions(probe.sessions)
	ts := httptest.NewServer(g)
	defer ts.Close()

	_, rows, body := gatewayGetSessions(t, ts, id)
	if len(rows) != 2 {
		t.Fatalf("rows = %d (%s), want 2", len(rows), body)
	}
	var raw []map[string]any
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("rows body not an array: %v (%s)", err, body)
	}
	byName := map[string]map[string]any{}
	for _, row := range raw {
		byName[row["name"].(string)] = row
	}
	orgRow := byName["sess-org"]
	orgMap, ok := orgRow["organization"].(map[string]any)
	if !ok {
		t.Fatalf("projected row organization missing: %s", body)
	}
	for _, key := range []string{"groupId", "groupParentId", "groupOrder", "topicOrder", "groupScope", "groupWorkspaceRoot"} {
		if _, present := orgMap[key]; !present {
			t.Fatalf("organization lost key %q (field deleted?): %s", key, body)
		}
	}
	if orgMap["groupId"] != "gp-1" || orgMap["groupScope"] != "project" || orgMap["topicOrder"] != float64(3) || orgMap["groupWorkspaceRoot"] != root {
		t.Fatalf("organization fields = %v, want gp-1/project/3/%q", orgMap, root)
	}
	if _, present := byName["sess-plain"]["organization"]; present {
		t.Fatal("nil SessionOrg serialized on the wire; the omitempty contract broke")
	}
}

// TestOrganizationWireShapeTL2610 pins both wire structs directly: the
// organization key carries exactly the six protocol subkeys, and a nil
// projection is omitted (never an empty fabricated object).
func TestOrganizationWireShapeTL2610(t *testing.T) {
	org := &organization.SessionOrg{
		GroupID:       ptrStringTL2610("g-root"),
		GroupParentID: nil,
		GroupOrder:    ptrIntTL2610(0),
		TopicOrder:    2,
		GroupScope:    "global",
	}
	b, err := json.Marshal(SessionEntry{Name: "s", Organization: org})
	if err != nil {
		t.Fatal(err)
	}
	var row map[string]any
	if err := json.Unmarshal(b, &row); err != nil {
		t.Fatal(err)
	}
	orgMap, ok := row["organization"].(map[string]any)
	if !ok {
		t.Fatalf("SessionEntry organization missing: %s", b)
	}
	if len(orgMap) != 6 {
		t.Fatalf("organization subkeys = %d (%v), want exactly the six protocol fields", len(orgMap), orgMap)
	}
	if orgMap["groupWorkspaceRoot"] != nil || orgMap["groupParentId"] != nil || orgMap["groupOrder"] != float64(0) {
		t.Fatalf("null fields = %v, want workspaceRoot/parentId null, order 0", orgMap)
	}
	b, err = json.Marshal(SessionEntry{Name: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if jsonContains(b, `"organization"`) {
		t.Fatalf("nil SessionEntry organization serialized: %s", b)
	}

	b, err = json.Marshal(TabListEntry{TabID: "t", Group: "", Organization: org})
	if err != nil {
		t.Fatal(err)
	}
	row = map[string]any{}
	if err := json.Unmarshal(b, &row); err != nil {
		t.Fatal(err)
	}
	if _, ok := row["organization"].(map[string]any); !ok {
		t.Fatalf("TabListEntry organization missing: %s", b)
	}
	b, err = json.Marshal(TabListEntry{TabID: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if jsonContains(b, `"organization"`) {
		t.Fatalf("nil TabListEntry organization serialized: %s", b)
	}
}

func ptrStringTL2610(s string) *string { return &s }
func ptrIntTL2610(i int) *int          { return &i }

func jsonContains(b []byte, sub string) bool {
	return strings.Contains(string(b), sub)
}
