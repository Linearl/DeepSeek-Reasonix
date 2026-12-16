package servepool

import (
	"encoding/json"
	"net/http"
	"testing"
)

// tl2265 covers the GET /tabs wire shape for the session-group field: every
// TabListEntry carries `group` (the desktop sidebar's session-group title,
// resolved desktop-side from the shared organization roster) and the key is
// ALWAYS present — an unfiled topic reads as an empty string, never as a
// missing key (aligned with the manifest ProjectState.Group shape, tl2266:
// remote clients branch on a constant key). The fill logic lives in the
// desktop bridge; these tests pin the wire half through the real gateway
// handler with the tl2222 fake bridge.

// TestTabsListCarriesGroupFieldTL2265 (验收矩阵 A1/A2): the wire row for a
// grouped topic has a `group` key with the group title; the row for an
// unfiled topic carries the SAME key as an empty string. Raw-JSON
// assertions, not struct round-trips: the contract is the bytes on the wire.
// If the struct field or its json tag is dropped, the key vanishes and this
// goes red; if omitempty sneaks back in, the unfiled row loses its constant
// key and this goes red too.
func TestTabsListCarriesGroupFieldTL2265(t *testing.T) {
	bridge := &fakeTabBridgeTL2222{list: []TabListEntry{{
		TabID: "tab-grouped", TopicID: "topic-1",
		Group: "1.常用",
	}, {
		TabID: "tab-unfiled", TopicID: "topic-2", // unfiled: Group stays ""
	}}}
	_, ts := newTabsTestGatewayTL2222(t, bridge)
	resp, body := tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/tabs = %d (%s), want 200", resp.StatusCode, body)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(body), &rows); err != nil {
		t.Fatalf("list body not a JSON array: %v (%s)", err, body)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d (%s), want 2", len(rows), body)
	}
	// A1: grouped row carries the key with the roster title.
	if got, ok := rows[0]["group"]; !ok || got != "1.常用" {
		t.Fatalf("grouped row group = (%v, %v), want key present with \"1.常用\"", got, ok)
	}
	// A2: unfiled row carries the key as an EMPTY STRING (key-always-present
	// contract, ProjectState.Group alignment) — other fields intact.
	got, present := rows[1]["group"]
	if !present || got != "" {
		t.Fatalf("unfiled row group = (%v, %v), want key present with empty string", got, present)
	}
	if rows[1]["tabId"] != "tab-unfiled" || rows[1]["topicId"] != "topic-2" {
		t.Fatalf("unfiled row lost its identity fields: %v", rows[1])
	}
	// Neighbor parity (tl2217 anchor): desktopLabel sits next to group on the
	// same row shape — one field landing must not reshape the others.
	if _, present := rows[0]["tabId"]; !present {
		t.Fatalf("grouped row lost tabId: %v", rows[0])
	}
}
