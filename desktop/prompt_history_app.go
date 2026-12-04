package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/silenttrace"
	"sort"
	"strconv"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// PromptHistoryEntry is one user prompt extracted from a session JSONL file.
// The frontend uses these for ↑/↓ prompt-history navigation.
type PromptHistoryEntry struct {
	Text        string `json:"text"`
	At          int64  `json:"at"` // unix ms
	SessionPath string `json:"sessionPath"`
	Turn        int    `json:"turn"`
	// atApprox marks entries whose time fell back to a coarse file/meta clock
	// because the persisted row carries no per-message timestamp (tl1642).
	// Unexported: it shapes the panel's newest-first order (an approximate
	// time must never outrank a real one) but stays off the wire contract.
	atApprox bool
}

// PromptHistoryResult is returned as one Wails value. It carries one loaded tape
// segment plus the cursor needed to keep walking toward older prompts.
type PromptHistoryResult struct {
	Entries     []PromptHistoryEntry `json:"entries"`
	Nonce       string               `json:"nonce"`
	OlderCursor string               `json:"olderCursor,omitempty"`
	HasOlder    bool                 `json:"hasOlder"`
}

// invalidatePromptHistoryCache resets the lazy prompt-history tape so the next
// ScanPromptHistory call rebuilds session order and reloads sessions on demand.
// Called from every session-mutating path: NewSession, ClearSession,
// DeleteSession, RestoreSession, PurgeTrashedSession, RenameSession.
func (a *App) invalidatePromptHistoryCache() {
	a.promptHistoryMu.Lock()
	a.promptHistoryTape = nil
	a.promptHistoryMu.Unlock()
}

const (
	promptHistoryPageLimit    = 50
	promptHistoryMaxPageLimit = 200
)

type promptHistoryRequest struct {
	Nonce  string `json:"nonce,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	legacy bool
}

type promptHistoryCursor struct {
	Nonce   string `json:"n"`
	Session int    `json:"s"`
	Offset  int    `json:"o"`
	// Anchor of the last entry the previous page returned (tl 1150). Appends
	// land above the cursor (entries are newest-first), so a rescan shifts
	// offsets; the anchor is stable across rescans and re-derives the offset.
	// Zero values mean "no anchor" (legacy cursor) — raw offset semantics.
	AnchorAt   int64 `json:"aa,omitempty"`
	AnchorTurn int   `json:"au,omitempty"`
}

type promptHistoryTape struct {
	nonce       string
	dir         string
	currentPath string
	displays    sessionDisplayMap
	sessions    []promptHistorySessionFile
	loaded      map[string]*promptHistoryLoadedFile
}

// promptHistoryFileStamp snapshots the growth-signal file of a session at scan
// time (promptHistoryStamp). Comparing stamps lets the tape notice appends.
type promptHistoryFileStamp struct {
	path    string
	size    int64
	modTime time.Time
	missing bool
}

// promptHistoryLoadedFile pairs the scanned entries with the file stamp they
// were read from, so a cached session can be revalidated cheaply.
type promptHistoryLoadedFile struct {
	entries []PromptHistoryEntry
	stamp   promptHistoryFileStamp
}

// promptHistoryStamp stats the file whose growth signals new user turns for a
// session: the event log when it exists and is non-empty (the append-only
// transcript the kernel writes between checkpoints), else the .jsonl checkpoint
// itself. It mirrors collectEventLogUserPrompts' data-source choice so the
// cache revalidation and the scan always look at the same bytes — the same
// recency rule as agent.SessionContentModTime, kept here with the size so a
// same-timestamp append is still detected (tl 1150).
func promptHistoryStamp(path string) promptHistoryFileStamp {
	target := path
	if logPath := store.SessionEventLog(path); logPath != "" {
		if info, err := os.Stat(logPath); err == nil && !info.IsDir() && info.Size() > 0 {
			target = logPath
		}
	}
	stamp := promptHistoryFileStamp{path: target}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		stamp.missing = true
		return stamp
	}
	stamp.size = info.Size()
	stamp.modTime = info.ModTime()
	return stamp
}

// ScanPromptHistory returns the next prompt-history tape segment. The request is
// a JSON string so the Wails binding stays one-argument while the protocol can
// carry a cursor and page limit. Older clients may still pass a bare nonce; that
// path keeps the old cache-hit behavior.
func (a *App) ScanPromptHistory(rawRequest string) (PromptHistoryResult, error) {
	req := parsePromptHistoryRequest(rawRequest)
	dir := a.activeSessionDir()
	sessionPath := a.activeSessionPath(dir)

	a.promptHistoryMu.Lock()
	tape, err := a.promptHistoryTapeForLocked(dir, sessionPath)
	if err != nil {
		a.promptHistoryMu.Unlock()
		return PromptHistoryResult{}, err
	}
	if req.legacy && req.Nonce != "" && req.Nonce == tape.nonce {
		a.promptHistoryMu.Unlock()
		return PromptHistoryResult{Entries: nil, Nonce: req.Nonce}, nil
	}
	result := tape.readOlder(req.Cursor, promptHistoryLimit(req.Limit))
	a.promptHistoryMu.Unlock()
	return result, nil
}

func parsePromptHistoryRequest(raw string) promptHistoryRequest {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return promptHistoryRequest{}
	}
	if strings.HasPrefix(raw, "{") {
		var req promptHistoryRequest
		if err := json.Unmarshal([]byte(raw), &req); err == nil {
			return req
		}
	}
	return promptHistoryRequest{Nonce: raw, legacy: true}
}

func promptHistoryLimit(limit int) int {
	if limit <= 0 {
		return promptHistoryPageLimit
	}
	if limit > promptHistoryMaxPageLimit {
		return promptHistoryMaxPageLimit
	}
	return limit
}

func (a *App) promptHistoryTapeForLocked(dir, sessionPath string) (*promptHistoryTape, error) {
	currentPath := ""
	if path, _, err := validateSessionPath(dir, sessionPath); err == nil {
		currentPath = path
	}
	if a.promptHistoryTape != nil && a.promptHistoryTape.dir == dir && a.promptHistoryTape.currentPath == currentPath {
		return a.promptHistoryTape, nil
	}
	tape, err := newPromptHistoryTape(dir, currentPath)
	if err != nil {
		return nil, err
	}
	a.promptHistoryTape = tape
	return tape, nil
}

func (a *App) scanPromptHistoryFromDir(dir string) ([]PromptHistoryEntry, error) {
	tape, err := newPromptHistoryTape(dir, "")
	if err != nil {
		return nil, err
	}
	return tape.readAll(), nil
}

func newPromptHistoryTape(dir, currentPath string) (*promptHistoryTape, error) {
	tape := &promptHistoryTape{
		nonce:       rand.Text(),
		dir:         dir,
		currentPath: currentPath,
		displays:    loadSessionDisplays(dir),
		loaded:      map[string]*promptHistoryLoadedFile{},
	}
	sessions, err := promptHistorySessionFiles(dir)
	if err != nil {
		return nil, err
	}
	if currentPath != "" {
		currentPath = filepath.Clean(currentPath)
		currentSession := promptHistorySessionFile{}
		currentIndex := -1
		for i, session := range sessions {
			if filepath.Clean(session.path) == currentPath {
				currentSession = session
				currentIndex = i
				break
			}
		}
		if currentIndex >= 0 {
			sessions = append([]promptHistorySessionFile{currentSession}, append(sessions[:currentIndex], sessions[currentIndex+1:]...)...)
		} else if info, err := os.Stat(currentPath); err == nil && !info.IsDir() {
			sessions = append([]promptHistorySessionFile{{
				path: currentPath,
			}}, sessions...)
		}
	}
	tape.sessions = sessions
	return tape, nil
}

func (t *promptHistoryTape) readOlder(cursor string, limit int) PromptHistoryResult {
	c := promptHistoryCursor{Nonce: t.nonce}
	if decoded, ok := decodePromptHistoryCursor(cursor); ok && decoded.Nonce == t.nonce {
		c = decoded
	}
	if c.Session < 0 {
		c.Session = 0
	}
	if c.Offset < 0 {
		c.Offset = 0
	}
	// tl 1150: a rescan (the cache above revalidates against the file) can
	// shift offsets when newer turns were appended into the newest session. If
	// the cursor anchors there, re-derive the offset from the anchor entry so
	// pagination neither duplicates nor skips what earlier pages returned.
	if c.Session == 0 && (c.AnchorAt != 0 || c.AnchorTurn != 0) {
		if entries, err := t.entriesForSession(0); err == nil {
			c.Offset = promptHistoryOffsetAfterAnchor(entries, c.AnchorAt, c.AnchorTurn, c.Offset)
		}
	}

	out := make([]PromptHistoryEntry, 0, limit)
	sessionIndex := c.Session
	offset := c.Offset
	for sessionIndex < len(t.sessions) && len(out) < limit {
		entries, err := t.entriesForSession(sessionIndex)
		if err != nil || offset >= len(entries) {
			sessionIndex++
			offset = 0
			continue
		}

		end := min(len(entries), offset+limit-len(out))
		out = append(out, entries[offset:end]...)
		offset = end
		if offset >= len(entries) && len(out) < limit {
			sessionIndex++
			offset = 0
		}
	}

	if sessionIndex < len(t.sessions) {
		if cached, ok := t.loaded[t.sessions[sessionIndex].path]; ok && offset >= len(cached.entries) {
			sessionIndex++
			offset = 0
		}
	}
	hasOlder := sessionIndex < len(t.sessions)
	olderCursor := ""
	if hasOlder {
		var anchorAt int64
		var anchorTurn int
		if len(out) > 0 {
			anchorAt = out[len(out)-1].At
			anchorTurn = out[len(out)-1].Turn
		}
		olderCursor = encodePromptHistoryCursor(promptHistoryCursor{
			Nonce: t.nonce, Session: sessionIndex, Offset: offset,
			AnchorAt: anchorAt, AnchorTurn: anchorTurn,
		})
	}
	return PromptHistoryResult{Entries: out, Nonce: t.nonce, OlderCursor: olderCursor, HasOlder: hasOlder}
}

// promptHistoryOffsetAfterAnchor re-derives a page offset from the last entry
// the previous page returned. Entries are sorted newest-first, so the first
// entry strictly older than the anchor is where the next page continues; the
// anchor itself (same At and Turn) was already returned. A missing anchor
// (entry no longer present, e.g. after a compaction) falls back to the raw
// offset.
func promptHistoryOffsetAfterAnchor(entries []PromptHistoryEntry, anchorAt int64, anchorTurn, fallback int) int {
	for i, entry := range entries {
		if entry.At > anchorAt {
			continue
		}
		if entry.At == anchorAt {
			if entry.Turn > anchorTurn {
				continue
			}
			if entry.Turn == anchorTurn {
				return i + 1
			}
		}
		return i
	}
	return fallback
}

func (t *promptHistoryTape) readAll() []PromptHistoryEntry {
	out := []PromptHistoryEntry{}
	cursor := ""
	for {
		page := t.readOlder(cursor, promptHistoryMaxPageLimit)
		out = append(out, page.Entries...)
		if !page.HasOlder || page.OlderCursor == "" {
			return out
		}
		cursor = page.OlderCursor
	}
}

func (t *promptHistoryTape) entriesForSession(index int) ([]PromptHistoryEntry, error) {
	if index < 0 || index >= len(t.sessions) {
		return nil, nil
	}
	path := t.sessions[index].path
	if cached, ok := t.loaded[path]; ok {
		if cached.stamp == promptHistoryStamp(path) {
			return cached.entries, nil
		}
		// The backing file grew (new user turns appended after the tape cached
		// this session) or reappeared: rescan so the panel stays in step with
		// the transcript. Both surfaces read the same session files — the tape
		// must not serve a snapshot the transcript has already moved past
		// (tl 1150).
	}
	info, err := os.Stat(path)
	stamp := promptHistoryStamp(path)
	t.loaded[path] = &promptHistoryLoadedFile{stamp: stamp}
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	entries, err := scanPromptHistoryFile(path, info, sessionDisplayResolverFromMap(t.displays, path))
	if err != nil {
		return nil, err
	}
	t.loaded[path] = &promptHistoryLoadedFile{entries: entries, stamp: stamp}
	return entries, nil
}

func encodePromptHistoryCursor(cursor promptHistoryCursor) string {
	b, err := json.Marshal(cursor)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodePromptHistoryCursor(value string) (promptHistoryCursor, bool) {
	if strings.TrimSpace(value) == "" {
		return promptHistoryCursor{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return promptHistoryCursor{}, false
	}
	var cursor promptHistoryCursor
	if err := json.Unmarshal(b, &cursor); err != nil {
		return promptHistoryCursor{}, false
	}
	return cursor, true
}

func scanPromptHistoryFile(path string, info os.FileInfo, resolveUserContent func(string) string) ([]PromptHistoryEntry, error) {
	entries, err := collectPromptHistoryEntries(path, info, resolveUserContent)
	if err != nil {
		return nil, err
	}
	sortPromptHistoryNewestFirst(entries)
	return entries, nil
}

type promptHistorySessionFile struct {
	path string
}

func promptHistorySessionFiles(dir string) ([]promptHistorySessionFile, error) {
	infos, err := agent.ListSessionOrder(dir)
	if err != nil {
		return nil, err
	}
	sessions := make([]promptHistorySessionFile, 0, len(infos))
	for _, info := range infos {
		sessions = append(sessions, promptHistorySessionFile{path: info.Path})
	}
	return sessions, nil
}

// promptHistoryEntryNewer orders the panel newest-first. tl1642: a row whose
// time fell back to a coarse file/meta clock (atApprox) is an approximation,
// not a fact — its fallback value is the last rewrite moment and advances with
// every save, so letting it compete on clock value alone pinned a rewritten
// session's legacy batch above genuinely newer prompts (the "最后一条用户消
// 息缺席面板" report: the newest real entry sorted below a 14:44-repair batch
// whose fallback clock outranked every real timestamp). Real-timestamped
// entries therefore always outrank approximate ones; clocks decide only
// within a bucket.
func promptHistoryEntryNewer(a, b PromptHistoryEntry) bool {
	if a.atApprox != b.atApprox {
		return b.atApprox
	}
	if a.At != b.At {
		return a.At > b.At
	}
	if a.SessionPath != b.SessionPath {
		return a.SessionPath > b.SessionPath
	}
	return a.Turn > b.Turn
}

func sortPromptHistoryNewestFirst(entries []PromptHistoryEntry) {
	sort.Slice(entries, func(i, j int) bool {
		return promptHistoryEntryNewer(entries[i], entries[j])
	})
}

func collectPromptHistoryEntries(path string, info os.FileInfo, resolveUserContent func(string) string) ([]PromptHistoryEntry, error) {
	var out []PromptHistoryEntry
	emit := func(entry PromptHistoryEntry) {
		out = append(out, entry)
	}
	// Sessions with an event log must replay it: the .jsonl checkpoint stops
	// gaining turns between checkpoints, so scanning it directly would freeze
	// ↑-recall at each session's last checkpoint.
	if handled, err := collectEventLogUserPrompts(path, info, resolveUserContent, emit); handled {
		return out, err
	}
	err := collectJSONLUserPrompts(path, info, resolveUserContent, emit)
	return out, err
}

func collectEventLogUserPrompts(path string, info os.FileInfo, resolveUserContent func(string) string, emit func(PromptHistoryEntry)) (bool, error) {
	logPath := store.SessionEventLog(path)
	if logPath == "" {
		return false, nil
	}
	if logInfo, err := os.Stat(logPath); err != nil || logInfo.IsDir() || logInfo.Size() == 0 {
		return false, nil
	}
	tr := silenttrace.BeginSilentLoader("prompt_history_event_log", path)
	users, err := agent.LoadSessionUserMessages(path)
	if err != nil {
		tr.Finish(err, -1)
		return true, err
	}
	tr.Finish(nil, len(users))
	fallbackAt := promptHistoryFallbackMillis(path, info)
	turn := 0
	for _, user := range users {
		if !promptHistoryIncludesUserInput(user.Message) {
			continue
		}
		text := sessionUserPromptText(user.Message, resolveUserContent)
		if text == "" {
			continue
		}
		at := fallbackAt
		atApprox := true
		if !user.At.IsZero() {
			at = user.At.UnixMilli()
			atApprox = false
		}
		emit(PromptHistoryEntry{
			Text:        text,
			At:          at,
			SessionPath: path,
			Turn:        turn,
			atApprox:    atApprox,
		})
		turn++
	}
	return true, nil
}

func collectJSONLUserPrompts(path string, info os.FileInfo, resolveUserContent func(string) string, emit func(PromptHistoryEntry)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	fallbackAt := promptHistoryFallbackMillis(path, info)

	dec := json.NewDecoder(f)
	turn := 0
	for {
		var rec previewEventRecord
		if err := dec.Decode(&rec); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil // partial results are better than none
		}
		// Format compatibility:
		// 1) Legacy event format: {"kind":"user.message","text":"..."}
		// 2) Early event format:   {"type":"user.message","text":"..."}
		// 3) Current provider.Message format: {"role":"user","content":"..."}
		var message provider.Message
		kindOrType := strings.TrimSpace(rec.Kind)
		if kindOrType == "" {
			kindOrType = strings.TrimSpace(rec.Type)
		}
		if kindOrType == "user.message" {
			message = provider.Message{Role: provider.RoleUser, Content: strings.TrimSpace(rec.Text)}
		} else if strings.TrimSpace(rec.Role) == "user" {
			message = provider.Message{
				Role: provider.RoleUser, Origin: rec.Origin,
				Content: strings.TrimSpace(rec.Content), RawContent: strings.TrimSpace(rec.RawContent),
			}
		}
		if message.Content != "" {
			if !promptHistoryIncludesUserInput(message) {
				continue
			}
			text := sessionUserPromptText(message, resolveUserContent)
			if text == "" {
				continue
			}
			at := fallbackAt
			atApprox := true
			if eventAt, ok := promptHistoryEventMillis(rec); ok {
				at = eventAt
				atApprox = false
			}
			entry := PromptHistoryEntry{
				Text:        text,
				At:          at,
				SessionPath: path,
				Turn:        turn,
				atApprox:    atApprox,
			}
			emit(entry)
			turn++
		}
	}
	return nil
}

func sessionUserPromptText(message provider.Message, resolveUserContent func(string) string) string {
	if strings.TrimSpace(message.RawContent) != "" {
		return strings.TrimSpace(agent.UserMessageText(message))
	}
	content := strings.TrimSpace(message.Content)
	// Legacy steer records persist only the wrapped Content (no RawContent).
	// The transcript replay path (historySteerRows) strips the steer wrapper
	// the same way; without it the raw "[Mid-turn steer ...]" prefix leaks
	// into the panel (tl 1602 rework). Host Auto Guard policy bodies resolve
	// to "" and drop out via the caller's empty-text guard.
	if text, handled := agent.ReplaySteerText(content); handled {
		content = strings.TrimSpace(text)
	}
	return strings.TrimSpace(resolveUserContent(content))
}

// promptHistoryIncludesUserInput is the panel's own "the user typed this into
// the composer" criterion. The scan previously reused
// agent.IsUserAuthoredTurnMessage, whose job is turn attribution — steers do
// not start a user turn, so every steer silently vanished from the ↑-recall
// panel (tl 1602 rework). Panel semantics differ: any user-authored input is
// recallable, steers included. Host-injected guidance (origin host, synthetic
// user text) stays excluded — it is not composer input and was already
// excluded before the rework; steer inclusion is the only behavior change.
// Steer-shaped records with host Auto Guard policy bodies are host-authored
// too, so the transcript's own replay classifier (agent.ReplaySteerText, the
// same one historySteerRows uses) decides steer inclusion: it reports those
// bodies as handled-but-empty.
func promptHistoryIncludesUserInput(msg provider.Message) bool {
	if msg.Role != provider.RoleUser || agent.IsHostGeneratedUserMessage(msg) {
		return false
	}
	if text, handled := agent.ReplaySteerText(msg.Content); handled {
		return strings.TrimSpace(text) != ""
	}
	return strings.TrimSpace(agent.UserMessageText(msg)) != ""
}

func promptHistoryFallbackMillis(path string, info os.FileInfo) int64 {
	if meta, ok, err := agent.LoadBranchMeta(path); err == nil && ok && !meta.UpdatedAt.IsZero() {
		return meta.UpdatedAt.UnixMilli()
	}
	if info != nil {
		return info.ModTime().UnixMilli()
	}
	return 0
}

func promptHistoryEventMillis(rec previewEventRecord) (int64, bool) {
	for _, raw := range []json.RawMessage{
		rec.TS,
		rec.Time,
		rec.Timestamp,
		rec.CreatedAt,
		rec.CreatedAtSnake,
		rec.UpdatedAt,
		rec.UpdatedAtSnake,
	} {
		if at, ok := parseJSONTimestampMillis(raw); ok {
			return at, true
		}
	}
	return 0, false
}

func parseJSONTimestampMillis(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0, false
	}

	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0, false
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return normalizeTimestampMillis(n)
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return normalizeTimestampMillisFloat(f)
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.UnixMilli(), true
		}
		return 0, false
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var n json.Number
	if err := dec.Decode(&n); err != nil {
		return 0, false
	}
	if i, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
		return normalizeTimestampMillis(i)
	}
	if f, err := strconv.ParseFloat(n.String(), 64); err == nil {
		return normalizeTimestampMillisFloat(f)
	}
	return 0, false
}

func normalizeTimestampMillis(v int64) (int64, bool) {
	if v <= 0 {
		return 0, false
	}
	switch {
	case v >= 1_000_000_000_000_000_000:
		return v / 1_000_000, true // nanoseconds
	case v >= 1_000_000_000_000_000:
		return v / 1_000, true // microseconds
	case v >= 100_000_000_000:
		return v, true // milliseconds
	case v >= 1_000_000_000:
		return v * 1_000, true // seconds
	default:
		return 0, false
	}
}

func normalizeTimestampMillisFloat(v float64) (int64, bool) {
	if v <= 0 {
		return 0, false
	}
	switch {
	case v >= 1_000_000_000_000_000_000:
		return int64(v / 1_000_000), true
	case v >= 1_000_000_000_000_000:
		return int64(v / 1_000), true
	case v >= 100_000_000_000:
		return int64(v), true
	case v >= 1_000_000_000:
		return int64(v * 1_000), true
	default:
		return 0, false
	}
}
