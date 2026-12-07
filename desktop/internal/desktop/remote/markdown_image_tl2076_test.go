package desktopremote

// tl2076 break-red pair for CodeQL #355 (go/request-forgery at
// markdown_image.go:249, client.Do(req)). The pins:
//   - non-public / non-http(s) targets must be rejected at the entry
//     validation (ValidateRemoteMarkdownImageURL) with 400 and must never
//     reach the fetch layer;
//   - a redirect from a public target to a private one must be rejected by
//     the per-hop CheckRedirect re-validation (fetch fails, private hop
//     never dialed);
//   - a legitimate public target must still be served (control — proves the
//     rejections above come from host validation, not a broken handler).
//
// Red evidence (recorded during development): with the entry
// ValidateRemoteMarkdownImageURL call stripped, the private-URL case reaches
// the injected transport (fetched=1) and the response is 200 — both
// assertions of the rejection test fail.

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"reasonix/internal/netclient"
)

func tl2076RecordingFactory(fetched *atomic.Int64) remoteMarkdownImageClientFactory {
	return func(netclient.ProxySpec) (*http.Client, error) {
		return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			fetched.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(bytes.NewReader(markdownImageTestPNG)),
				Request:    req,
			}, nil
		})}, nil
	}
}

func TestTl2076RemoteImageRejectsNonPublicURLs(t *testing.T) {
	var fetched atomic.Int64
	factory := tl2076RecordingFactory(&fetched)
	cases := map[string]string{
		"loopback-ip":     "http://127.0.0.1:9/x.png",
		"localhost":       "http://localhost/x.png",
		"private-range":   "http://10.0.0.5/x.png",
		"metadata-ip":     "http://169.254.169.254/latest/meta-data",
		"non-http-scheme": "file:///C:/Windows/win.ini",
	}
	for name, raw := range cases {
		req := httptest.NewRequest(http.MethodGet, RemoteMarkdownImagePath+"?url="+url.QueryEscape(raw), nil)
		rec := httptest.NewRecorder()
		serveRemoteMarkdownImage(rec, req, netclient.ProxySpec{}, factory)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 — a non-public/non-http(s) URL must be rejected at entry validation (body: %s)", name, rec.Code, rec.Body.String())
		}
	}
	if fetched.Load() != 0 {
		t.Fatalf("rejected URLs reached the fetch layer %d times — entry validation regressed", fetched.Load())
	}
}

func TestTl2076RemoteImageRedirectToPrivateIsBlocked(t *testing.T) {
	var fetched atomic.Int64
	hop := 0
	factory := func(netclient.ProxySpec) (*http.Client, error) {
		return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			hop++
			if hop == 1 {
				header := make(http.Header)
				header.Set("Location", "http://127.0.0.1:9/evil.png")
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     header,
					Body:       io.NopCloser(bytes.NewReader(nil)),
					Request:    req,
				}, nil
			}
			fetched.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(bytes.NewReader(markdownImageTestPNG)),
				Request:    req,
			}, nil
		})}, nil
	}
	req := httptest.NewRequest(http.MethodGet, RemoteMarkdownImagePath+"?url="+url.QueryEscape("https://images.example.com/redirect.png"), nil)
	rec := httptest.NewRecorder()
	serveRemoteMarkdownImage(rec, req, netclient.ProxySpec{}, factory)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 — the per-hop CheckRedirect re-validation must refuse the private redirect target (body: %s)", rec.Code, rec.Body.String())
	}
	if fetched.Load() != 0 {
		t.Fatalf("the private redirect target was dialed — CheckRedirect re-validation regressed")
	}
}

func TestTl2076RemoteImageStillServesPublicURL(t *testing.T) {
	var fetched atomic.Int64
	factory := tl2076RecordingFactory(&fetched)
	req := httptest.NewRequest(http.MethodGet, RemoteMarkdownImagePath+"?url="+url.QueryEscape("https://images.example.com/pixel.png"), nil)
	rec := httptest.NewRecorder()
	serveRemoteMarkdownImage(rec, req, netclient.ProxySpec{}, factory)
	if rec.Code != http.StatusOK {
		t.Fatalf("control case broke: status = %d, want 200 for a legitimate public image URL (body: %s)", rec.Code, rec.Body.String())
	}
	if fetched.Load() != 1 {
		t.Fatalf("control case broke: fetch count = %d, want exactly 1", fetched.Load())
	}
}

// TestTl2076ValidatedRemoteImageURLShape pins the output contract of
// ValidateRemoteMarkdownImageURL that the tl2076 shape assertion restates:
// every accepted URL renders with a lowered http/https scheme and a
// non-empty host ("scheme://<host>..."), so the regexp assertion must never
// reject a URL the validator already accepted.
func TestTl2076ValidatedRemoteImageURLShape(t *testing.T) {
	for name, raw := range map[string]string{
		"upper-scheme":  "HTTPS://Example.COM/a.png",
		"ip-host":       "http://93.184.216.34/pixel.png",
		"fragment-drop": "https://example.com/a.png#page2",
		"bare-host":     "https://example.com",
	} {
		out, err := ValidateRemoteMarkdownImageURL(raw)
		if err != nil {
			t.Fatalf("%s: control URL %q rejected: %v", name, raw, err)
		}
		if !strings.HasPrefix(out, "https://") && !strings.HasPrefix(out, "http://") {
			t.Fatalf("%s: validated output %q does not start with a lowered http(s) scheme", name, out)
		}
		if strings.HasPrefix(strings.TrimPrefix(strings.TrimPrefix(out, "https://"), "http://"), "/") {
			t.Fatalf("%s: validated output %q has an empty host", name, out)
		}
	}
}
