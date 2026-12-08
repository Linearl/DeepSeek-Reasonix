package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"reasonix/desktop/internal/desktop/remote"
	"sync"
	"time"
)

type mediaTokenEntry struct {
	absPath       string
	identity      os.FileInfo
	memBody       []byte
	memBytes      int64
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
	mu        sync.Mutex
	byTok     map[string]*mediaTokenEntry
	order     []string
	memOrder  []string
	memUsed   int64
	memBudget int64
	maxN      int
	ttl       time.Duration
	memTTL    time.Duration
}

const (
	mediaTokenMax             = 256
	remoteMediaPoolMaxBytes   = 32 * 1024 * 1024 // 32 MiB hard LRU cap for in-memory remote media
	remoteMediaTokenTTL       = 5 * time.Minute
)

func newMediaTokenStore() *mediaTokenStore {
	return &mediaTokenStore{
		byTok:     map[string]*mediaTokenEntry{},
		maxN:      mediaTokenMax,
		ttl:       10 * time.Minute,
		memBudget: remoteMediaPoolMaxBytes,
		memTTL:    remoteMediaTokenTTL,
	}
}

func (s *mediaTokenStore) removeMemOrderLocked(tok string) {
	for i, t := range s.memOrder {
		if t == tok {
			s.memOrder = append(s.memOrder[:i], s.memOrder[i+1:]...)
			return
		}
	}
}

func (s *mediaTokenStore) evictTokenLocked(tok string) {
	if e, ok := s.byTok[tok]; ok {
		if e.memBytes > 0 {
			s.memUsed -= e.memBytes
			if s.memUsed < 0 {
				s.memUsed = 0
			}
			s.removeMemOrderLocked(tok)
		}
		delete(s.byTok, tok)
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
			s.evictTokenLocked(tok)
			s.order = s.order[1:]
			continue
		}
		break
	}
	for len(s.order) > s.maxN {
		oldest := s.order[0]
		s.evictTokenLocked(oldest)
		s.order = s.order[1:]
	}
	for s.memBudget > 0 && s.memUsed > s.memBudget && len(s.memOrder) > 0 {
		oldest := s.memOrder[0]
		s.evictTokenLocked(oldest)
	}
}

// createMemory stores a bounded in-memory snapshot (used by remote SFTP media
// previews) under the 32 MiB LRU pool budget and 5-minute TTL.
func (s *mediaTokenStore) createMemory(body []byte, filename, mime, kind string, modTime time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()

	tok := make([]byte, 16)
	if _, err := rand.Read(tok); err != nil {
		panic("crypto/rand.Read failed: " + err.Error())
	}
	token := hex.EncodeToString(tok)
	now := time.Now()
	ttl := s.memTTL
	if ttl <= 0 {
		ttl = remoteMediaTokenTTL
	}
	buf := make([]byte, len(body))
	copy(buf, body)
	sz := int64(len(buf))
	s.byTok[token] = &mediaTokenEntry{
		memBody:   buf,
		memBytes:  sz,
		filename:  filename,
		mime:      mime,
		kind:      kind,
		size:      sz,
		modTime:   modTime,
		createdAt: now,
		expiresAt: now.Add(ttl),
	}
	s.order = append(s.order, token)
	s.memOrder = append(s.memOrder, token)
	s.memUsed += sz

	for len(s.order) > s.maxN {
		oldest := s.order[0]
		s.evictTokenLocked(oldest)
		s.order = s.order[1:]
	}
	for s.memBudget > 0 && s.memUsed > s.memBudget && len(s.memOrder) > 0 {
		oldest := s.memOrder[0]
		s.evictTokenLocked(oldest)
	}
	return token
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
		s.evictTokenLocked(token)
		return nil
	}
	if e.memBytes > 0 {
		s.removeMemOrderLocked(token)
		s.memOrder = append(s.memOrder, token)
	}
	return e
}




