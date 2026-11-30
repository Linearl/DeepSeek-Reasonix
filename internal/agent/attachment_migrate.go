package agent

// tl1875② 存量附件迁移（实验特性·存储组）——一次性把历史会话主记录里的大
// dataURL 外置为附件引用。与写侧 detach 同阈值（256KiB）同引用格式
// （reasonix-attachment:<mediatype>|<rel>），复用 persistAttachmentDataURL
// 落附件本体。gate 不参与：迁移是用户显式动作（读侧 hydrate 同理——盘上
// 引用任何配置下可还原）。
//
// 流程：scan（dry-run 计数）→ migrate（逐文件：备份→行内替换→写回）→
// verify（复扫 dataURL=0 + 每条引用的附件文件存在）。幂等：已迁移文件零
// dataURL，复跑零改动。行内用字符串级替换（不动 JSON 结构/键序/其余字节）。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// dataURLLiteralRE matches an embedded base64 data URL inside one jsonl line.
// Base64 alphabet carries no quote/backslash, so a literal replace never
// breaks JSON string escaping.
var dataURLLiteralRE = regexp.MustCompile(`data:[a-zA-Z0-9.+-]+/[a-zA-Z0-9.+-]+(?:;[a-zA-Z0-9.=+-]+)*;base64,[A-Za-z0-9+/=]+`)

// AttachmentMigrationScan is the dry-run face (no file is touched).
type AttachmentMigrationScan struct {
	FilesScanned      int   `json:"filesScanned"`
	FilesWithEmbedded int   `json:"filesWithEmbedded"`
	DataURLs          int   `json:"dataUrls"`
	EstimatedBytes    int64 `json:"estimatedBytes"` // Σ dataURL literal length (post-migration net saving upper bound)
}

// AttachmentMigrationResult is the execute face.
type AttachmentMigrationResult struct {
	FilesMigrated    int      `json:"filesMigrated"`
	DataURLsMigrated int      `json:"dataUrlsMigrated"`
	BytesFreed       int64    `json:"bytesFreed"` // Σ (dataURL len − ref len)
	BackupDir        string   `json:"backupDir"`
	VerifiedFiles    int      `json:"verifiedFiles"`
	Errors           []string `json:"errors,omitempty"`
}

// SessionJSONLFiles lists the session main records under a Reasonix data root
// (…/projects/<project>/sessions/*.jsonl). Sidecar companions (events/turns)
// are not migrated: they are written through the live detach lane or stay
// bounded by rotation; the main transcript is the fat artifact.
func SessionJSONLFiles(reasonixRoot string) ([]string, error) {
	pattern := filepath.Join(reasonixRoot, "projects", "*", "sessions", "*.jsonl")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		// skip obvious non-main sidecars if the glob ever widens
		if strings.HasSuffix(m, ".events.jsonl") || strings.HasSuffix(m, ".turns.jsonl") {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

// ScanAttachmentMigration counts embedded data URLs across the given jsonl
// files without touching them (dry-run).
func ScanAttachmentMigration(files []string) (AttachmentMigrationScan, error) {
	var scan AttachmentMigrationScan
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return scan, fmt.Errorf("read %s: %w", path, err)
		}
		scan.FilesScanned++
		hits := largeDataURLs(data)
		if len(hits) == 0 {
			continue
		}
		scan.FilesWithEmbedded++
		scan.DataURLs += len(hits)
		for _, h := range hits {
			scan.EstimatedBytes += int64(len(h))
		}
	}
	return scan, nil
}

// MigrateAttachmentFiles backs up each file, replaces every embedded data URL
// larger than the detach threshold with an attachment reference, writes the
// file back atomically, then verifies: zero data URLs remain and every
// emitted reference resolves to an existing attachment file.
func MigrateAttachmentFiles(files []string, backupRoot, workspaceRoot string) (AttachmentMigrationResult, error) {
	var res AttachmentMigrationResult
	stamp := time.Now().Format("20060102-150405")
	res.BackupDir = filepath.Join(backupRoot, "attachment-migrate-"+stamp)
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("read %s: %v", path, err))
			continue
		}
		hits := largeDataURLs(data)
		if len(hits) == 0 {
			continue // idempotent: nothing large embedded, skip backup/write
		}
		// backup first (data-safety: never rewrite without a copy)
		if err := os.MkdirAll(res.BackupDir, 0o755); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("mkdir backup %s: %v", res.BackupDir, err))
			continue
		}
		backupPath := filepath.Join(res.BackupDir, filepath.Base(path))
		if err := os.WriteFile(backupPath, data, 0o644); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("backup %s: %v", path, err))
			continue
		}
		// replace each literal over threshold (small ones stay inline, same
		// rule as the write-side detach lane)
		out := data
		migrated := 0
		var freed int64
		for _, literal := range uniqueStrings(dataURLLiteralRE.FindAllString(string(data), -1)) {
			if len(literal) <= attachmentDetachThreshold {
				continue
			}
			ref, err := persistAttachmentDataURL(sessionWorkspaceRoot(path, workspaceRoot), literal)
			if err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("persist in %s: %v", path, err))
				continue
			}
			n := strings.Count(string(out), literal)
			out = []byte(strings.ReplaceAll(string(out), literal, ref))
			migrated += n
			freed += int64(n * (len(literal) - len(ref)))
		}
		if migrated == 0 {
			continue // only sub-threshold hits: leave the file byte-identical
		}
		// atomic write-back: temp + rename
		tmp := path + ".migrate-tmp"
		if err := os.WriteFile(tmp, out, 0o644); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("write %s: %v", tmp, err))
			_ = os.Remove(tmp)
			continue
		}
		if err := os.Rename(tmp, path); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("rename %s: %v", path, err))
			_ = os.Remove(tmp)
			continue
		}
		res.FilesMigrated++
		res.DataURLsMigrated += migrated
		res.BytesFreed += freed
	}
	// verify pass: migrated files must carry zero data URLs, and every
	// reference emitted must resolve to an existing attachment file.
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		// sub-threshold data URLs stay inline by design (same rule as the
		// write-side lane) — only a still-embedded LARGE URL is a failure.
		if large := largeDataURLs(data); len(large) > 0 {
			res.Errors = append(res.Errors, fmt.Sprintf("verify: %s still carries %d large data URLs", path, len(large)))
			continue
		}
		if !strings.Contains(string(data), attachmentRefPrefix) {
			continue // untouched file: nothing to verify
		}
		root := sessionWorkspaceRoot(path, workspaceRoot)
		refs := findAttachmentRefs(string(data))
		ok := true
		for _, ref := range refs {
			body := strings.TrimPrefix(ref, attachmentRefPrefix)
			_, rel, found := strings.Cut(body, "|")
			if !found {
				rel = body
			}
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
				ok = false
				res.Errors = append(res.Errors, fmt.Sprintf("verify: %s ref missing file %s", path, rel))
				break
			}
		}
		if ok && len(refs) > 0 {
			res.VerifiedFiles++
		}
	}
	return res, nil
}

var attachmentRefLiteralRE = regexp.MustCompile(`reasonix-attachment:[^"|]+(?:\|[^"]+)?`)

func findAttachmentRefs(s string) []string {
	return uniqueStrings(attachmentRefLiteralRE.FindAllString(s, -1))
}

// largeDataURLs returns the embedded data URLs above the detach threshold —
// the only ones the migration (and its verify pass) treats as outstanding;
// small ones stay inline by the write-side lane's rule.
func largeDataURLs(data []byte) [][]byte {
	var out [][]byte
	for _, m := range dataURLLiteralRE.FindAll(data, -1) {
		if len(m) > attachmentDetachThreshold {
			out = append(out, m)
		}
	}
	return out
}

// sessionWorkspaceRoot reads the session's own workspace_root from its .meta
// sidecar so each record's attachment body lands under the workspace that
// will hydrate it (the read side resolves relative to the session's cwd).
// Missing/empty meta falls back to the caller's root.
func sessionWorkspaceRoot(sessionPath, fallback string) string {
	raw, err := os.ReadFile(sessionPath + ".meta")
	if err != nil {
		return fallback
	}
	var meta struct {
		WorkspaceRoot string `json:"workspace_root"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return fallback
	}
	if ws := strings.TrimSpace(meta.WorkspaceRoot); ws != "" {
		return ws
	}
	return fallback
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := in[:0]
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

