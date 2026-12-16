package servepool

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tl2264 closes the virtual-project inbox gap the GC 联调 hit (tl2222 收尾件,
// 与 tl2244 同构): POST /p/<virtual>/inbox/items answered 501 while the same
// endpoint on a real project returns 202 + receipt (disposition=
// queued_followup). The virtual form routes through the SAME desktop inbox
// gate the real project's desktop-held sessions use (task 539 / tl2222 Source
// stamping) — one delivery semantic, no second chain. The selector-less
// request maps to the virtual foreground (the POST /resume-bound session,
// virtualCur) exactly as a real request without a selector maps to the
// serve's foreground. When the gate does not answer (no desktop tab holds
// the session) the virtual form answers an honest coded 409 — a virtual
// project has no serve process whose durable inbox could take the item, so
// faking a 202 would promise a delivery nothing will ever make.

// TestVirtualInboxSessionSelectorTL2264 (红证 V1/V5): a session-scoped POST
// reaches the gate with the parsed selector, intent, raw body and the device
// header (tl2219 header name), and the gate's 202 receipt passes through
// untouched. Before tl2264 this exact request answered the 501 fallback —
// the GC consumer (tl2222 8738e6e) was built against the real-project 202.
func TestVirtualInboxSessionSelectorTL2264(t *testing.T) {
	g, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})

	var got InboxGateRequest
	g.SetInboxGate(func(req InboxGateRequest) (bool, int, string, []byte) {
		got = req
		return true, http.StatusAccepted, "application/json",
			[]byte(`{"itemID":"i-9","disposition":"queued_followup","position":1,"paused":false,"idempotent":false,"source":"gateway-inbox:dev-7"}`)
	})

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/p/global/inbox/items?session=sess-a",
		strings.NewReader(`{"input":"远程补一条 follow-up","intent":"steer"}`))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set(deviceIDHeader, "dev-7")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := readAllTL2264(resp)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("virtual inbox (selector) = %d (%s), want 202 from the gate — 501 here is the tl2264 gap", resp.StatusCode, body)
	}
	var receipt map[string]any
	if err := json.Unmarshal([]byte(body), &receipt); err != nil || receipt["itemID"] != "i-9" || receipt["disposition"] != "queued_followup" {
		t.Fatalf("gate receipt = %q (err %v), want the gate payload verbatim", string(body), err)
	}
	if got.SessionName != "sess-a" {
		t.Fatalf("gate session = %q, want sess-a from the query selector", got.SessionName)
	}
	if got.Intent != "steer" {
		t.Fatalf("gate intent = %q, want steer", got.Intent)
	}
	if got.DeviceID != "dev-7" {
		t.Fatalf("gate device = %q, want dev-7 from %s (Source stamping rides it, tl2222)", got.DeviceID, deviceIDHeader)
	}
	if got.ProjectID != "global" || got.ProjectRoot != "Global" {
		t.Fatalf("gate project = %q/%q, want the virtual id/root pair", got.ProjectID, got.ProjectRoot)
	}
	if !strings.Contains(string(got.Body), "远程补一条 follow-up") {
		t.Fatalf("gate body = %q, want the raw request body re-exposed", string(got.Body))
	}
}

// TestVirtualInboxBodySelectorTL2264: the selector may ride the body
// ("session" field) instead of the query — same contract the real-project
// gate honors (TestGatewayInboxGateBodySessionSelector).
func TestVirtualInboxBodySelectorTL2264(t *testing.T) {
	g, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})

	var got InboxGateRequest
	g.SetInboxGate(func(req InboxGateRequest) (bool, int, string, []byte) {
		got = req
		return true, http.StatusAccepted, "application/json", []byte(`{}`)
	})

	resp, _ := authedRequestTL2244(t, http.MethodPost, ts.URL+"/p/global/inbox/items",
		`{"input":"x","session":"sess-b"}`)
	body := readAllTL2264(resp)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("virtual inbox (body selector) = %d (%s), want 202", resp.StatusCode, body)
	}
	if got.SessionName != "sess-b" {
		t.Fatalf("gate session = %q, want sess-b from the body", got.SessionName)
	}
}

// TestVirtualInboxResumedSessionTL2264 (V2): a selector-less POST targets the
// virtual foreground — the session bound by POST /resume (virtualCur) —
// mirroring the real serve's foreground-scoped inbox. The gate receives the
// bare session stem (the name form every gate consumer resolves).
func TestVirtualInboxResumedSessionTL2264(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sess-resumed.jsonl")
	if err := os.WriteFile(path, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	g, ts := newVirtualTestGatewayTL2244(t, VirtualSource{AllowedDir: dir})

	var got InboxGateRequest
	g.SetInboxGate(func(req InboxGateRequest) (bool, int, string, []byte) {
		got = req
		return true, http.StatusAccepted, "application/json", []byte(`{}`)
	})

	// Bind the virtual foreground first.
	resp, body := authedRequestTL2244(t, http.MethodPost, ts.URL+"/p/global/resume", `{"path":"`+filepath.ToSlash(path)+`"}`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("virtual resume = %d (%s), want 204", resp.StatusCode, body)
	}

	resp, body = authedRequestTL2244(t, http.MethodPost, ts.URL+"/p/global/inbox/items", `{"input":"no selector"}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("virtual inbox (no selector, resumed) = %d (%s), want 202", resp.StatusCode, body)
	}
	if got.SessionName != "sess-resumed" {
		t.Fatalf("gate session = %q, want sess-resumed (stem of the resumed path)", got.SessionName)
	}
}

// TestVirtualInboxNoSessionBoundTL2264 (V3): no selector and nothing resumed
// is a definite 400 in the coded family — the client is told to bind a
// session first, exactly the /history wording family, never a silent
// anything.
func TestVirtualInboxNoSessionBoundTL2264(t *testing.T) {
	g, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})

	g.SetInboxGate(func(req InboxGateRequest) (bool, int, string, []byte) {
		t.Fatal("gate must not be consulted when no session can be resolved")
		return false, 0, "", nil
	})

	resp, body := authedRequestTL2244(t, http.MethodPost, ts.URL+"/p/global/inbox/items", `{"input":"x"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("virtual inbox (no session resolvable) = %d (%s), want 400", resp.StatusCode, body)
	}
	assertCodedErrorTL2264(t, body, http.StatusBadRequest, "no_session_bound")
}

// TestVirtualInboxNotHeldTL2264 (V4): when the gate declines (no desktop tab
// holds the session) the virtual form answers an honest coded 409. A real
// project would forward to its serve's durable inbox; a virtual project has
// no serve — a fake 202 would promise a delivery nothing consumes (假绿).
func TestVirtualInboxNotHeldTL2264(t *testing.T) {
	g, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})
	g.SetInboxGate(func(req InboxGateRequest) (bool, int, string, []byte) {
		return false, 0, "", nil
	})

	resp, body := authedRequestTL2244(t, http.MethodPost, ts.URL+"/p/global/inbox/items?session=idle-sess", `{"input":"x"}`)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("virtual inbox (not desktop-held) = %d (%s), want 409", resp.StatusCode, body)
	}
	assertCodedErrorTL2264(t, body, http.StatusConflict, "session_not_held")
}

// TestVirtualInboxGateUnavailableTL2264: no gate installed (headless wiring)
// answers 501 inbox_unavailable in the coded family — the tl2244 convention
// of a definite per-endpoint absence instead of the generic route fallback.
func TestVirtualInboxGateUnavailableTL2264(t *testing.T) {
	_, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})

	resp, body := authedRequestTL2244(t, http.MethodPost, ts.URL+"/p/global/inbox/items?session=s", `{"input":"x"}`)
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("virtual inbox (no gate) = %d (%s), want 501", resp.StatusCode, body)
	}
	assertCodedErrorTL2264(t, body, http.StatusNotImplemented, "inbox_unavailable")
}

// TestVirtualUnknownRouteTL2264 (V6 对偶钉): the degrade-gracefully contract
// survives — an unknown route still answers 501, and the capability message
// now lists POST /inbox/items (requirement 3: the old text claimed inbox was
// unsupported, which the GC consumer quoted back as the bug report). The
// inbox route itself must NEVER land here again (V1 pins 202).
func TestVirtualUnknownRouteTL2264(t *testing.T) {
	_, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})

	resp, body := authedRequestTL2244(t, http.MethodPost, ts.URL+"/p/global/bogus", `{}`)
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("virtual unknown route = %d (%s), want 501", resp.StatusCode, body)
	}
	if !strings.Contains(body, "POST /inbox/items") {
		t.Fatalf("501 capability text = %s, want POST /inbox/items listed (old text denied inbox support)", body)
	}
}

// TestVirtualInboxMalformedBodyTL2264: a non-JSON body with a resolvable
// selector still consults the gate with the raw bytes — the gate owns body
// validation (missing_input 400), matching the real-project gate path where
// gateInbox forwards best-effort parsed selectors.
func TestVirtualInboxMalformedBodyTL2264(t *testing.T) {
	g, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})

	var consulted int
	g.SetInboxGate(func(req InboxGateRequest) (bool, int, string, []byte) {
		consulted++
		return true, http.StatusBadRequest, "application/json", []byte(`{"error":"missing input","code":"missing_input"}`)
	})

	resp, body := authedRequestTL2244(t, http.MethodPost, ts.URL+"/p/global/inbox/items?session=s", `not-json`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("virtual inbox (malformed body) = %d (%s), want the gate's 400", resp.StatusCode, body)
	}
	if consulted != 1 {
		t.Fatalf("gate consulted %d times, want exactly 1 (no double-gating)", consulted)
	}
}

// ---- helpers ----

func readAllTL2264(resp *http.Response) string {
	if resp == nil {
		return ""
	}
	buf := make([]byte, 64*1024)
	n, _ := resp.Body.Read(buf)
	resp.Body.Close()
	return string(buf[:n])
}

func assertCodedErrorTL2264(t *testing.T, body string, status int, code string) {
	t.Helper()
	var payload struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("status %d body %q is not the coded JSON family (err %v)", status, body, err)
	}
	if payload.Code != code {
		t.Fatalf("status %d body %q: code = %q, want %q", status, body, payload.Code, code)
	}
	if strings.TrimSpace(payload.Error) == "" {
		t.Fatalf("status %d body %q: empty error prose", status, body)
	}
}
