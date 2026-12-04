package theme

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"reasonix/internal/config"
	"reasonix/internal/fileutil"
)

func ThemeStatePath() string {
	return filepath.Join(config.MemoryUserDir(), ThemeStateFileName)
}

func ThemesRootDir() string {
	return filepath.Join(config.MemoryUserDir(), themeDirName)
}

func ThemeDir(id string) string {
	return filepath.Join(ThemesRootDir(), id)
}

func ThemeManifestPath(id string) string {
	return filepath.Join(ThemeDir(id), themePackManifestName)
}

func LoadThemeDesktopState() ThemeDesktopState {
	Path := ThemeStatePath()
	data, err := os.ReadFile(Path)
	if err != nil {
		return ThemeDesktopState{SchemaVersion: ThemeStateSchemaVer}
	}
	var st ThemeDesktopState
	if err := json.Unmarshal(data, &st); err != nil {
		return ThemeDesktopState{SchemaVersion: ThemeStateSchemaVer}
	}
	if st.SchemaVersion == 0 {
		st.SchemaVersion = themeStateSchemaVerV1
	}
	st.ActiveThemeID = strings.TrimSpace(st.ActiveThemeID)
	return st
}

func SaveThemeDesktopState(st ThemeDesktopState) error {
	st.SchemaVersion = ThemeStateSchemaVer
	st.ActiveThemeID = strings.TrimSpace(st.ActiveThemeID)
	// Hard rule for v2: never persist base style ids as the active pack.
	if IsBuiltinThemeID(st.ActiveThemeID) {
		st.ActiveThemeID = ""
	}
	dir := filepath.Dir(ThemeStatePath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(ThemeStatePath(), data, 0o644)
}

func writeFileAtomic(Path string, data []byte, mode os.FileMode) error {
	// Use the shared Windows-safe atomic writer (AV/indexer lock retries +
	// cross-device fallback) instead of a bare os.Rename.
	return fileutil.AtomicWriteFile(Path, data, mode)
}

func LoadUserThemeManifest(id string) (*ThemePackManifest, error) {
	id = strings.TrimSpace(id)
	if !ThemePackIDRe.MatchString(id) {
		return nil, fmt.Errorf("invalid theme id")
	}
	if IsReservedThemeID(id) {
		return nil, fmt.Errorf("built-in theme %q has no user directory", id)
	}
	data, err := os.ReadFile(ThemeManifestPath(id))
	if err != nil {
		return nil, err
	}
	return ParseThemePackManifest(data)
}

func ListUserThemeIDs() ([]string, error) {
	root := ThemesRootDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		id := e.Name()
		if !ThemePackIDRe.MatchString(id) || IsReservedThemeID(id) {
			continue
		}
		if _, err := os.Stat(ThemeManifestPath(id)); err != nil {
			continue
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func UserThemeExists(id string) bool {
	_, err := os.Stat(ThemeManifestPath(id))
	return err == nil
}

// PublishThemeDir atomically replaces themes/<id> with the prepared staging directory.
// stagingDir must already contain a validated theme.json and optional scene images.
func PublishThemeDir(id, stagingDir string, replace bool) error {
	id = strings.TrimSpace(id)
	if !ThemePackIDRe.MatchString(id) {
		return fmt.Errorf("invalid theme id")
	}
	if IsReservedThemeID(id) {
		return fmt.Errorf("built-in themes cannot be overwritten")
	}
	dest := ThemeDir(id)
	if UserThemeExists(id) && !replace {
		return fmt.Errorf("theme %q already exists (set replace to overwrite)", id)
	}
	root := ThemesRootDir()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	// Final rename target: themes/<id>
	// Strategy: write to themes/.staging-<id>-* then rename over destination.
	parentStaging, err := os.MkdirTemp(root, ".staging-"+id+"-")
	if err != nil {
		return err
	}
	cleanupStaging := true
	defer func() {
		if cleanupStaging {
			_ = os.RemoveAll(parentStaging)
		}
	}()

	// Copy staging contents into parentStaging (re-validate containment).
	if err := copyThemeTree(stagingDir, parentStaging); err != nil {
		return err
	}
	// Verify Manifest still parses after copy.
	data, err := os.ReadFile(filepath.Join(parentStaging, themePackManifestName))
	if err != nil {
		return err
	}
	m, err := ParseThemePackManifest(data)
	if err != nil {
		return err
	}
	if m.ID != id {
		return fmt.Errorf("theme id mismatch: Manifest %q vs directory %q", m.ID, id)
	}
	if m.Background != nil && m.Background.Image != "" {
		imgPath := filepath.Join(parentStaging, m.Background.Image)
		if err := ValidateThemeImageFile(imgPath); err != nil {
			return err
		}
	}
	if m.TaskBackground != nil && m.TaskBackground.Image != "" {
		imgPath := filepath.Join(parentStaging, m.TaskBackground.Image)
		if err := ValidateThemeImageFile(imgPath); err != nil {
			return err
		}
	}

	// Replace destination atomically: rename old aside, rename new in, remove old.
	backup := ""
	if _, err := os.Stat(dest); err == nil {
		backup = dest + ".bak-" + RandomThemeSuffix()
		if err := os.Rename(dest, backup); err != nil {
			return err
		}
	}
	if err := os.Rename(parentStaging, dest); err != nil {
		if backup != "" {
			_ = os.Rename(backup, dest)
		}
		return err
	}
	cleanupStaging = false
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return nil
}

func RandomThemeSuffix() string {
	// Short non-crypto suffix for backup dir names.
	return fmt.Sprintf("%d", os.Getpid())
}

func copyThemeTree(src, dst string) error {
	srcAbs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	return filepath.Walk(srcAbs, func(Path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcAbs, Path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		// Only allow root-level files (theme.json + up to two scene images).
		if strings.Contains(rel, string(os.PathSeparator)) || strings.Contains(rel, "/") || strings.Contains(rel, "\\") {
			return fmt.Errorf("theme package may only contain root-level files, found %q", rel)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("theme package must not contain symlinks")
		}
		if info.IsDir() {
			return fmt.Errorf("theme package must not contain subdirectories")
		}
		target := filepath.Join(dst, rel)
		// Ensure target stays inside dst.
		if !pathIsInside(dst, target) {
			return fmt.Errorf("theme Path escapes destination")
		}
		return copyFileLimited(Path, target, themePackMaxImageBytes+themePackMaxManifest)
	})
}

func pathIsInside(root, target string) bool {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func copyFileLimited(src, dst string, maxBytes int64) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if info.Size() > maxBytes {
		return fmt.Errorf("file too large: %s", filepath.Base(src))
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	written, err := io.Copy(out, io.LimitReader(in, maxBytes+1))
	if err != nil {
		return err
	}
	if written > maxBytes {
		return fmt.Errorf("file too large: %s", filepath.Base(src))
	}
	return out.Sync()
}

func DeleteUserTheme(id string) error {
	id = strings.TrimSpace(id)
	if !ThemePackIDRe.MatchString(id) {
		return fmt.Errorf("invalid theme id")
	}
	if IsReservedThemeID(id) {
		return fmt.Errorf("built-in themes cannot be deleted")
	}
	dest := ThemeDir(id)
	if !pathIsInside(ThemesRootDir(), dest) {
		return fmt.Errorf("refusing to delete Path outside themes root")
	}
	if _, err := os.Stat(dest); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("theme %q not found", id)
		}
		return err
	}
	return os.RemoveAll(dest)
}

// ResolveActiveThemeID returns a loadable official/user/plugin theme id, or
// empty. Base style ids are never active packs under schema v2. A plugin:
// pointer resolves only while its plugin is installed AND enabled; when it
// does not resolve, callers fall back to the base style but MUST preserve the
// pointer (reinstalling the plugin restores the theme).
func ResolveActiveThemeID(st ThemeDesktopState) string {
	id := strings.TrimSpace(st.ActiveThemeID)
	if id == "" || IsBuiltinThemeID(id) {
		return ""
	}
	if IsPluginThemeID(id) {
		pluginName, themeID, ok := ParsePluginThemeID(id)
		if !ok {
			return ""
		}
		if pt := FindPluginTheme(pluginName, themeID); pt != nil {
			return pt.id
		}
		return ""
	}
	if IsOfficialThemeID(id) {
		return id
	}
	if isMediaThemeID(id) {
		return id
	}
	if UserThemeExists(id) {
		// Quick re-validate; corrupt themes fall back to none (caller falls to base style).
		if _, err := LoadUserThemeManifest(id); err == nil {
			return id
		}
	}
	return ""
}

func themeFileDigest(Path string) (string, error) {
	f, err := os.Open(Path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, themePackMaxImageBytes+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

type ThemeStagingImage struct {
	Path  string
	Bytes []byte
}

func WriteThemeStaging(m *ThemePackManifest, imagePath string, imageBytes []byte, taskImages ...ThemeStagingImage) (staging string, err error) {
	if err := validateThemePackManifest(m); err != nil {
		return "", err
	}
	staging, err = os.MkdirTemp("", "reasonix-theme-stage-*")
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(staging)
		}
	}()

	writeImage := func(imageName, imagePath string, imageBytes []byte, label string) error {
		var data []byte
		switch {
		case len(imageBytes) > 0:
			data = imageBytes
		case imagePath != "":
			data, err = os.ReadFile(imagePath)
			if err != nil {
				return fmt.Errorf("read %s image: %w", label, err)
			}
		default:
			return fmt.Errorf("%s image data is required", label)
		}
		if int64(len(data)) > themePackMaxImageBytes {
			return fmt.Errorf("%s image exceeds %d Bytes", label, themePackMaxImageBytes)
		}
		imgDest := filepath.Join(staging, imageName)
		if err := os.WriteFile(imgDest, data, 0o644); err != nil {
			return err
		}
		if err := ValidateThemeImageFile(imgDest); err != nil {
			return err
		}
		return nil
	}

	// Place scene images first so names and image content are re-validated.
	if m.Background != nil && m.Background.Image != "" {
		if err := writeImage(m.Background.Image, imagePath, imageBytes, "home background"); err != nil {
			return "", err
		}
	}
	if m.TaskBackground != nil && m.TaskBackground.Image != "" {
		var task ThemeStagingImage
		if len(taskImages) > 0 {
			task = taskImages[0]
		}
		if err := writeImage(m.TaskBackground.Image, task.Path, task.Bytes, "task background"); err != nil {
			return "", err
		}
	}

	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	if len(raw) > themePackMaxManifest {
		return "", fmt.Errorf("theme Manifest exceeds %d Bytes", themePackMaxManifest)
	}
	if err := os.WriteFile(filepath.Join(staging, themePackManifestName), raw, 0o644); err != nil {
		return "", err
	}
	cleanup = false
	return staging, nil
}

func ResolveThemeImageAbs(id, imageName string) (string, error) {
	id = strings.TrimSpace(id)
	imageName = filepath.Base(strings.TrimSpace(imageName))
	if !ThemePackIDRe.MatchString(id) || IsReservedThemeID(id) {
		return "", fmt.Errorf("invalid theme id")
	}
	if !themePackImageRe.MatchString(imageName) {
		return "", fmt.Errorf("invalid image name")
	}
	root := ThemeDir(id)
	abs := filepath.Join(root, imageName)
	if !pathIsInside(root, abs) {
		return "", fmt.Errorf("image Path escapes theme directory")
	}
	// Resolve symlinks and re-check containment (TOCTOU defense on serve).
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		// If the file doesn't exist yet, still return the intended Path after containment check.
		if os.IsNotExist(err) {
			return abs, nil
		}
		return "", err
	}
	rootResolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		rootResolved = root
	}
	if !pathIsInside(rootResolved, resolved) {
		return "", fmt.Errorf("image Path escapes theme directory")
	}
	return resolved, nil
}
