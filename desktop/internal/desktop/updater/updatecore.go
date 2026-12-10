package updater

import (
	"os"
	"path/filepath"
	"runtime"

	"reasonix/internal/config"
)

// tl1942 批次A：macOS 自更标志经 main 注入——ldflags 变量 macSelfUpdate 必须留在
// main 包（-X 目标路径不可变），启动早期 main.init 安装真实实现。
var MacSelfUpdateAllowed = func() bool { return false }

// tl2161：macOS 更新事务的 fromVersion 经 main 注入（同 MacSelfUpdateAllowed 模式）——
// updater 包读不到 main 包 ldflags 变量，启动早期 main.init 安装真实版本。
var CurrentVersion = "dev"

// CanSelfUpdate reports whether in-place update is possible. Windows and Linux
// can replace the verified artifact directly; macOS requires an explicitly
// signed/notarized build flag so local or ad-hoc builds stay manual.
func CanSelfUpdate() bool {
	return runtime.GOOS != "darwin" || MacSelfUpdateAllowed()
}

func ManualUpdateReason() string {
	if runtime.GOOS == "darwin" && !MacSelfUpdateAllowed() {
		return "macOS automatic updates require a Developer ID signed and notarized build"
	}
	return ""
}

type CachedUpdate struct {
	Version       string `json:"version"`
	Channel       string `json:"channel"`
	Platform      string `json:"platform"`
	Path          string `json:"path"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
	DownloadedAt  string `json:"downloadedAt"`
	ArtifactKind  string `json:"artifactKind,omitempty"`  // tarball | deb
	SignaturePath string `json:"signaturePath,omitempty"` // required for deb
}

// UpdateCacheBaseDir 测试可换桩（缓存根目录定位）。
var UpdateCacheBaseDir = defaultUpdateCacheBaseDir

func defaultUpdateCacheBaseDir() (string, error) {
	if cd := config.CacheDir(); cd != "" {
		return filepath.Join(cd, "updates"), nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "Reasonix", "updates"), nil
}

func UpdateCacheDir() (string, error) {
	dir, err := UpdateCacheBaseDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}
