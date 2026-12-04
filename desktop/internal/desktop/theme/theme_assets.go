package theme

import (
	"bytes"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const ThemeAssetURLPrefix = "/__reasonix_theme_asset/"

// ThemeAssetMiddleware serves theme background images through a content-addressed
// read-only route. The frontend only receives temporary URLs — never absolute paths.
//
// URL shape: /__reasonix_theme_asset/{themeID}/{digest}/{filename}
// On every request the server re-validates theme id, filename, MIME, file identity
// (digest), and directory containment.
// AssetMiddleware 构造主题背景图只读路由中间件（tl1942 批次A 自 App 方法下沉；
// 绑定面壳在根 theme_app.go——wails Middleware 选项需要 App 方法）。
func AssetMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, ThemeAssetURLPrefix) {
				next.ServeHTTP(w, r)
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			rest := strings.TrimPrefix(r.URL.Path, ThemeAssetURLPrefix)
			parts := strings.Split(rest, "/")
			if len(parts) != 3 {
				http.NotFound(w, r)
				return
			}
			themeID, digest, filename := parts[0], parts[1], parts[2]
			// Plugin themes (plugin:<plugin>:<theme>) serve scene images
			// straight from the installed plugin's ZIP; everything else keeps
			// the registry/library path below.
			if pluginName, pluginThemeID, ok := ParsePluginThemeID(themeID); ok {
				servePluginThemeAsset(w, r, pluginName, pluginThemeID, digest, filename)
				return
			}
			if !ThemePackIDRe.MatchString(themeID) {
				http.NotFound(w, r)
				return
			}
			if !themePackImageRe.MatchString(filename) {
				http.NotFound(w, r)
				return
			}
			if len(digest) < 8 || len(digest) > 64 {
				http.NotFound(w, r)
				return
			}
			// Official themes serve embedded assets with immutable caching;
			// everything else falls through to the user library path below.
			if IsOfficialThemeID(themeID) {
				serveOfficialThemeAsset(w, r, themeID, digest, filename)
				return
			}
			if IsBuiltinThemeID(themeID) {
				http.NotFound(w, r)
				return
			}
			abs, err := ResolveThemeImageAbs(themeID, filename)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			// Re-validate file identity against the digest embedded in the URL.
			got, err := themeFileDigest(abs)
			if err != nil || !strings.EqualFold(got, digest) {
				http.NotFound(w, r)
				return
			}
			if err := ValidateThemeImageFile(abs); err != nil {
				http.NotFound(w, r)
				return
			}
			f, err := os.Open(abs)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				http.NotFound(w, r)
				return
			}
			mimeType := ThemeImageMIMEFromName(filename)
			w.Header().Set("Content-Type", mimeType)
			w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": filename}))
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "private, max-age=3600")
			http.ServeContent(w, r, filename, info.ModTime(), f)
		})
	}
}

// serveOfficialThemeAsset serves embedded official backgrounds and previews.
// The URL digest is re-verified against the embedded bytes on every request;
// only the Manifest-declared background and the fixed preview name resolve.
func serveOfficialThemeAsset(w http.ResponseWriter, r *http.Request, themeID, digest, filename string) {
	ot := FindOfficialTheme(themeID)
	if ot == nil {
		http.NotFound(w, r)
		return
	}
	want := ""
	switch filename {
	case ot.Manifest.Background.Image:
		want = ot.BgDigest
	case OfficialPreviewName:
		want = ot.PreviewDigest
	default:
		http.NotFound(w, r)
		return
	}
	if !strings.EqualFold(want, digest) {
		http.NotFound(w, r)
		return
	}
	data, name, err := ReadOfficialAsset(themeID, filename)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// MIME re-verification: sniff must agree with the declared extension.
	head := data
	if len(head) > 512 {
		head = head[:512]
	}
	if sniffThemeImageMIME(head, name) != ThemeImageMIMEFromName(name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ThemeImageMIMEFromName(name))
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func ThemeBackgroundURL(themeID, imageName string) string {
	if imageName == "" || IsBuiltinThemeID(themeID) {
		return ""
	}
	abs, err := ResolveThemeImageAbs(themeID, imageName)
	if err != nil {
		return ""
	}
	digest, err := themeFileDigest(abs)
	if err != nil {
		return ""
	}
	return ThemeAssetURLPrefix + themeID + "/" + digest + "/" + filepath.Base(imageName)
}
