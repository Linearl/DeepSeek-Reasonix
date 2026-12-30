package serve

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"reasonix/internal/control"
	"reasonix/internal/provider"
)

// tl2277: the HTTP upload precheck matches the image attachment gate
// (provider.MaxImageAttachmentBytes, 50 MiB) so an upload between the old
// 64 MiB precheck and the 50 MiB write gate can no longer land on disk only
// to be refused at assembly time. The error text carries the same stable
// "50 MB inline limit" classifier the desktop bridge does.
const maxUploadBytes = provider.MaxImageAttachmentBytes

// POST /attachments — upload an image and get back a reference path.
//
// Request body (JSON):
//
//	{"data": "<base64-encoded image>", "mime": "image/png"}
//
// Returns:
//
//	{"ref": ".reasonix/attachments/clipboard-<ts>-<seq>.png"}
//
// The caller then sends `POST /submit {"input": "@<ref> ..."}` to include
// the image in a message.  The agent's existing @ref parsing and multimodal
// pipeline handles the rest — no protocol changes needed.
func (s *Server) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	if s.ctl() == nil {
		http.Error(w, "no active session", http.StatusBadRequest)
		return
	}
	root := s.ctl().WorkspaceRoot()
	if root == "" {
		http.Error(w, "workspace root unknown", http.StatusBadRequest)
		return
	}

	var req struct {
		Data string `json:"data"` // base64-encoded image bytes
		Mime string `json:"mime"` // optional, e.g. "image/png"
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("bad request: %v", err), http.StatusBadRequest)
		return
	}
	if req.Data == "" {
		http.Error(w, "data field required (base64-encoded image)", http.StatusBadRequest)
		return
	}

	raw, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil {
		// Try URL-safe base64 as fallback.
		raw, err = base64.URLEncoding.DecodeString(req.Data)
		if err != nil {
			http.Error(w, "invalid base64 data", http.StatusBadRequest)
			return
		}
	}
	if len(raw) > maxUploadBytes {
		http.Error(w, fmt.Sprintf("file too large (max 50 MiB): %s", control.ErrImageAttachmentTooLarge), http.StatusRequestEntityTooLarge)
		return
	}

	// Normalize MIME: strip parameters like "; charset=..."
	mime := strings.TrimSpace(req.Mime)
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = strings.TrimSpace(mime[:i])
	}

	path, err := control.SaveImageBytesInRoot(root, mime, raw)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	writeJSON(w, map[string]string{"ref": path})
}

// GET /attachment?path=.reasonix/attachments/<file> streams one saved
// attachment from the active workspace. Reads stay inside the flat attachment
// directory and share the control package's regular-file, symlink, extension,
// and size checks with desktop reads.
func (s *Server) attachmentImage(w http.ResponseWriter, r *http.Request) {
	ctl := s.ctl()
	if ctl == nil {
		http.Error(w, "no active session", http.StatusBadRequest)
		return
	}
	root := ctl.WorkspaceRoot()
	if root == "" {
		http.Error(w, "workspace root unknown", http.StatusBadRequest)
		return
	}
	img, err := control.OpenAttachmentInRoot(root, r.URL.Query().Get("path"))
	if err != nil {
		status, code := http.StatusNotFound, "attachment_not_found"
		if errors.Is(err, control.ErrImageAttachmentTooLarge) {
			status, code = http.StatusRequestEntityTooLarge, "attachment_too_large"
		}
		writeJSONStatus(w, status, map[string]string{"error": err.Error(), "code": code})
		return
	}
	defer img.Close()
	data, err := io.ReadAll(io.LimitReader(img.File, provider.MaxImageAttachmentBytes+1))
	if err != nil {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]string{"error": err.Error(), "code": "attachment_read_failed"})
		return
	}
	if len(data) > provider.MaxImageAttachmentBytes {
		writeJSONStatus(w, http.StatusRequestEntityTooLarge, map[string]string{"error": control.ErrImageAttachmentTooLarge.Error(), "code": "attachment_too_large"})
		return
	}
	w.Header().Set("Content-Type", img.Mime)
	w.Header().Set("Content-Disposition", control.AttachmentContentDisposition(img.Name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, img.Name, img.ModTime, bytes.NewReader(data))
}

func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	b, err := json.Marshal(v)
	if err != nil {
		w.WriteHeader(status)
		return
	}
	w.WriteHeader(status)
	_, _ = w.Write(b)
}
