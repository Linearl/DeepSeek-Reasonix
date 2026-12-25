//go:build ignore

// Run from the repository root: go run scripts/generate-injection-visibility.go
//
// tl2508：把系统注入消息可见性 SSOT（internal/injectionvisibility/rules.json）
// 字节级复制为桌面前端生成件（desktop/frontend/src/lib/
// injectionVisibility.generated.json）。前端折叠分类器消费生成件；字节相等由
// internal/injectionvisibility TestFrontendGeneratedCopyMatchesCanonical 钉死，
// 任何一侧漂移即红。GC 内嵌副本同样以本文件为源（见包注释的 GC 契约）。
package main

import (
	"os"
)

func main() {
	data, err := os.ReadFile("internal/injectionvisibility/rules.json")
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile("desktop/frontend/src/lib/injectionVisibility.generated.json", data, 0o644); err != nil {
		panic(err)
	}
}
