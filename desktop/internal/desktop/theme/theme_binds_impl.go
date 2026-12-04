package theme

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"reasonix/internal/config"
)

// theme_binds_impl.go 承载原根 theme_app.go 的主题域实现体（tl1942 批次A）。
// 外观落盘动作经 applyAppearance 回调由 main 注入（SetDesktopAppearance 是
// App 绑定方法，留根）；文件对话框经 ctx 参数注入。绑定面薄壳仍在根。

// themeMu serializes theme library mutations (import/save/delete/activate).
var themeMu sync.Mutex

// stagedThemeImport holds a ZIP extract awaiting replace confirmation.
// Host paths stay on the Go side — the frontend only sees pendingId.
type stagedThemeImport struct {
	id      string
	staging string
	pack    ThemePackView
}

var (
	pendingThemeMu    sync.Mutex
	pendingThemeStage *stagedThemeImport
)

func ClearPendingThemeImport() {
	pendingThemeMu.Lock()
	defer pendingThemeMu.Unlock()
	if pendingThemeStage != nil && pendingThemeStage.staging != "" {
		_ = os.RemoveAll(pendingThemeStage.staging)
	}
	pendingThemeStage = nil
}

func setPendingThemeImport(id, staging string, pack ThemePackView) string {
	pendingThemeMu.Lock()
	if pendingThemeStage != nil && pendingThemeStage.staging != "" && pendingThemeStage.staging != staging {
		_ = os.RemoveAll(pendingThemeStage.staging)
	}
	pendingID := "pending-" + id + "-" + RandomThemeSuffix()
	pendingThemeStage = &stagedThemeImport{id: id, staging: staging, pack: pack}
	pendingThemeMu.Unlock()
	return pendingID
}

func takePendingThemeImport() *stagedThemeImport {
	pendingThemeMu.Lock()
	defer pendingThemeMu.Unlock()
	p := pendingThemeStage
	pendingThemeStage = nil
	return p
}

// ListThemePacks returns base directions, official themes and user themes.
// Base packs are never "active" as theme packs; their "active" flag means
// "this is the configured base style and no pack is applied".
func ListThemePacks(applyAppearance func(themeMode, style string) error) ([]ThemePackView, error) {
	themeMu.Lock()
	defer themeMu.Unlock()

	st := migrateThemeDesktopStateLocked(applyAppearance)
	activeID := ResolveActiveThemeID(st)
	baseStyle := desktopBaseStyleLocked()

	var out []ThemePackView
	for _, m := range BuiltinThemePacks() {
		cp := m
		// Base "active" = no pack applied and this is the configured base style.
		baseActive := activeID == "" && baseStyle == m.ID
		out = append(out, manifestToView(&cp, ThemeKindBase, baseActive, "", ""))
	}
	for _, ot := range OfficialThemes() {
		m := ot.Manifest
		bgURL := OfficialAssetURL(m.ID, m.Background.Image)
		pvURL := OfficialAssetURL(m.ID, OfficialPreviewName)
		out = append(out, manifestToView(&m, ThemeKindOfficial, activeID == m.ID, bgURL, pvURL))
	}
	// Media presets (token-only editorial group) follow the official themes.
	for _, mt := range MediaThemes() {
		m := mt.Manifest
		out = append(out, manifestToView(&m, ThemeKindMedia, activeID == m.ID, "", ""))
	}
	ids, err := ListUserThemeIDs()
	if err != nil {
		return out, err
	}
	for _, id := range ids {
		m, err := LoadUserThemeManifest(id)
		if err != nil {
			// Task 371 (B6): a corrupt pack used to vanish from the list with
			// zero feedback, so a re-import looked like a silent no-op. Keep a
			// visible placeholder (still deletable via its real id).
			slog.Warn("desktop: user theme pack failed to load; listing broken placeholder", "id", id, "err", err)
			out = append(out, ThemePackView{
				ID:          id,
				Name:        id + " (broken)",
				Kind:        ThemeKindUser,
				Description: fmt.Sprintf("This theme pack failed to load and cannot be applied: %v. Delete it and re-import a fixed copy.", err),
			})
			continue
		}
		bgURL := ""
		if m.Background != nil && m.Background.Image != "" {
			bgURL = ThemeBackgroundURL(id, m.Background.Image)
		}
		taskURL := ""
		if m.TaskBackground != nil && m.TaskBackground.Image != "" {
			taskURL = ThemeBackgroundURL(id, m.TaskBackground.Image)
		}
		out = append(out, manifestToView(m, ThemeKindUser, activeID == id, bgURL, "", taskURL))
	}
	// Plugin themes come last: read-only, resolved live from enabled plugins.
	pluginThemes, pluginWarnings := DiscoverPluginThemes()
	// Task 371 (B5): discovery warnings reach each surviving view through
	// PluginThemeView, but a plugin whose EVERY theme was skipped has no view
	// to ride on and its warnings used to vanish. Log the uncovered ones so a
	// broken plugin pack is diagnosable from the log alone.
	if len(pluginWarnings) > 0 {
		covered := map[string]bool{}
		for _, pt := range pluginThemes {
			for _, w := range pt.warnings {
				covered[w] = true
			}
		}
		for _, w := range pluginWarnings {
			if !covered[w] {
				slog.Warn("desktop: plugin theme skipped during discovery (no view carries this warning)", "warning", w)
			}
		}
	}
	for _, pt := range pluginThemes {
		out = append(out, PluginThemeView(pt, activeID == pt.id))
	}
	return out, nil
}

// GetActiveThemePack returns the currently enabled pack (nil pack when none).
func GetActiveThemePack(applyAppearance func(themeMode, style string) error) (ThemeActiveView, error) {
	themeMu.Lock()
	defer themeMu.Unlock()

	view := ThemeActiveView{}
	st := migrateThemeDesktopStateLocked(applyAppearance)
	activeID := ResolveActiveThemeID(st)
	if st.ActiveThemeID != "" && activeID == "" {
		// Plugin theme pointer whose plugin is missing/disabled/uninstalled:
		// fall back to the base style but PRESERVE the pointer on disk so
		// reinstalling the same plugin restores the theme.
		if IsPluginThemeID(st.ActiveThemeID) {
			return view, nil
		}
		// Task 371 (B2): a pointer at a user pack that is still on disk but
		// corrupt used to be wiped here — the only record of the user's choice
		// was destroyed and could never be restored. Preserve it like the
		// plugin contract above and say why the pack did not load.
		if UserThemeExists(st.ActiveThemeID) {
			slog.Warn("desktop: active theme pack exists but failed to load; pointer preserved", "theme", st.ActiveThemeID)
			return view, fmt.Errorf("active theme %q is present but could not be loaded; the pointer is kept — fix or re-import the pack, or pick another theme", st.ActiveThemeID)
		}
		// Pointer at a theme that no longer exists (deleted/retired): clear so
		// the next launch is clean.
		st.ActiveThemeID = ""
		_ = SaveThemeDesktopState(st)
		return view, nil
	}
	if activeID == "" {
		return view, nil
	}
	view.ActiveThemeID = activeID
	pack, err := loadThemeViewLocked(activeID, true)
	if err != nil {
		view.ActiveThemeID = ""
		if IsPluginThemeID(activeID) {
			// Lost the race with a plugin change: same preserve contract.
			return view, nil
		}
		// Task 371 (B2): the silent wipe here covered retired ids that still
		// resolve as official; say so instead of degrading invisibly.
		slog.Warn("desktop: active theme pack failed to load; pointer cleared", "theme", activeID, "err", err)
		st.ActiveThemeID = ""
		_ = SaveThemeDesktopState(st)
		return view, nil
	}
	view.Pack = &pack
	return view, nil
}

// GetThemeExperience returns the unified appearance state for overview + gallery.
func GetThemeExperience(applyAppearance func(themeMode, style string) error) (ThemeExperienceView, error) {
	themeMu.Lock()
	defer themeMu.Unlock()

	// Migrate first so a v1 base-style activeThemeId lands in desktop.theme_style
	// before we read appearance.
	st := migrateThemeDesktopStateLocked(applyAppearance)
	themeMode, baseStyle := desktopAppearanceLocked()
	_, themeWarnings := DiscoverPluginThemes()
	view := ThemeExperienceView{
		ThemeMode:      themeMode,
		BaseStyle:      baseStyle,
		EffectiveStyle: baseStyle,
		Warnings:       themeWarnings,
	}
	activeID := ResolveActiveThemeID(st)
	if st.ActiveThemeID != "" && activeID == "" {
		// Plugin theme pointer with a missing/disabled plugin: render the base
		// style, preserve the pointer (see GetActiveThemePack).
		if IsPluginThemeID(st.ActiveThemeID) {
			return view, nil
		}
		// Task 371 (B2): same corrupt-pack contract as GetActiveThemePack —
		// keep the pointer, surface the failure.
		if UserThemeExists(st.ActiveThemeID) {
			slog.Warn("desktop: active theme pack exists but failed to load; pointer preserved", "theme", st.ActiveThemeID)
			return view, fmt.Errorf("active theme %q is present but could not be loaded; the pointer is kept — fix or re-import the pack, or pick another theme", st.ActiveThemeID)
		}
		st.ActiveThemeID = ""
		_ = SaveThemeDesktopState(st)
		return view, nil
	}
	if activeID == "" {
		return view, nil
	}
	pack, err := loadThemeViewLocked(activeID, true)
	if err != nil {
		if IsPluginThemeID(activeID) {
			return view, nil
		}
		slog.Warn("desktop: active theme pack failed to load; pointer cleared", "theme", activeID, "err", err)
		st.ActiveThemeID = ""
		_ = SaveThemeDesktopState(st)
		return view, nil
	}
	view.ActiveThemeID = activeID
	view.ActivePack = &pack
	if pack.BaseStyle != "" {
		view.EffectiveStyle = pack.BaseStyle
	}
	return view, nil
}

func loadThemeViewLocked(id string, active bool) (ThemePackView, error) {
	if IsBuiltinThemeID(id) {
		m := FindBuiltinManifest(id)
		if m == nil {
			return ThemePackView{}, fmt.Errorf("unknown built-in theme %q", id)
		}
		return manifestToView(m, ThemeKindBase, active, "", ""), nil
	}
	if ot := FindOfficialTheme(id); ot != nil {
		m := ot.Manifest
		bgURL := OfficialAssetURL(m.ID, m.Background.Image)
		pvURL := OfficialAssetURL(m.ID, OfficialPreviewName)
		return manifestToView(&m, ThemeKindOfficial, active, bgURL, pvURL), nil
	}
	if mt := FindMediaTheme(id); mt != nil {
		m := mt.Manifest
		return manifestToView(&m, ThemeKindMedia, active, "", ""), nil
	}
	if pluginName, themeID, ok := ParsePluginThemeID(id); ok {
		pt := FindPluginTheme(pluginName, themeID)
		if pt == nil {
			return ThemePackView{}, fmt.Errorf("plugin theme %q is unavailable (plugin %q must be installed and enabled)", id, pluginName)
		}
		return PluginThemeView(*pt, active), nil
	}
	m, err := LoadUserThemeManifest(id)
	if err != nil {
		return ThemePackView{}, err
	}
	bgURL := ""
	if m.Background != nil && m.Background.Image != "" {
		bgURL = ThemeBackgroundURL(id, m.Background.Image)
	}
	taskURL := ""
	if m.TaskBackground != nil && m.TaskBackground.Image != "" {
		taskURL = ThemeBackgroundURL(id, m.TaskBackground.Image)
	}
	return manifestToView(m, ThemeKindUser, active, bgURL, "", taskURL), nil
}

// ActivateThemePack enables an official, user or plugin theme. Empty id clears
// the pack (same as DisableThemePack). Base style ids are rejected — use
// ActivateBaseStyle. Plugin theme ids (plugin:<plugin>:<theme>) persist in
// full so a later plugin reinstall can restore the theme.
func ActivateThemePack(applyAppearance func(themeMode, style string) error, id string) error {
	themeMu.Lock()
	defer themeMu.Unlock()

	id = strings.TrimSpace(id)
	st := migrateThemeDesktopStateLocked(applyAppearance)
	if id == "" {
		st.ActiveThemeID = ""
		return SaveThemeDesktopState(st)
	}
	if IsBuiltinThemeID(id) {
		return fmt.Errorf("base style %q is not a theme pack; use ActivateBaseStyle", id)
	}
	if IsPluginThemeID(id) {
		pluginName, themeID, ok := ParsePluginThemeID(id)
		if !ok {
			return fmt.Errorf("invalid plugin theme id %q (want plugin:<plugin>:<theme>)", id)
		}
		pt := FindPluginTheme(pluginName, themeID)
		if pt == nil {
			return fmt.Errorf("plugin theme %q is unavailable (plugin %q must be installed and enabled)", id, pluginName)
		}
		st.ActiveThemeID = pt.id
		return SaveThemeDesktopState(st)
	}
	if FindOfficialTheme(id) != nil {
		st.ActiveThemeID = id
		return SaveThemeDesktopState(st)
	}
	if FindMediaTheme(id) != nil {
		st.ActiveThemeID = id
		return SaveThemeDesktopState(st)
	}
	if _, err := LoadUserThemeManifest(id); err != nil {
		return fmt.Errorf("theme %q is missing or invalid", id)
	}
	st.ActiveThemeID = id
	return SaveThemeDesktopState(st)
}

// ActivateBaseStyle writes the base color direction and clears any active pack.
// theme mode (auto/light/dark), fonts and zoom are preserved.
func ActivateBaseStyle(applyAppearance func(themeMode, style string) error, style string) error {
	themeMu.Lock()
	defer themeMu.Unlock()

	style = strings.TrimSpace(strings.ToLower(style))
	if !IsBuiltinThemeID(style) {
		return fmt.Errorf("unknown base style %q", style)
	}
	themeMode, _ := desktopAppearanceLocked()
	if err := applyAppearance(themeMode, style); err != nil {
		return err
	}
	st := migrateThemeDesktopStateLocked(applyAppearance)
	st.ActiveThemeID = ""
	return SaveThemeDesktopState(st)
}

// DisableThemePack clears the active pack and restores the configured base style.
// theme mode, fonts and zoom are preserved.
func DisableThemePack(applyAppearance func(themeMode, style string) error) error {
	themeMu.Lock()
	defer themeMu.Unlock()
	st := migrateThemeDesktopStateLocked(applyAppearance)
	st.ActiveThemeID = ""
	return SaveThemeDesktopState(st)
}

// RestoreGraphiteAppearance disables any pack and sets base style to Graphite.
// theme mode, fonts and zoom are preserved.
func RestoreGraphiteAppearance(applyAppearance func(themeMode, style string) error) error {
	themeMu.Lock()
	defer themeMu.Unlock()
	themeMode, _ := desktopAppearanceLocked()
	if err := applyAppearance(themeMode, "graphite"); err != nil {
		return err
	}
	st := migrateThemeDesktopStateLocked(applyAppearance)
	st.ActiveThemeID = ""
	return SaveThemeDesktopState(st)
}

// ResetThemePack is a compatibility wrapper for older frontends.
// Prefer DisableThemePack or RestoreGraphiteAppearance.
func ResetThemePack(applyAppearance func(themeMode, style string) error) error {
	return DisableThemePack(applyAppearance)
}

// migrateThemeDesktopStateLocked upgrades v1 state and clears invalid ids —
// except plugin: pointers, which are preserved even when unresolvable.
// Caller must hold themeMu. Side effect: may write desktop.theme_style when a
// v1 base-style activeThemeId is migrated.
func migrateThemeDesktopStateLocked(applyAppearance func(themeMode, style string) error) ThemeDesktopState {
	st := LoadThemeDesktopState()
	changed := false
	id := strings.TrimSpace(st.ActiveThemeID)

	// v1 stored base styles as activeThemeId — move them to desktop.theme_style.
	if IsBuiltinThemeID(id) {
		themeMode, _ := desktopAppearanceLocked()
		_ = applyAppearance(themeMode, id)
		st.ActiveThemeID = ""
		changed = true
	} else if id != "" && !IsPluginThemeID(id) && ResolveActiveThemeID(st) == "" {
		// Task 371 (B2): distinguish "pack gone" from "pack present but
		// corrupt". A corrupt pack keeps its pointer — it is the only record
		// of the user's choice, and re-importing the same id restores it.
		// This migrate path used to persist the wipe immediately, which is
		// what made a broken pack unrecoverable. Pointers whose pack is truly
		// gone are still cleared. Plugin pointers are never auto-cleared:
		// they survive a missing/disabled plugin so a reinstall restores the
		// theme.
		if UserThemeExists(id) {
			slog.Warn("desktop: active theme pack exists but its theme.Manifest is unreadable; pointer preserved", "theme", id)
		} else {
			st.ActiveThemeID = ""
			changed = true
		}
	}
	if st.SchemaVersion != ThemeStateSchemaVer {
		st.SchemaVersion = ThemeStateSchemaVer
		changed = true
	}
	if changed {
		_ = SaveThemeDesktopState(st)
		st = LoadThemeDesktopState()
	}
	return st
}

func desktopAppearanceLocked() (themeMode, baseStyle string) {
	// Read-only snapshot of user desktop prefs. applyConfigOnly serializes
	// writers; a concurrent save may race, which is acceptable for UI display.
	cfg := config.LoadForEdit(config.UserConfigPath())
	themeMode = cfg.DesktopTheme()
	if themeMode == "" {
		themeMode = "auto"
	}
	baseStyle = cfg.DesktopThemeStyle()
	// Frontend maps legacy aliases; for API consumers normalize known bases.
	if !IsBuiltinThemeID(baseStyle) {
		switch baseStyle {
		case "ember":
			baseStyle = "carbon"
		case "midnight", "porcelain":
			baseStyle = "nocturne"
		case "sandstone", "linen":
			baseStyle = "amber"
		case "glacier":
			baseStyle = "slate"
		default:
			baseStyle = "graphite"
		}
	}
	return themeMode, baseStyle
}

func desktopBaseStyleLocked() string {
	_, style := desktopAppearanceLocked()
	return style
}

// SaveThemePack creates or updates a user theme from the editor payload.
func SaveThemePack(applyAppearance func(themeMode, style string) error, input ThemeSaveInput) (ThemePackView, error) {
	themeMu.Lock()
	defer themeMu.Unlock()

	if IsPluginThemeID(input.ID) {
		return ThemePackView{}, ErrPluginThemeReadOnly(input.ID, "saved")
	}
	m := &ThemePackManifest{
		SchemaVersion:  ThemePackSchemaVersion,
		ID:             strings.TrimSpace(input.ID),
		Name:           input.Name,
		Author:         input.Author,
		Description:    input.Description,
		License:        input.License,
		BaseStyle:      input.BaseStyle,
		Tokens:         input.Tokens,
		Recipes:        input.Recipes,
		Background:     input.Background,
		TaskBackground: input.TaskBackground,
	}
	// Preserve editor tuning while validation runs before the data URL has been
	// decoded into its final file name. The placeholder is replaced below.
	if !input.ClearBackground && strings.TrimSpace(input.BackgroundDataURL) != "" && m.Background != nil && m.Background.Image == "" {
		m.Background.Image = "background.webp"
	}
	if !input.ClearTaskBackground && strings.TrimSpace(input.TaskBackgroundDataURL) != "" && m.TaskBackground != nil && m.TaskBackground.Image == "" {
		m.TaskBackground.Image = "background-task.webp"
	}
	if err := validateThemePackManifest(m); err != nil {
		return ThemePackView{}, err
	}
	if IsReservedThemeID(m.ID) {
		return ThemePackView{}, fmt.Errorf("built-in theme ids are reserved")
	}

	var imageBytes []byte
	keepExistingImage := false

	if input.ClearBackground {
		m.Background = nil
	} else if strings.TrimSpace(input.BackgroundDataURL) != "" {
		name, data, err := DecodeDataURLImage(input.BackgroundDataURL)
		if err != nil {
			return ThemePackView{}, err
		}
		imageBytes = data
		if m.Background == nil {
			bg := DefaultThemePackBackground()
			m.Background = &bg
		}
		m.Background.Image = name
		// Re-validate after image assignment.
		bg, err := NormalizeThemeBackground(m.Background)
		if err != nil {
			return ThemePackView{}, err
		}
		m.Background = bg
	} else if m.Background != nil && m.Background.Image != "" {
		// Keep existing image from library when editing.
		if UserThemeExists(m.ID) {
			keepExistingImage = true
		} else {
			return ThemePackView{}, fmt.Errorf("background image data is required for new themes with a background")
		}
	}

	var taskImageBytes []byte
	keepExistingTaskImage := false
	if input.ClearTaskBackground {
		m.TaskBackground = nil
	} else if strings.TrimSpace(input.TaskBackgroundDataURL) != "" {
		name, data, err := DecodeDataURLImage(input.TaskBackgroundDataURL)
		if err != nil {
			return ThemePackView{}, err
		}
		taskImageBytes = data
		if m.TaskBackground == nil {
			bg := defaultThemePackTaskBackground()
			m.TaskBackground = &bg
		}
		m.TaskBackground.Image = TaskBackgroundImageName(name)
		bg, err := NormalizeThemeSceneBackground(m.TaskBackground)
		if err != nil {
			return ThemePackView{}, err
		}
		m.TaskBackground = bg
	} else if m.TaskBackground != nil && m.TaskBackground.Image != "" {
		if UserThemeExists(m.ID) {
			keepExistingTaskImage = true
		} else {
			return ThemePackView{}, fmt.Errorf("task background image data is required for new themes with a task background")
		}
	}

	var staging string
	var err error
	var homeSource ThemeStagingImage
	if keepExistingImage {
		existing, err := ResolveThemeImageAbs(m.ID, m.Background.Image)
		if err != nil {
			return ThemePackView{}, err
		}
		homeSource.Path = existing
	} else {
		homeSource.Bytes = imageBytes
	}
	var taskSource ThemeStagingImage
	if keepExistingTaskImage {
		existing, err := ResolveThemeImageAbs(m.ID, m.TaskBackground.Image)
		if err != nil {
			return ThemePackView{}, err
		}
		taskSource.Path = existing
	} else {
		taskSource.Bytes = taskImageBytes
	}
	staging, err = WriteThemeStaging(m, homeSource.Path, homeSource.Bytes, taskSource)
	if err != nil {
		return ThemePackView{}, err
	}
	defer os.RemoveAll(staging)

	// Honor Replace: create/import-style saves must not silently overwrite.
	// The editor passes Replace=true when editing an existing theme.
	exists := UserThemeExists(m.ID)
	if exists && !input.Replace {
		return ThemePackView{}, fmt.Errorf("theme %q already exists; set replace to overwrite", m.ID)
	}
	if err := PublishThemeDir(m.ID, staging, exists && input.Replace); err != nil {
		return ThemePackView{}, err
	}

	if input.Activate {
		st := LoadThemeDesktopState()
		st.ActiveThemeID = m.ID
		if err := SaveThemeDesktopState(st); err != nil {
			return ThemePackView{}, err
		}
	}
	return loadThemeViewLocked(m.ID, input.Activate)
}

// DeleteThemePack removes a user theme. Active theme falls back to none (Graphite path).
func DeleteThemePack(id string) error {
	themeMu.Lock()
	defer themeMu.Unlock()

	id = strings.TrimSpace(id)
	if IsPluginThemeID(id) {
		return ErrPluginThemeReadOnly(id, "deleted — disable or uninstall the plugin instead")
	}
	if IsReservedThemeID(id) {
		return fmt.Errorf("built-in themes cannot be deleted")
	}
	if err := DeleteUserTheme(id); err != nil {
		return err
	}
	st := LoadThemeDesktopState()
	if st.ActiveThemeID == id {
		st.ActiveThemeID = ""
		return SaveThemeDesktopState(st)
	}
	return nil
}

// CopyThemePack duplicates a base, official or user theme into a new user theme id.
func CopyThemePack(sourceID, newID, newName string) (ThemePackView, error) {
	themeMu.Lock()
	defer themeMu.Unlock()

	sourceID = strings.TrimSpace(sourceID)
	newID = strings.TrimSpace(newID)
	if IsPluginThemeID(sourceID) {
		return ThemePackView{}, ErrPluginThemeReadOnly(sourceID, "duplicated")
	}
	if !ThemePackIDRe.MatchString(newID) || IsReservedThemeID(newID) {
		return ThemePackView{}, fmt.Errorf("invalid new theme id")
	}
	if UserThemeExists(newID) {
		return ThemePackView{}, fmt.Errorf("theme %q already exists", newID)
	}

	var m *ThemePackManifest
	var imageBytes []byte
	var taskImageBytes []byte
	if IsBuiltinThemeID(sourceID) {
		src := FindBuiltinManifest(sourceID)
		if src == nil {
			return ThemePackView{}, fmt.Errorf("unknown source theme")
		}
		cp := *src
		m = &cp
	} else if ot := FindOfficialTheme(sourceID); ot != nil {
		// Copying an official theme embeds a private copy of its background so the
		// duplicate becomes an ordinary editable user theme.
		cp := ot.Manifest
		m = &cp
		data, _, err := ReadOfficialAsset(sourceID, cp.Background.Image)
		if err != nil {
			return ThemePackView{}, fmt.Errorf("read official background: %w", err)
		}
		imageBytes = data
	} else if mt := FindMediaTheme(sourceID); mt != nil {
		// Media presets are token-only: the duplicate is a plain editable user theme.
		cp := mt.Manifest
		m = &cp
	} else {
		src, err := LoadUserThemeManifest(sourceID)
		if err != nil {
			return ThemePackView{}, err
		}
		m = src
		if m.Background != nil && m.Background.Image != "" {
			p, err := ResolveThemeImageAbs(sourceID, m.Background.Image)
			if err != nil {
				return ThemePackView{}, err
			}
			imageBytes, err = os.ReadFile(p)
			if err != nil {
				return ThemePackView{}, err
			}
		}
		if m.TaskBackground != nil && m.TaskBackground.Image != "" {
			p, err := ResolveThemeImageAbs(sourceID, m.TaskBackground.Image)
			if err != nil {
				return ThemePackView{}, err
			}
			taskImageBytes, err = os.ReadFile(p)
			if err != nil {
				return ThemePackView{}, err
			}
		}
	}
	m.ID = newID
	if strings.TrimSpace(newName) != "" {
		m.Name = strings.TrimSpace(newName)
	} else {
		m.Name = m.Name + " Copy"
	}
	if err := validateThemePackManifest(m); err != nil {
		return ThemePackView{}, err
	}
	staging, err := WriteThemeStaging(m, "", imageBytes, ThemeStagingImage{Bytes: taskImageBytes})
	if err != nil {
		return ThemePackView{}, err
	}
	defer os.RemoveAll(staging)
	if err := PublishThemeDir(newID, staging, false); err != nil {
		return ThemePackView{}, err
	}
	return loadThemeViewLocked(newID, false)
}

// ImportThemePack opens a file dialog (or uses sourcePath in tests) and imports a ZIP.
// When replace is false and the id exists, the extract is kept as a pending import
// (NeedsReplace=true) so a subsequent ImportThemePack("", true) publishes without
// re-opening the file dialog. Host paths never leave the Go side.
func ImportThemePack(ctx context.Context, applyAppearance func(themeMode, style string) error, sourcePath string, replace bool) (ThemeImportResult, error) {
	themeMu.Lock()
	defer themeMu.Unlock()

	// Confirm a previously staged conflict without re-picking a file.
	path := strings.TrimSpace(sourcePath)
	if path == "" && replace {
		if pending := takePendingThemeImport(); pending != nil {
			defer os.RemoveAll(pending.staging)
			if err := PublishThemeDir(pending.id, pending.staging, true); err != nil {
				return ThemeImportResult{}, err
			}
			pack, err := loadThemeViewLocked(pending.id, false)
			if err != nil {
				return ThemeImportResult{}, err
			}
			return ThemeImportResult{Pack: pack, Replaced: true}, nil
		}
		// Fall through to dialog/path if nothing was pending (e.g. tests pass path).
	}

	if path == "" {
		if ctx == nil {
			return ThemeImportResult{}, fmt.Errorf("no theme package selected")
		}
		picked, err := runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{
			Title: "Import Reasonix theme",
			Filters: []runtime.FileFilter{
				{DisplayName: "Reasonix theme (*.reasonix-theme)", Pattern: "*.reasonix-theme"},
				{DisplayName: "ZIP (*.zip)", Pattern: "*.zip"},
			},
		})
		if err != nil {
			return ThemeImportResult{}, err
		}
		path = picked
	}
	if path == "" {
		return ThemeImportResult{}, nil
	}

	m, staging, err := ImportThemePackZIP(path)
	if err != nil {
		return ThemeImportResult{}, err
	}

	exists := UserThemeExists(m.ID)
	if exists && !replace {
		// Stage for confirmation — do not delete staging; pending owns it.
		pack := manifestToView(m, ThemeKindUser, false, "", "")
		pendingID := setPendingThemeImport(m.ID, staging, pack)
		return ThemeImportResult{
			Pack:         pack,
			NeedsReplace: true,
			PendingID:    pendingID,
		}, nil
	}
	defer os.RemoveAll(staging)
	ClearPendingThemeImport()

	if err := PublishThemeDir(m.ID, staging, replace || exists); err != nil {
		return ThemeImportResult{}, err
	}
	pack, err := loadThemeViewLocked(m.ID, false)
	if err != nil {
		return ThemeImportResult{}, err
	}
	return ThemeImportResult{Pack: pack, Replaced: exists && replace}, nil
}

// ExportThemePack writes the theme to a user-selected destination.
func ExportThemePack(ctx context.Context, id, destPath string) (string, error) {
	themeMu.Lock()
	defer themeMu.Unlock()

	id = strings.TrimSpace(id)
	if id == "" {
		return "", fmt.Errorf("theme id is required")
	}
	if IsPluginThemeID(id) {
		return "", ErrPluginThemeReadOnly(id, "exported")
	}
	path := strings.TrimSpace(destPath)
	if path == "" {
		if ctx == nil {
			return "", fmt.Errorf("no export path")
		}
		defaultName := id + themePackExt
		picked, err := runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{
			Title:           "Export Reasonix theme",
			DefaultFilename: defaultName,
			Filters: []runtime.FileFilter{
				{DisplayName: "Reasonix theme (*.reasonix-theme)", Pattern: "*.reasonix-theme"},
			},
		})
		if err != nil {
			return "", err
		}
		path = picked
	}
	if path == "" {
		return "", nil
	}
	if err := ExportThemePackZIP(id, path); err != nil {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(path), themePackExt) {
		path += themePackExt
	}
	return path, nil
}

// PickThemeBackground opens a native file dialog for a local background image.
// Returns a data URL for the editor preview — never exposes the absolute path.
func PickThemeBackground(ctx context.Context) (string, error) {
	if ctx == nil {
		return "", fmt.Errorf("file dialog unavailable")
	}
	path, err := runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{
		Title: "Choose theme Background",
		Filters: []runtime.FileFilter{
			{DisplayName: "Images (*.png;*.jpg;*.jpeg;*.webp)", Pattern: "*.png;*.jpg;*.jpeg;*.webp"},
		},
	})
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	if err := ValidateThemeImageFile(path); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if int64(len(data)) > themePackMaxImageBytes {
		return "", fmt.Errorf("background image exceeds %d bytes", themePackMaxImageBytes)
	}
	mime := ThemeImageMIMEFromName(filepath.Base(path))
	// Return as data URL so the frontend never needs the host path.
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}
