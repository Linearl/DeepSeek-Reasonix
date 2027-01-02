package planusage

// tl2656 — the family dispatch contracts: a registered family rides Bearer on
// its allow-listed endpoints only, unregistered families and off-list
// endpoints answer "unsupported" without I/O, the shared status mapping and
// Retry-After apply unchanged, the windows are graded by the same
// ok/partial/unknown semantics as GLM, and the alias prefix stays a static
// family label that never leaks the account behind it.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

var familyTestEndpoints = []string{"https://plan.example.com/v1/quota"}

func TestPlanUsageFamilyQueryPath(t *testing.T) {
	var auth, endpoint string
	var calls int
	pct := 42.0
	service := New("pair", Options{
		FamilyParsers: map[string]FamilyParser{"synfam": {
			Endpoints: familyTestEndpoints,
			Alias:     "synfam",
			Parse: func(raw []byte) ([]Window, string) {
				if string(raw) != "synthetic-wire" {
					t.Errorf("wire = %q", raw)
				}
				return []Window{{Kind: "five_hour", UsedPercent: &pct, Unknown: []string{"amounts"}}}, ""
			},
		}},
		Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			auth, endpoint = req.Header.Get("Authorization"), req.URL.String()
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("synthetic-wire"))}, nil
		}),
	}, nil)

	t.Run("bearer auth on the allow-listed endpoint, partial grade", func(t *testing.T) {
		res := service.query(context.Background(), Source{Identity: "i", Endpoint: familyTestEndpoints[0], Key: "synthetic-key", Family: "synfam"})
		if res.code != "" || res.status != "partial" || len(res.windows) != 1 || auth != "Bearer synthetic-key" || endpoint != familyTestEndpoints[0] {
			t.Fatalf("res %+v auth %q endpoint %q", res, auth, endpoint)
		}
	})

	t.Run("off-list endpoint and unregistered family never reach the network", func(t *testing.T) {
		calls = 0
		if res := service.query(context.Background(), Source{Endpoint: "https://other.example.com/v1/quota", Key: "k", Family: "synfam"}); res.code != "unsupported" || calls != 0 {
			t.Fatalf("off-list endpoint queried the network: %+v calls %d", res, calls)
		}
		if res := service.query(context.Background(), Source{Endpoint: familyTestEndpoints[0], Key: "k", Family: "ghost"}); res.code != "unsupported" || calls != 0 {
			t.Fatalf("unregistered family queried the network: %+v calls %d", res, calls)
		}
	})

	t.Run("shared status mapping and Retry-After", func(t *testing.T) {
		for _, tc := range []struct {
			wireBody   string
			wireStatus int
			code       string
			parserSees bool
		}{
			{"anything", http.StatusUnauthorized, "auth_failed", false},
			{"anything", http.StatusForbidden, "auth_failed", false},
			{"anything", http.StatusTooManyRequests, "rate_limited", false},
			{"anything", http.StatusGatewayTimeout, "timeout", false},
			{"anything", http.StatusBadGateway, "upstream_unavailable", false},
			{"{", http.StatusOK, "parse_error", true},
			{"business-error", http.StatusOK, "upstream_unavailable", true},
		} {
			parserSees := false
			service.parsers = map[string]FamilyParser{"synfam": {
				Endpoints: familyTestEndpoints, Alias: "synfam",
				Parse: func([]byte) ([]Window, string) {
					parserSees = true
					return nil, tc.code
				},
			}}
			service.transport = fakeTransport(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.wireStatus, Header: http.Header{"Retry-After": {"91"}}, Body: io.NopCloser(strings.NewReader(tc.wireBody))}, nil
			})
			res := service.query(context.Background(), Source{Endpoint: familyTestEndpoints[0], Key: "k", Family: "synfam"})
			// Retry-After rides the HTTP status failures only; a 2xx parse or
			// business failure carries none (same as the zhipu pair).
			if res.code != tc.code || tc.wireStatus != http.StatusOK && res.retryAfter != 91*time.Second || tc.wireStatus == http.StatusOK && res.retryAfter != 0 {
				t.Fatalf("status %d: res %+v, want code %s", tc.wireStatus, res, tc.code)
			}
			if parserSees != tc.parserSees {
				t.Fatalf("status %d: parser saw body = %t", tc.wireStatus, parserSees)
			}
		}
	})

	t.Run("dead transport maps to the shared network codes", func(t *testing.T) {
		service.parsers = map[string]FamilyParser{"synfam": {Endpoints: familyTestEndpoints, Alias: "synfam", Parse: func([]byte) ([]Window, string) {
			t.Fatal("parser ran on a transport failure")
			return nil, ""
		}}}
		service.transport = fakeTransport(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("synthetic refusal")
		})
		if res := service.query(context.Background(), Source{Endpoint: familyTestEndpoints[0], Key: "k", Family: "synfam"}); res.code != "upstream_unavailable" {
			t.Fatalf("res %+v", res)
		}
		service.transport = fakeTransport(func(*http.Request) (*http.Response, error) {
			return nil, context.DeadlineExceeded
		})
		if res := service.query(context.Background(), Source{Endpoint: familyTestEndpoints[0], Key: "k", Family: "synfam"}); res.code != "timeout" {
			t.Fatalf("res %+v", res)
		}
	})
}

func TestPlanUsageFamilyAliasPrefix(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	pct := 42.0
	service := New("pair", Options{FamilyParsers: map[string]FamilyParser{
		"synfam": {Endpoints: familyTestEndpoints, Alias: "Syn-Fam_02", Parse: func([]byte) ([]Window, string) {
			return []Window{{Kind: "five_hour", UsedPercent: &pct}}, ""
		}},
	}}, nil)
	service.now = func() time.Time { return now }
	service.fetch = func(context.Context, Source) result {
		return result{status: "partial", windows: []Window{{Kind: "five_hour", UsedPercent: &pct}}}
	}
	service.sources = func() ([]Source, error) {
		return []Source{
			{Identity: "PRIVATE-name\x00SECRET_ENV", Endpoint: familyTestEndpoints[0], Key: "sk-private-key", Family: "synfam"},
			{Identity: "PRIVATE-name\x00SECRET_ENV", Endpoint: CnEndpoint, Key: "sk-private-key"},
			{Identity: "ghost", Endpoint: familyTestEndpoints[0], Key: "k", Family: "unregistered"},
		}, nil
	}
	snapshot, err := service.read(context.Background(), false)
	if err != nil || len(snapshot.Accounts) != 3 {
		t.Fatalf("snapshot err %v accounts %d", err, len(snapshot.Accounts))
	}
	want := map[string]bool{"syn-fam-02-": false, "glm-": false, "plan-": false}
	for _, a := range snapshot.Accounts {
		var prefix string
		for p := range want {
			if strings.HasPrefix(a.Alias, p) {
				prefix = p
			}
		}
		if prefix == "" {
			t.Fatalf("alias %q carries no family prefix", a.Alias)
		}
		if want[prefix] {
			t.Fatalf("alias prefix %q duplicated across accounts", prefix)
		}
		want[prefix] = true
		for _, secret := range []string{"private", "secret", "sk-private-key", "ghost"} {
			if strings.Contains(a.Alias, secret) {
				t.Fatalf("alias %q leaks %q", a.Alias, secret)
			}
		}
	}
	for prefix := range want {
		if !want[prefix] {
			t.Fatalf("missing alias with prefix %q", prefix)
		}
	}
	if service.aliasPrefix("") != "glm" || service.aliasPrefix(zhipuFamily) != "glm" || service.aliasPrefix("unregistered") != "plan" || service.aliasPrefix("synfam") != "syn-fam-02" {
		t.Fatal("alias prefix mapping drifted")
	}
}
