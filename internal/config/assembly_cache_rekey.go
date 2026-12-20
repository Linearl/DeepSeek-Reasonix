// TL2390:装配缓存键与模板的输入快照同源件。构建段在快照锁外跑,保存落在
// 「模板读完~再次取键」窗口内时旧模板会被重挂到新内容键下,保存被静默吞掉
// 且跨重启持续;本件的发布门让键与模板共享同一份输入快照:再次取键 ==
// 构建消费字节的键才放行,迁移改写保留首建即缓存,并发保存放弃该条目。
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"

	fileencoding "reasonix/internal/fileutil/encoding"
)

// tl2390BuildHook is a deterministic test seam placed exactly in the save
// interleave window: after the build consumed every template byte and before
// the re-key read. Always nil in production (one nil comparison, zero cost);
// tests run a real save through writeConfigFileResolved at that fixed point
// instead of guessing with sleeps. The window semantics are independent of
// goroutine scheduling — a cross-process save lands in the same interval.
var tl2390BuildHook func()

// userAssemblyCacheKeyForContent is the pure core of the key formula (tl2390):
// it hashes the exact raw bytes a build's template was made from, so key and
// template share one input snapshot by construction. No I/O — safe to call
// with already-consumed bytes. The home directory participates because L1
// semantics depend on home-scoped state (legacy migration markers, LKG
// snapshot location), matching userAssemblyCacheKey.
func userAssemblyCacheKeyForContent(userPath string, content []byte) string {
	digest := sha256.New()
	digest.Write([]byte(ReasonixHomeDir()))
	digest.Write([]byte{0})
	digest.Write([]byte(userPath))
	digest.Write([]byte{0})
	digest.Write(content)
	digest.Write([]byte{0})
	digest.Write([]byte(userAssemblyBuildIdentity()))
	digest.Write([]byte{0})
	fmt.Fprintf(digest, "%d/%d", userAssemblyDefaultStructureVersion, userAssemblyDiskFormatVersion)
	return hex.EncodeToString(digest.Sum(nil))
}

// tl2390TemplateReader wraps the user-config read so ONE pass feeds both
// consumers: the UTF-8 conversion goes into the template, the raw bytes become
// the key input. Byte-for-byte identical to mergeFileSnapshot's own read shape
// (os.ReadFile + DecodeToUTF8), so BOM/GB18030 files keep working: the cache
// key hashes the file's raw bytes exactly like userAssemblyCacheKey does.
func tl2390TemplateReader(sink *[]byte) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		*sink = raw
		return fileencoding.DecodeToUTF8(raw), nil
	}
}

// userAssemblyLkgTemplate builds the fallback body used when the user config
// fails to merge: built-in defaults (or the env-forced credentials store),
// to be overlaid by the last-known-good snapshot when one exists — never
// rewriting the broken original file (load.go LKG contract, tl1860 form).
func userAssemblyLkgTemplate(expansionEnv map[string]string) *Config {
	lkgCfg := Default()
	lkgCfg.setExpansionEnv(expansionEnv)
	if envMode := credentialsStoreModeFromEnv(); envMode != "" {
		lkgCfg.CredentialsStore = envMode
	}
	return lkgCfg
}
