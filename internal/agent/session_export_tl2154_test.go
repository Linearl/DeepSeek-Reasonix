package agent

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// tl2154 验收①/③：flat 会话（tl1227 迁移后一切现存会话的形态）必须能走通
// v1 导出。预存缺陷形态：恒拒 schema2 门让 doctor export 对一切会话报错——
// 本测试就是「门回归即红」的对偶（门若回来，这里 export 报错即红）。
func TestTl2154FlatSessionExportSucceeds(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "session.jsonl")
	s := NewSession("sys")
	s.Add(provider.Message{Role: provider.RoleUser, Content: "tl2154 flat hello"})
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "tl2154 flat reply"})
	if err := s.SaveSnapshot(src); err != nil {
		t.Fatalf("save flat session: %v", err)
	}
	dst := filepath.Join(dir, "export.jsonl")
	if err := ExportSessionSchemaOne(src, dst); err != nil {
		t.Fatalf("export must succeed on a flat (post-tl1227) session, got: %v", err)
	}
	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read export: %v", err)
	}
	out := string(b)
	if !strings.Contains(out, "tl2154 flat hello") || !strings.Contains(out, "tl2154 flat reply") {
		t.Fatalf("export must carry the full transcript head, got:\n%s", out)
	}
	if _, ok, err := LoadBranchMeta(dst); err != nil || !ok {
		t.Fatalf("export meta sidecar must load: ok=%v err=%v", ok, err)
	}
}

// tl2154 验收②：tl2152 剥摘要语义在导出级 E2E 对偶——canonical 权威摘要不进
// 导出（旧二进制会把它当用户原话渲染/搜索），被摘原文全量保留。tl2152 时代
// 只有 stripCanonicalSummariesForExport 单元直测（当时 E2E 被恒拒门挡死），
// 门退役后补齐导出级实证。
func TestTl2154ExportStripsCanonicalSummary(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "session.jsonl")
	s := NewSession("sys")
	s.Add(provider.Message{Role: provider.RoleUser, Content: "tl2154 original user text"})
	summary := formatSummaryMessageCovered(SummaryKindFull, "tl2154 canonical digest body", 1)
	if !canonicalSummaryIdentity(summary) {
		t.Fatal("fixture must satisfy the tl2152 identity judge (Origin==host AND 摘要身份)")
	}
	s.Add(summary)
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "tl2154 original assistant text"})
	if err := s.SaveSnapshot(src); err != nil {
		t.Fatalf("save flat session with canonical summary: %v", err)
	}
	dst := filepath.Join(dir, "export.jsonl")
	if err := ExportSessionSchemaOne(src, dst); err != nil {
		t.Fatalf("export: %v", err)
	}
	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read export: %v", err)
	}
	out := string(b)
	if strings.Contains(out, "tl2154 canonical digest body") {
		t.Fatalf("canonical summary must be stripped from export (tl2152):\n%s", out)
	}
	if !strings.Contains(out, "tl2154 original user text") || !strings.Contains(out, "tl2154 original assistant text") {
		t.Fatalf("original messages must survive the strip (原文全量保留):\n%s", out)
	}
}

// tl2154 验收③破坏即红（A 路线字面断言）：退役门的错误字面必须全仓清零且
// 不回归。任何 .go 文件重新写出门字面（ resurrect 门或新报错复用旧文案）
// 本测试即红——「上限+新增即红」防线。
func TestTl2154Schema2GateLiteralRetired(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	// 拼接构造目标字面：本文件自身也是断言扫描对象，源码里不得出现连续形态。
	const literal = "is not a schema-2 " + "session"
	// node_modules 在 wt 内是 junction（WalkDir 以 Lstat 语义视作 symlink），
	// 不跟随；其余生成物目录按名跳过。
	skipNames := map[string]bool{".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true}
	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Type()&fs.ModeSymlink != 0 {
				return fs.SkipDir
			}
			if skipNames[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if bytes.Contains(b, []byte(literal)) {
			return fmt.Errorf("tl2154 破坏即红: retired schema-2 gate literal resurfaced in %s", p)
		}
		return nil
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
}
