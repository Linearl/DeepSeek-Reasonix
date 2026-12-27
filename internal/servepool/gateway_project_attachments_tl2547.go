package servepool

import (
	"bytes"
	"net/http"
	"time"
)

// ProjectAttachmentResponse is the bounded result of reading one attachment
// through the desktop's shared control-layer path validator.
type ProjectAttachmentResponse struct {
	Status      int
	Code        string
	Error       string
	ContentType string
	Disposition string
	Name        string
	ModTime     time.Time
	Body        []byte
}

// ProjectAttachmentFunc reads a single flat attachment under a registered
// project's workspace root. Implementations own filesystem validation.
type ProjectAttachmentFunc func(workspaceRoot, relPath string) ProjectAttachmentResponse

// SetProjectAttachment installs the stopped-project attachment reader. Call
// before serving requests.
func (g *Gateway) SetProjectAttachment(fn ProjectAttachmentFunc) {
	g.projectAttachment = fn
}

// serveStoppedProjectAttachment answers GET /p/<id>/attachment directly from
// the registered project while its serve is not running. Running projects
// retain the serve as the authority and are forwarded.
func (g *Gateway) serveStoppedProjectAttachment(w http.ResponseWriter, r *http.Request, id string) bool {
	root := g.mgr.Root(id)
	if root == "" || g.mgr.Port(id) > 0 || g.projectAttachment == nil {
		return false
	}
	result := g.projectAttachment(root, r.URL.Query().Get("path"))
	if result.Status != http.StatusOK {
		writeJSONStatus(w, result.Status, map[string]string{"error": result.Error, "code": result.Code})
		return true
	}
	w.Header().Set("Content-Type", result.ContentType)
	w.Header().Set("Content-Disposition", result.Disposition)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, result.Name, result.ModTime, bytes.NewReader(result.Body))
	return true
}
