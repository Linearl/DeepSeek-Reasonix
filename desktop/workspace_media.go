package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"reasonix/desktop/internal/desktop/remote"
	"strings"
	"sync"
	"time"
)

type mediaTokenEntry struct {
	absPath       string
	identity      os.FileInfo
	filename      string
	mime          string
	kind          string
	size          int64
	modTime       time.Time
	markdownImage bool
	createdAt     time.Time
	expiresAt     time.Time
}

type mediaTokenStore struct {
	mu    sync.Mutex
	byTok map[string]*mediaTokenEntry
	order []string
	maxN  int
	ttl   time.Duration
}

const mediaTokenMax = 256

func newMediaTokenStore() *mediaTokenStore {
	return &mediaTokenStore{
		byTok: map[string]*mediaTokenEntry{},
		maxN:  mediaTokenMax,
		ttl:   10 * time.Minute,
	}
}

func (s *mediaTokenStore) cleanupLocked() {
	now := time.Now()
	for len(s.order) > 0 {
		tok := s.order[0]
		e := s.byTok[tok]
		if e == nil {
			s.order = s.order[1:]
			continue
		}
		if !now.Before(e.expiresAt) {
			delete(s.byTok, tok)
			s.order = s.order[1:]
			continue
		}
		break
	}
	for len(s.order) > s.maxN {
		oldest := s.order[0]
		delete(s.byTok, oldest)
		s.order = s.order[1:]
	}
}

func (s *mediaTokenStore) create(absPath, filename, mime, kind string, size int64, modTime time.Time) string {
	return s.createWithPolicy(absPath, filename, mime, kind, size, modTime, false, nil)
}

func (s *mediaTokenStore) createMarkdownImage(absPath, filename, mime string, identity os.FileInfo) string {
	return s.createWithPolicy(absPath, filename, mime, "image", identity.Size(), identity.ModTime(), true, identity)
}

func (s *mediaTokenStore) createWithPolicy(absPath, filename, mime, kind string, size int64, modTime time.Time, markdownImage bool, identity os.FileInfo) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()

	tok := make([]byte, 16)
	if _, err := rand.Read(tok); err != nil {
		panic("crypto/rand.Read failed: " + err.Error())
	}
	token := hex.EncodeToString(tok)
	now := time.Now()
	if identity == nil {
		identity, _ = os.Stat(absPath)
	}
	s.byTok[token] = &mediaTokenEntry{
		absPath: absPath, identity: identity, filename: filename, mime: mime, kind: kind,
		size: size, modTime: modTime, markdownImage: markdownImage, createdAt: now, expiresAt: now.Add(s.ttl),
	}
	s.order = append(s.order, token)

	for len(s.order) > s.maxN {
		oldest := s.order[0]
		delete(s.byTok, oldest)
		s.order = s.order[1:]
	}
	return token
}

func readValidatedMarkdownImageSnapshot(f *os.File, mimeType string, size int64) ([]byte, error) {
	if size <= 0 {
		return nil, errors.New("empty markdown image")
	}
	if size > desktopremote.RemoteMarkdownImageMaxBytes {
		return nil, desktopremote.ErrMarkdownImageTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(f, desktopremote.RemoteMarkdownImageMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > desktopremote.RemoteMarkdownImageMaxBytes {
		return nil, desktopremote.ErrMarkdownImageTooLarge
	}
	snapshot, detected := safeRemoteMarkdownImage(body)
	if detected == "" || detected != mimeType {
		return nil, errors.New("markdown image MIME does not match the authorized file")
	}
	if err := desktopremote.ValidateMarkdownImageBytes(snapshot, detected); err != nil {
		return nil, err
	}
	return snapshot, nil
}

func (s *mediaTokenStore) get(token string) *mediaTokenEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.byTok[token]
	if e == nil {
		return nil
	}
	if time.Now().After(e.expiresAt) {
		delete(s.byTok, token)
		return nil
	}
	return e
}

func (a *App) ensureMediaTokenStore() *mediaTokenStore {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mediaTokens == nil {
		a.mediaTokens = newMediaTokenStore()
	}
	return a.mediaTokens
}

// workspaceMediaMiddleware serves only files whose identity still matches the
// regular file authorized when the short-lived token was minted.
func (a *App) workspaceMediaMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			const prefix = "/__reasonix_workspace_media/"
			if !strings.HasPrefix(r.URL.Path, prefix) {
				next.ServeHTTP(w, r)
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}

			parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, prefix), "/", 2)
			if len(parts) == 0 || parts[0] == "" {
				http.NotFound(w, r)
				return
			}
			entry := a.ensureMediaTokenStore().get(parts[0])
			if entry == nil {
				http.NotFound(w, r)
				return
			}

			f, err := os.Open(entry.absPath)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer f.Close()
			opened, err := f.Stat()
			if err != nil || entry.identity == nil || !opened.Mode().IsRegular() || !os.SameFile(entry.identity, opened) {
				http.NotFound(w, r)
				return
			}
			content := io.ReadSeeker(f)
			if entry.markdownImage {
				snapshot, snapshotErr := readValidatedMarkdownImageSnapshot(f, entry.mime, opened.Size())
				if snapshotErr != nil {
					if errors.Is(snapshotErr, desktopremote.ErrMarkdownImageTooLarge) {
						http.Error(w, "markdown image exceeds the decode budget", http.StatusRequestEntityTooLarge)
					} else {
						http.Error(w, "markdown image is invalid", http.StatusUnsupportedMediaType)
					}
					return
				}
				content = bytes.NewReader(snapshot)
			}

			w.Header().Set("Content-Type", entry.mime)
			w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": entry.filename}))
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "private, max-age=600")
			if entry.kind == "image" {
				w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
				w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
				w.Header().Set("Referrer-Policy", "no-referrer")
			}
			// HTML previews (tl 1110) ride the same token route but must never
			// carry a script-executing response: the route is same-origin with
			// the app shell, so a served <script> could reach the parent window.
			// Defense in depth behind the iframe sandbox attribute: the sandbox
			// directive forces the document into an opaque origin regardless of
			// what the embedding iframe declares, so a bug widening the iframe
			// sandbox still cannot hand the page a same-origin handle on the
			// app. Inline style/image allowances keep static HTML rendering.
			if entry.kind == "html" {
				w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox")
				w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
				w.Header().Set("Referrer-Policy", "no-referrer")
			}
			http.ServeContent(w, r, entry.filename, entry.modTime, content)
		})
	}
}
