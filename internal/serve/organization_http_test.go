package serve

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/organization"
)

// tl2610 serve-side protocol v2 tests: /sessions rows carry the scope-aware
// `organization` object, GET /organization returns the group tree, and a
// missing/unreadable roster OMITS the field instead of erroring or fabricating
// hierarchy (协议验收「缺名单」). Raw-JSON key assertions double as the
// 破坏即红 anchors: dropping groupParentId/groupOrder/topicOrder from
// SessionOrg deletes the wire key; restoring the topicID-only group table
// cross-wires the project rows and the scope assertions go red.

// orgRosterFixture plants a roster in an isolated store home: nested global
// groups + an empty group, and one project roster whose group files t-proj
// AND t-cross (the same topicIDs the global side files — the 赤途 shape).
func orgRosterFixture(t *testing.T) (storeDir string, projRoot string) {
	t.Helper()
	storeDir = t.TempDir()
	projRoot = t.TempDir()
	f := organization.File{
		GlobalTopics: []string{"t-unfiled"},
		GlobalGroups: []organization.Group{
			{ID: "g-root", Title: "1.常用", TopicIDs: []string{"t-hot", "t-cross"}},
			{ID: "g-child", Title: "子组", Parent: "g-root", TopicIDs: []string{"t-child"}},
			{ID: "g-empty", Title: "空组"},
		},
		Projects: []organization.Project{{
			Root:   projRoot,
			Topics: []string{"t-proj-unfiled"},
			Groups: []organization.Group{
				{ID: "gp-1", Title: "项目组", TopicIDs: []string{"t-proj", "t-cross"}},
			},
		}},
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
	return storeDir, projRoot
}

// orgSessionsFixture builds a serve over a session dir whose five sidecars
// cover: grouped global, nested global, project-grouped, the cross-scope
// ghost shape, unfiled, and one legacy row without any sidecar.
func orgSessionsFixture(t *testing.T, projRoot string) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	writeSidecar := func(name, scope, root, topicID string) {
		path := filepath.Join(dir, name)
		saveServeTestSession(t, path)
		meta := agent.BranchMeta{ID: agent.BranchID(path), Scope: scope, WorkspaceRoot: root, TopicID: topicID}
		if err := agent.SaveBranchMeta(path, meta); err != nil {
			t.Fatal(err)
		}
	}
	writeSidecar("a-global.jsonl", "global", "", "t-hot")
	writeSidecar("b-nested.jsonl", "global", "", "t-child")
	writeSidecar("c-project.jsonl", "project", projRoot, "t-proj")
	writeSidecar("d-cross.jsonl", "project", projRoot, "t-cross")
	writeSidecar("e-unfiled.jsonl", "global", "", "t-unfiled")
	saveServeTestSession(t, filepath.Join(dir, "f-nometa.jsonl"))

	bc := NewBroadcaster()
	exec := agent.New(nil, nil, agent.NewSession("sys"), agent.Options{}, bc)
	ctrl := control.New(control.Options{Executor: exec, Sink: bc, SessionDir: dir, SessionPath: filepath.Join(dir, "a-global.jsonl"), WorkspaceRoot: projRoot})
	server := New(ctrl, bc, config.ServeConfig{})
	t.Cleanup(ctrl.Close)
	ts := httptest.NewServer(server.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func orgGet(t *testing.T, ts *httptest.Server, path string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return resp.StatusCode, body
}

// TestSessionsRowsCarryOrganizationTL2610 pins every protocol field on the
// six row shapes through the real /sessions handler.
func TestSessionsRowsCarryOrganizationTL2610(t *testing.T) {
	_, projRoot := orgRosterFixture(t)
	ts := orgSessionsFixture(t, projRoot)
	status, list := orgSessionsRaw(t, ts)
	if status != http.StatusOK {
		t.Fatalf("/sessions = %d", status)
	}
	byName := map[string]map[string]any{}
	for _, row := range list {
		name, _ := row["name"].(string)
		byName[name] = row
	}

	// Grouped global row: g-root, root group (parentId null), order 0.
	org := orgRow(t, byName, "a-global")
	if org["groupId"] != "g-root" || org["groupParentId"] != nil || org["groupOrder"] != float64(0) {
		t.Fatalf("a-global organization = %v, want g-root/root/0", org)
	}
	if org["groupScope"] != "global" || org["groupWorkspaceRoot"] != nil {
		t.Fatalf("a-global scope pair = %v, want global/null", org)
	}
	if org["topicOrder"] != float64(0) {
		t.Fatalf("a-global topicOrder = %v, want 0 (first in g-root.TopicIDs)", org["topicOrder"])
	}
	// Old field parity: the group title string is unchanged.
	if byName["a-global"]["group"] != "1.常用" {
		t.Fatalf("a-global group = %v, want 1.常用 (old field regression)", byName["a-global"]["group"])
	}
	if _, ok := byName["a-global"]["name"]; !ok {
		t.Fatal("a-global lost its name field (old-field regression)")
	}

	// Nested row: g-child under g-root, slice-order sibling index 0.
	org = orgRow(t, byName, "b-nested")
	if org["groupId"] != "g-child" || org["groupParentId"] != "g-root" || org["groupOrder"] != float64(0) {
		t.Fatalf("b-nested organization = %v, want g-child/g-root/0", org)
	}
	if byName["b-nested"]["group"] != "子组" {
		t.Fatalf("b-nested group = %v, want 子组", byName["b-nested"]["group"])
	}

	// Project row: project group with its workspace root — never the global
	// group (赤途 guard, direct-mode half).
	org = orgRow(t, byName, "c-project")
	if org["groupId"] != "gp-1" || org["groupScope"] != "project" {
		t.Fatalf("c-project organization = %v, want gp-1/project", org)
	}
	if root, _ := org["groupWorkspaceRoot"].(string); root != projRoot {
		t.Fatalf("c-project groupWorkspaceRoot = %v, want %q", org["groupWorkspaceRoot"], projRoot)
	}

	// The ghost shape: t-cross lives in BOTH rosters; the project-scope row
	// must resolve to the PROJECT group (the old topicID-only table returned
	// the global group for exactly this row — restoring it goes red here).
	org = orgRow(t, byName, "d-cross")
	if org["groupId"] != "gp-1" || org["groupScope"] != "project" {
		t.Fatalf("d-cross organization = %v, want gp-1/project (scope-blind lookup regression)", org)
	}
	if byName["d-cross"]["group"] != "项目组" {
		t.Fatalf("d-cross group = %v, want 项目组 (scope-blind lookup regression)", byName["d-cross"]["group"])
	}

	// Unfiled row: groupId null, the persisted-list slot, global scope.
	org = orgRow(t, byName, "e-unfiled")
	if org["groupId"] != nil || org["topicOrder"] != float64(0) || org["groupScope"] != "global" {
		t.Fatalf("e-unfiled organization = %v, want null/0/global", org)
	}

	// Legacy row without a sidecar: ownership falls back to the listing
	// context's project root, ungrouped, tail topicOrder (project list has
	// exactly one unfiled entry, so the tail slot is 1).
	org = orgRow(t, byName, "f-nometa")
	if org["groupId"] != nil || org["groupScope"] != "project" {
		t.Fatalf("f-nometa organization = %v, want ungrouped project-scope", org)
	}
	if org["topicOrder"] != float64(1) {
		t.Fatalf("f-nometa topicOrder = %v, want tail 1", org["topicOrder"])
	}
}

func orgRow(t *testing.T, byName map[string]map[string]any, name string) map[string]any {
	t.Helper()
	row, ok := byName[name]
	if !ok {
		t.Fatalf("row %q missing from /sessions", name)
	}
	org, ok := row["organization"].(map[string]any)
	if !ok {
		t.Fatalf("row %q organization missing or not an object: %v", name, row["organization"])
	}
	for _, key := range []string{"groupId", "groupParentId", "groupOrder", "topicOrder", "groupScope", "groupWorkspaceRoot"} {
		if _, present := org[key]; !present {
			t.Fatalf("row %q organization lost key %q (field deleted?): %v", name, key, org)
		}
	}
	return org
}

// TestOrganizationTreeEndpointTL2610 pins GET /organization: the planted tree
// (nested, same-name-capable, empty groups included) with scope fields.
func TestOrganizationTreeEndpointTL2610(t *testing.T) {
	_, projRoot := orgRosterFixture(t)

	bc := NewBroadcaster()
	exec := agent.New(nil, nil, agent.NewSession("sys"), agent.Options{}, bc)
	ctrl := control.New(control.Options{Executor: exec, Sink: bc})
	server := New(ctrl, bc, config.ServeConfig{})
	t.Cleanup(ctrl.Close)
	ts := httptest.NewServer(server.Handler())
	t.Cleanup(ts.Close)

	status, body := orgGet(t, ts, "/organization")
	if status != http.StatusOK {
		t.Fatalf("/organization = %d (%v)", status, body)
	}
	groups, ok := body["groups"].([]any)
	if !ok || len(groups) != 4 {
		t.Fatalf("/organization groups = %v, want 4 nodes (3 global + 1 project)", body["groups"])
	}
	byID := map[string]map[string]any{}
	for _, g := range groups {
		node, _ := g.(map[string]any)
		byID[node["id"].(string)] = node
	}
	child := byID["g-child"]
	if child == nil || child["parentId"] != "g-root" || child["order"] != float64(0) || child["scope"] != "global" {
		t.Fatalf("g-child node = %v, want parent g-root order 0 scope global", child)
	}
	if child["workspaceRoot"] != nil {
		t.Fatalf("g-child workspaceRoot = %v, want null", child["workspaceRoot"])
	}
	if node := byID["g-empty"]; node == nil || node["title"] != "空组" {
		t.Fatalf("empty group missing from tree: %v", byID["g-empty"])
	}
	pg := byID["gp-1"]
	if pg == nil || pg["scope"] != "project" || pg["workspaceRoot"] != projRoot {
		t.Fatalf("gp-1 node = %v, want project scope with root %q", pg, projRoot)
	}
}

// TestOrganizationAndRowsWithoutRoster (验收「缺名单」): no roster file →
// /sessions rows OMIT the organization key entirely, /organization answers
// {"groups":[]}, both 200, no fabricated hierarchy, no error.
func TestOrganizationAndRowsWithoutRoster(t *testing.T) {
	organization.SetHomeDir(func() string { return t.TempDir() })
	t.Cleanup(func() { organization.SetHomeDir(nil) })
	projRoot := t.TempDir()
	ts := orgSessionsFixture(t, projRoot)

	status, list := orgSessionsRaw(t, ts)
	if status != http.StatusOK {
		t.Fatalf("/sessions = %d", status)
	}
	if len(list) == 0 {
		t.Fatal("/sessions answered an empty list; fixture rows vanished")
	}
	for _, row := range list {
		if _, present := row["organization"]; present {
			t.Fatalf("row %v carries organization without a roster (fabricated hierarchy)", row["name"])
		}
	}

	status, body := orgGet(t, ts, "/organization")
	if status != http.StatusOK {
		t.Fatalf("/organization = %d", status)
	}
	groups, ok := body["groups"].([]any)
	if !ok || len(groups) != 0 {
		t.Fatalf("/organization without roster = %v, want {\"groups\":[]}", body)
	}
}

// orgSessionsRaw fetches /sessions as raw decoded objects (no roster-driven
// shaping), for the omission assertions above.
func orgSessionsRaw(t *testing.T, ts *httptest.Server) (int, []map[string]any) {
	t.Helper()
	resp, err := http.Get(ts.URL + "/sessions")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var list []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("sessions body not an array: %v", err)
	}
	return resp.StatusCode, list
}
