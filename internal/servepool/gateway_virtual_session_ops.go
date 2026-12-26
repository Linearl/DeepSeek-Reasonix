// tl2531: session-ops routes on the virtual scope. The Global-native session
// family (held by the desktop main process — no pooled serve to forward to)
// had 501 on attachments/todos and no model / tool-approval-mode /
// composer-profile / submit routes at all (用户 20261226 真机实测). The fix
// is the desktop-inline gate (the inbox-gate shape): consulted BEFORE the
// owning-project forward, forward stays the fallback. Error strings stay
// byte-stable (GC tl2529); the new {"code":…} fields are additive and let a
// client tell "no such route" from "no handler for this session".
package servepool

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
)

// VirtualSessionGateRequest is one intercepted virtual-scope session op.
type VirtualSessionGateRequest struct {
	SessionPath string
	// Op names the operation family: attachments, attachment, todos, model,
	// tool-approval-mode, composer-profile, submit.
	Op    string
	Query url.Values
	// Body is the buffered request body (nil for bodyless GETs); Query is
	// the raw query (the ?path= of GET /attachment, the ?session= selector).
	Body []byte
}

// VirtualSessionGateFunc returns handled=true when the gate answered the
// client itself; handled=false falls through to the owning-project forward.
type VirtualSessionGateFunc func(req VirtualSessionGateRequest) (handled bool, status int, contentType string, payload []byte, header http.Header)

// SetVirtualSessionGate installs the desktop-inline session-ops gate. Call
// before serving traffic.
func (g *Gateway) SetVirtualSessionGate(fn VirtualSessionGateFunc) {
	g.virtualSessionGate = fn
}

// Upload bodies ride the serve-side 50 MiB image ceiling (base64 ~4/3
// inflation, GC's 64 MiB precheck); writes are small.
const (
	virtualSessionUploadBodyLimit int64 = 96 << 20
	virtualSessionWriteBodyLimit  int64 = 1 << 20
)

// writeVirtualGateResponse forwards the gate's canned answer: explicit
// content type when given, the extra header block (Cache-Control on image
// read-back), 200 default for a zero status carrying a payload.
func writeVirtualGateResponse(w http.ResponseWriter, status int, contentType string, payload []byte, header http.Header) {
	if header != nil {
		for k, vs := range header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
	}
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if len(payload) > 0 {
		_, _ = w.Write(payload)
	}
}

// virtualSessionGateConsult consults the gate for one resolved session and
// writes the answer when handled.
func (g *Gateway) virtualSessionGateConsult(w http.ResponseWriter, path, op string, query url.Values, body []byte) bool {
	if g.virtualSessionGate == nil {
		return false
	}
	handled, status, contentType, payload, header := g.virtualSessionGate(VirtualSessionGateRequest{
		SessionPath: path,
		Op:          op,
		Query:       query,
		Body:        body,
	})
	if !handled {
		return false
	}
	writeVirtualGateResponse(w, status, contentType, payload, header)
	return true
}

// virtualSessionOp runs the shared ladder for one op: resolve (tl2474
// selector ladder, shared 400/409), consult the gate, fall back to the
// owning serve, then the definite coded 501.
func (g *Gateway) virtualSessionOp(w http.ResponseWriter, r *http.Request, id, op, tail string, src *VirtualSource) {
	bodyLimit := virtualSessionWriteBodyLimit
	if op == "attachments" || op == "attachment" {
		bodyLimit = virtualSessionUploadBodyLimit
	}
	var body []byte
	if r.Body != nil && bodyLimit > 0 {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit))
		_ = r.Body.Close()
		if err != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{
				"error": "read request body: " + err.Error(),
				"code":  "bad_request_body",
			})
			return
		}
		body = raw
	}
	path, ok, ambiguous := g.virtualSelectedSessionPath(r, id, src)
	if ambiguous {
		writeJSONStatus(w, http.StatusConflict, ambiguousSessionBody())
		return
	}
	if !ok {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{
			"error": "no session bound (POST /resume first)",
			"code":  "no_session_bound",
		})
		return
	}
	if g.virtualSessionGateConsult(w, path, op, r.URL.Query(), body) {
		return
	}
	projectID := g.virtualOwningProject(path)
	if projectID != "" {
		if body != nil {
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		g.forwardToServe(w, r, projectID, tail)
		return
	}
	writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
		"error": "bound session is not backed by a pooled project serve; " + virtualNoTargetTailTL2531(op) + " have no forward target",
		"code":  "no_forward_target",
	})
}

// virtualNoTargetTailTL2531 keeps the shipped no-forward-target error
// strings byte-stable (tl2529 consumes them verbatim); the new write ops
// extend the same sentence family with their own noun.
func virtualNoTargetTailTL2531(op string) string {
	switch op {
	case "attachments", "attachment":
		return "attachments"
	case "model":
		return "model switches"
	case "tool-approval-mode":
		return "approval-mode switches"
	case "composer-profile":
		return "composer-profile switches"
	case "submit":
		return "submit commands"
	default:
		return op
	}
}

// virtualSessionOpRoute reports whether method+tail is one of the tl2531
// session-op routes (attachments upload/read-back and the four writes). One
// predicate keeps handleVirtual's case count flat.
func virtualSessionOpRoute(method, tail string) bool {
	switch {
	case method == http.MethodPost && tail == "attachments",
		method == http.MethodGet && tail == "attachment",
		method == http.MethodPost && tail == "model",
		method == http.MethodPost && tail == "tool-approval-mode",
		method == http.MethodPost && tail == "composer-profile",
		method == http.MethodPost && tail == "submit":
		return true
	default:
		return false
	}
}

// serveVirtualTodosGated: the desktop gate first, then the landed tl2474
// precedence chain (hook → owning-serve forward) unchanged — including its
// pinned unbound 501 degrade, so this route only ADDS an answerer.
func (g *Gateway) serveVirtualTodosGated(w http.ResponseWriter, r *http.Request, id string, src *VirtualSource) {
	if g.virtualSessionGate != nil {
		if path, ok, ambiguous := g.virtualSelectedSessionPath(r, id, src); ok && !ambiguous {
			if g.virtualSessionGateConsult(w, path, "todos", r.URL.Query(), nil) {
				return
			}
		}
	}
	g.serveVirtualTodosRouted(w, r, id, src)
}
