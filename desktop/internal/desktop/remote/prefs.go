package desktopremote

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"reasonix/internal/config"
	"reasonix/internal/fileutil"
)

var RemotePrefsMu sync.Mutex

// RemotePrefs is desktop-only remote UI state, stored beside the other desktop
// JSON prefs (desktop-workspaces.json, desktop-tabs.json). All fields are
// optional so an older file decodes cleanly.
type RemotePrefs struct {
	LastHostID          string            `json:"lastHostId,omitempty"`
	LastWorkspaceByHost map[string]string `json:"lastWorkspaceByHost,omitempty"`
	ExplorerTab         string            `json:"explorerTab,omitempty"`
	SessionTitles       map[string]string `json:"sessionTitles,omitempty"`
	PinnedSessions      []string          `json:"pinnedSessions,omitempty"`
	// CredentialProxySecret is the random root of the per-host virtual tokens
	// used by local-proxy credential mode. Rotating it revokes every token.
	CredentialProxySecret string `json:"credentialProxySecret,omitempty"`
}

func RemotePrefsPath() string {
	dir := config.MemoryUserDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "desktop-remote.json")
}

func loadRemotePrefs() RemotePrefs {
	p := RemotePrefs{
		LastWorkspaceByHost: map[string]string{},
		SessionTitles:       map[string]string{},
	}
	path := RemotePrefsPath()
	if path == "" {
		// Keep the "maps are always initialized" contract on this early
		// return too: writers assign into them without a nil guard.
		p.LastWorkspaceByHost = map[string]string{}
		p.SessionTitles = map[string]string{}
		return p
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("remote prefs: read failed; remote pins/titles start empty", "path", path, "err", err)
		}
		return p
	}
	if err := json.Unmarshal(data, &p); err != nil {
		// Task 371 (B8): a corrupt file used to decode to the zero value and
		// the next save rewrote it — pins/titles gone AND CredentialProxySecret
		// regenerated, which silently revokes every distributed per-host token.
		// Back the corrupt bytes up and say what was lost.
		if bakErr := fileutil.BackupCorruptJSONFile(path, data, 0o600); bakErr != nil {
			slog.Error("remote prefs: corrupt AND backup failed; next save destroys the only copy", "path", path, "err", err, "backupErr", bakErr)
		} else {
			slog.Warn("remote prefs: corrupt; corrupt copy backed up — pins/titles lost and the credential-proxy secret will be regenerated (distributed per-host tokens are revoked)", "path", path, "backup", path+".corrupt", "err", err)
		}
		p = RemotePrefs{
			LastWorkspaceByHost: map[string]string{},
			SessionTitles:       map[string]string{},
		}
	}
	if p.LastWorkspaceByHost == nil {
		p.LastWorkspaceByHost = map[string]string{}
	}
	if p.SessionTitles == nil {
		p.SessionTitles = map[string]string{}
	}
	return p
}

func remotePrefsForUpdateLocked() RemotePrefs {
	p := loadRemotePrefs()
	p.LastWorkspaceByHost = cloneStringMap(p.LastWorkspaceByHost)
	p.SessionTitles = cloneStringMap(p.SessionTitles)
	p.PinnedSessions = append([]string(nil), p.PinnedSessions...)
	return p
}

// RemotePrefsSnapshot amortizes reads for one listing operation without
// retaining state across calls or desktop instances.
func RemotePrefsSnapshot() RemotePrefs {
	RemotePrefsMu.Lock()
	defer RemotePrefsMu.Unlock()
	p := loadRemotePrefs()
	p.LastWorkspaceByHost = cloneStringMap(p.LastWorkspaceByHost)
	p.SessionTitles = cloneStringMap(p.SessionTitles)
	p.PinnedSessions = append([]string(nil), p.PinnedSessions...)
	return p
}

func cloneStringMap(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	maps.Copy(dst, src)
	return dst
}

func remotePrefsSaveLocked(p RemotePrefs) error {
	if err := saveRemotePrefs(p); err != nil {
		log.Printf("[remote] prefs: save FAILED err=%v", err)
		return err
	}
	return nil
}

// UpdateRemotePrefsLocked serializes the full read-modify-write transaction
// with other Reasonix processes. Callers already hold RemotePrefsMu, which
// provides the equivalent process-local ordering.
func UpdateRemotePrefsLocked(mutate func(*RemotePrefs) (bool, error)) (RemotePrefs, error) {
	path := RemotePrefsPath()
	if strings.TrimSpace(path) == "" {
		return RemotePrefs{}, fmt.Errorf("remote prefs: no user dir")
	}
	unlock, err := config.LockConfigFileEdits(path)
	if err != nil {
		return RemotePrefs{}, fmt.Errorf("remote prefs: lock: %w", err)
	}
	defer unlock()
	p := remotePrefsForUpdateLocked()
	changed, err := mutate(&p)
	if err != nil {
		return RemotePrefs{}, err
	}
	if changed {
		if err := remotePrefsSaveLocked(p); err != nil {
			return RemotePrefs{}, err
		}
	}
	return p, nil
}

func RemoteSessionPrefKey(hostID, workspace, name string) string {
	return hostID + "\x00" + workspace + "\x00" + name
}

func RemoteSessionTitleOverride(hostID, workspace, name string) string {
	RemotePrefsMu.Lock()
	defer RemotePrefsMu.Unlock()
	return loadRemotePrefs().SessionTitles[RemoteSessionPrefKey(hostID, workspace, name)]
}

func RemoteSessionPinned(hostID, workspace, name string) bool {
	RemotePrefsMu.Lock()
	defer RemotePrefsMu.Unlock()
	return RemoteSessionPinnedLocked(loadRemotePrefs(), RemoteSessionPrefKey(hostID, workspace, name))
}

func RemoteSessionPinnedLocked(p RemotePrefs, key string) bool {
	return slices.Contains(p.PinnedSessions, key)
}

func SetRemoteSessionPinned(hostID, workspace, name string, pinned bool) error {
	RemotePrefsMu.Lock()
	defer RemotePrefsMu.Unlock()
	_, err := UpdateRemotePrefsLocked(func(p *RemotePrefs) (bool, error) {
		key := RemoteSessionPrefKey(hostID, workspace, name)
		if RemoteSessionPinnedLocked(*p, key) == pinned {
			return false, nil
		}
		next := make([]string, 0, len(p.PinnedSessions)+1)
		for _, existing := range p.PinnedSessions {
			if existing != key {
				next = append(next, existing)
			}
		}
		if pinned {
			next = append(next, key)
		}
		p.PinnedSessions = next
		return true, nil
	})
	return err
}

func SetRemoteSessionTitleOverride(hostID, workspace, name, title string) error {
	RemotePrefsMu.Lock()
	defer RemotePrefsMu.Unlock()
	_, err := UpdateRemotePrefsLocked(func(p *RemotePrefs) (bool, error) {
		key := RemoteSessionPrefKey(hostID, workspace, name)
		title = strings.TrimSpace(title)
		if p.SessionTitles[key] == title {
			return false, nil
		}
		if title == "" {
			delete(p.SessionTitles, key)
		} else {
			p.SessionTitles[key] = title
		}
		return true, nil
	})
	return err
}

// MigrateRemoteSessionTitleOverride moves preferences assigned to the
// synthetic blank row onto the durable Serve session name created by its first
// turn. Keeping title and pin migration in one locked update prevents a
// listing refresh from observing either preference under neither identity.
func MigrateRemoteSessionTitleOverride(hostID, workspace, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil
	}
	RemotePrefsMu.Lock()
	defer RemotePrefsMu.Unlock()
	named := ""
	_, err := UpdateRemotePrefsLocked(func(p *RemotePrefs) (bool, error) {
		blankKey := RemoteSessionPrefKey(hostID, workspace, "")
		namedKey := RemoteSessionPrefKey(hostID, workspace, name)
		named = strings.TrimSpace(p.SessionTitles[namedKey])
		blank := strings.TrimSpace(p.SessionTitles[blankKey])
		changed := false
		if named == "" && blank != "" {
			named = blank
			p.SessionTitles[namedKey] = blank
			changed = true
		}
		if blank != "" {
			delete(p.SessionTitles, blankKey)
			changed = true
		}
		if RemoteSessionPinnedLocked(*p, blankKey) {
			next := make([]string, 0, len(p.PinnedSessions))
			for _, key := range p.PinnedSessions {
				if key != blankKey && key != namedKey {
					next = append(next, key)
				}
			}
			next = append(next, namedKey)
			p.PinnedSessions = next
			changed = true
		}
		return changed, nil
	})
	return named, err
}

func saveRemotePrefs(p RemotePrefs) error {
	path := RemotePrefsPath()
	if path == "" {
		return fmt.Errorf("remote prefs: no user dir")
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("remote prefs: encode: %w", err)
	}
	return fileutil.AtomicWriteFile(path, data, 0o600)
}

func SaveLastRemoteWorkspace(hostID, workspace string) error {
	RemotePrefsMu.Lock()
	defer RemotePrefsMu.Unlock()
	_, err := UpdateRemotePrefsLocked(func(p *RemotePrefs) (bool, error) {
		if p.LastHostID == hostID && p.LastWorkspaceByHost[hostID] == workspace {
			return false, nil
		}
		p.LastHostID = hostID
		p.LastWorkspaceByHost[hostID] = workspace
		return true, nil
	})
	return err
}

// RemoteLastWorkspace returns the last opened workspace for hostID (bound so
// the frontend can prefill the server card).
func RemoteLastWorkspace(hostID string) string {
	RemotePrefsMu.Lock()
	defer RemotePrefsMu.Unlock()
	return loadRemotePrefs().LastWorkspaceByHost[hostID]
}
