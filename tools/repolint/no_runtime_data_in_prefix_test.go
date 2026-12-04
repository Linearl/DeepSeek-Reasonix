// tl2025 §3 配套：防回流测试稿 —— 断言 REASONIX.md（cache-stable 前缀）不得再携带
// 运行时数据（预存红清单表）。落地位置建议：tools/repolint/ 或 internal/boot/ 任一
// 既有测试族内新增本文件（保持「规则+测试」双写形态）。
//
// 破坏即红：若有人把清单表格写回 REASONIX.md，本测试失败。

package main_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestReasonixPrefixCarriesNoRuntimeInventory(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "REASONIX.md"))
	if err != nil {
		t.Fatalf("read REASONIX.md: %v", err)
	}
	text := string(raw)

	// 1) 运行时清单的形态=Markdown 表格行带序号列（| 3 | `foo.test.ts` ...）。
	inventoryRow := regexp.MustCompile(`(?m)^\|\s*\d+\s*\|`)
	if hits := inventoryRow.FindAllString(text, -1); len(hits) > 0 {
		t.Errorf("REASONIX.md contains %d inventory-table rows; runtime data must live in scripts/known-failures.json, not the cache-stable prefix", len(hits))
	}

	// 2) 章节上限护栏：Pre-existing failures 节只允许方法论（指针行含 known-failures.json）。
	idx := strings.Index(text, "## Pre-existing failures")
	if idx < 0 {
		t.Fatal("section '## Pre-existing failures' disappeared — update this test to match the new layout")
	}
	section := text[idx:]
	if next := strings.Index(section[1:], "\n## "); next >= 0 {
		section = section[:next+1]
	}
	if len(section) > 4000 {
		t.Errorf("Pre-existing failures section is %d bytes (>4000) — inventory likely re-entered the prefix", len(section))
	}
	if !strings.Contains(section, "known-failures.json") {
		t.Error("Pre-existing failures section lost its pointer to scripts/known-failures.json")
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(dir, "REASONIX.md")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("REASONIX.md not found above cwd")
	return ""
}
