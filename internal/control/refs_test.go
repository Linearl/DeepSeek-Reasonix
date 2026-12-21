package control

import (
	"context"
	"html"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/memory"
)

func TestResolveRefsInjectsOnlyNewNestedInstructionsOnce(t *testing.T) {
	root := t.TempDir()
	service := filepath.Join(root, "services", "api")
	sibling := filepath.Join(root, "services", "web")
	for _, dir := range []string{service, sibling} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(root, "AGENTS.md"):             "ROOT RULE",
		filepath.Join(root, "services", "AGENTS.md"): "SERVICES RULE",
		filepath.Join(service, "AGENTS.md"):          "API RULE",
		filepath.Join(sibling, "AGENTS.md"):          "WEB RULE",
		filepath.Join(service, "handler.go"):         "package api",
		filepath.Join(service, "handler_test.go"):    "package api",
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	c := New(Options{WorkspaceRoot: root, Memory: memory.Load(memory.Options{CWD: root})})
	block, errs := c.ResolveRefs(context.Background(), "review @services/api/handler.go and @services/api/handler_test.go")
	if len(errs) != 0 {
		t.Fatalf("ResolveRefs errors = %v", errs)
	}
	for _, want := range []string{"<path-instructions", "SERVICES RULE", "API RULE", "package api"} {
		if !strings.Contains(block, want) {
			t.Fatalf("resolved block missing %q:\n%s", want, block)
		}
	}
	for _, unwanted := range []string{"ROOT RULE", "WEB RULE"} {
		if strings.Contains(block, unwanted) {
			t.Fatalf("resolved block included %q outside the nested delta:\n%s", unwanted, block)
		}
	}
	if strings.Count(block, "SERVICES RULE") != 1 || strings.Count(block, "API RULE") != 1 {
		t.Fatalf("nested instructions were duplicated across refs:\n%s", block)
	}
}

func TestFileRefLine(t *testing.T) {
	dir := t.TempDir()
	pdf := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(pdf, []byte("%PDF-1.4 fake"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got, ok := FileRefLine("  " + pdf + "  "); !ok || got != "@"+pdf {
		t.Fatalf("FileRefLine(existing) = %q, %v", got, ok)
	}
	if got, ok := FileRefLine(`"` + pdf + `"`); !ok || got != "@"+pdf {
		t.Fatalf("FileRefLine(quoted) = %q, %v", got, ok)
	}
	if _, ok := FileRefLine("/compact"); ok {
		t.Fatal("a slash command must not resolve as a file ref")
	}
	if _, ok := FileRefLine(dir); ok {
		t.Fatal("a directory must not resolve as a file ref")
	}
	if _, ok := FileRefLine(""); ok {
		t.Fatal("empty must not resolve as a file ref")
	}

	spaced := filepath.Join(dir, "report 2026.pdf")
	if err := os.WriteFile(spaced, []byte("%PDF-1.4 fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := FileRefLine(spaced); !ok || got != "@"+EscapeRefPath(spaced) {
		t.Fatalf("FileRefLine(spaced) = %q, %v; want escaped ref", got, ok)
	}
}

func TestEscapeRefPathRoundTrip(t *testing.T) {
	cases := []struct{ in, escaped string }{
		{"plain.txt", "plain.txt"},
		{"my file.txt", `my\ file.txt`},
		{"a\tb.txt", "a\\\tb.txt"},
		{`C:\dir\file.png`, `C:\dir\file.png`},
	}
	for _, c := range cases {
		if got := EscapeRefPath(c.in); got != c.escaped {
			t.Errorf("EscapeRefPath(%q) = %q, want %q", c.in, got, c.escaped)
		}
		if got := UnescapeRefPath(c.escaped); got != c.in {
			t.Errorf("UnescapeRefPath(%q) = %q, want %q", c.escaped, got, c.in)
		}
	}
}

// TestDetectRefsEscapedSpacePath closes the loop pastedFileRef and completion
// rely on: an @token with escaped spaces resolves to the real workspace file.
func TestDetectRefsEscapedSpacePath(t *testing.T) {
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "my file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	refs := (&Controller{workspaceRoot: workspace}).detectRefs(`see @my\ file.txt after`)
	if len(refs) != 1 || refs[0].kind != refFile || refs[0].path != "my file.txt" {
		t.Fatalf("refs = %+v, want one file ref for \"my file.txt\"", refs)
	}
}

func TestSlashCodeCommentLine(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{"// explain this", true},
		{"  /* explain this */", true},
		{"/**\n * explain this\n */", true},
		{"/compact", false},
		{"/mcp__server__prompt", false},
		{"/missing/Foo.kt:12: error", false},
		{"hello", false},
	}
	for _, c := range cases {
		if got := SlashCodeCommentLine(c.line); got != c.want {
			t.Errorf("SlashCodeCommentLine(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}

func TestParseRefTokens(t *testing.T) {
	cases := []struct {
		line string
		want []string
	}{
		{"see @docs:doc://x and @src/main.go", []string{"docs:doc://x", "src/main.go"}},
		{"trailing @file.go.", []string{"file.go"}},
		{"dedup @a @a", []string{"a"}},
		{"no refs here", nil},
		{"email a@b.com keeps token", []string{"b.com"}},
		{`open @docs/my\ file.md now`, []string{"docs/my file.md"}},
		{`trailing @my\ file.md.`, []string{"my file.md"}},
		{`win @C:\dir\shot.png ok`, []string{`C:\dir\shot.png`}},
		{`unescaped @my file.md`, []string{"my"}},
	}
	for _, c := range cases {
		got := parseRefTokens(c.line)
		if len(got) == 0 && len(c.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("parseRefTokens(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}

// TestParseRefTokensNoHitOnEncodedEntryLines（tl2409 批 A · A27 前段对偶）：
// 组装侧对自动生成字段做 @ 可逆编码（半角 @ → 字面量反斜杠+u0040 六字符）
// 后，条目行经 parseRefTokens 逐字符扫描不得产出任何文件引用 token——后端
// 不会把标题/路径里的 @ 当读取请求去读盘。编码不变量：编码后不含半角 @。
// 注意 Go 源码里 "\\u0040" 的字符串值才是字面量 \u0040 六字符（"\u0040"
// 会被编译成 '@' 本身，正是编码要规避的形态）。
func TestParseRefTokensNoHitOnEncodedEntryLines(t *testing.T) {
	lines := []string{
		"{1} [会话指针] 会话「标题含\\u0040fixture.txt」（contact_id: sc_1; topic_id: topic_1）",
		`{2} 项目 D:\1.workspace\proj\u0040scope\pkg（D:\1.workspace\proj\u0040scope\pkg）`,
		"{3} 项目 Global 的分组「1.\\u0040常用」",
		"正文里手写的邮箱 someone\\u0040example.com 保持编码形态",
	}
	for _, line := range lines {
		if strings.Contains(line, "@") {
			t.Fatalf("encoded entry line must not contain a half-width @: %q", line)
		}
		if got := parseRefTokens(line); len(got) != 0 {
			t.Errorf("parseRefTokens(%q) = %v, want no ref tokens", line, got)
		}
	}
	// 对照：未编码的真 @ 仍按既有语法产出 token（后端解析器行为零改动）。
	if got := parseRefTokens(`{9} 项目 D:\x（D:\x） 附带 @real.txt`); !reflect.DeepEqual(got, []string{"real.txt"}) {
		t.Errorf("parseRefTokens on unencoded @ must keep existing grammar, got %v", got)
	}
}

func TestClassifyRef(t *testing.T) {
	known := map[string]bool{"docs": true}
	files := map[string]bool{
		"src/main.go": true,
		"README.md":   true,
		".reasonix/attachments/clipboard-20260601-010203.000000.png": true,
		".reasonix/attachments/clipboard-20260601-010203.000000.yml": true,
		".reasonix/attachments/clipboard-20260601-010203.000000.zip": true,
	}
	exists := func(p string) bool { return files[p] }

	cases := []struct {
		token   string
		wantOK  bool
		wantKnd refKind
	}{
		{"docs:doc://style", true, refResource}, // known server + uri
		{"src/main.go", true, refFile},          // existing file
		{"README.md", true, refFile},            // existing file
		{".reasonix/attachments/clipboard-20260601-010203.000000.png", true, refImage},
		{".reasonix/attachments/clipboard-20260601-010203.000000.yml", true, refFile},
		{".reasonix/attachments/clipboard-20260601-010203.000000.zip", true, refFile},
		{"ghost:issue://1", false, 0}, // unknown server, no such file
		{"missing.go", false, 0},      // nonexistent path → not a ref
		{"docs:", false, 0},           // empty uri → not a resource, no file
	}
	for _, c := range cases {
		r, ok := classifyRef(c.token, known, exists)
		if ok != c.wantOK {
			t.Errorf("classifyRef(%q) ok = %v, want %v", c.token, ok, c.wantOK)
			continue
		}
		if ok && r.kind != c.wantKnd {
			t.Errorf("classifyRef(%q) kind = %v, want %v", c.token, r.kind, c.wantKnd)
		}
	}
}

func TestResolveRefsAttachmentKinds(t *testing.T) {
	temp := t.TempDir()
	attachmentsDir := filepath.Join(temp, ".reasonix", "attachments")
	if err := os.MkdirAll(attachmentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ymlRef := filepath.ToSlash(".reasonix/attachments/config.yml")
	zipRef := filepath.ToSlash(".reasonix/attachments/archive.zip")
	pngRef := filepath.ToSlash(".reasonix/attachments/shot.png")
	if err := os.WriteFile(filepath.Join(temp, filepath.FromSlash(ymlRef)), []byte("name: reasonix\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(temp, filepath.FromSlash(zipRef)), []byte{'P', 'K', 0x03, 0x04, 0x00}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(temp, filepath.FromSlash(pngRef)), []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldCwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(temp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldCwd); err != nil {
			t.Error(err)
		}
	})

	line := "check @" + ymlRef + " @" + zipRef + " @" + pngRef
	// Pin the vision switch instead of letting a zero-value Controller resolve it from the
	// machine's own config: the note text below asserts the text-only wording, and which
	// branch runs must not depend on whichever model this checkout happens to default to.
	visionOff := false
	block, errs := (&Controller{frozenImageInput: &visionOff}).ResolveRefs(context.Background(), line)
	if len(errs) != 0 {
		t.Fatalf("ResolveRefs errors = %v", errs)
	}
	if !strings.Contains(block, `<file path="`+ymlRef+`">`) || !strings.Contains(block, "name: reasonix") {
		t.Fatalf("expected yml attachment to resolve as file content, got: %s", block)
	}
	if !strings.Contains(block, `<file path="`+zipRef+`">`) || !strings.Contains(block, "[binary file "+zipRef) {
		t.Fatalf("expected zip attachment to resolve as binary file note, got: %s", block)
	}
	if !strings.Contains(block, `<image path="`+pngRef+`">`) {
		t.Fatalf("expected png attachment to resolve as image block, got: %s", block)
	}
	if !strings.Contains(block, "OCR/image/vision tool") || !strings.Contains(block, "image bytes are not inlined") {
		t.Fatalf("expected image attachment note to mention tool-readable path without inlined bytes, got: %s", block)
	}
}

func TestReadFileRef(t *testing.T) {
	dir := t.TempDir()

	textPath := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(textPath, []byte("line one\nline two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(dir, "blob.bin")
	if err := os.WriteFile(binPath, []byte{'a', 0x00, 'b'}, 0o644); err != nil {
		t.Fatal(err)
	}
	bigPath := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(bigPath, []byte(strings.Repeat("a", maxFileRefBytes+100)), 0o644); err != nil {
		t.Fatal(err)
	}
	imagePath := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(imagePath, []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Text file: content verbatim, not a directory.
	if got, isDir, err := readFileRef(textPath, ""); err != nil || isDir || got != "line one\nline two\n" {
		t.Errorf("text file = (%q, %v, %v)", got, isDir, err)
	}

	// Binary file: noted, not dumped.
	if got, _, err := readFileRef(binPath, ""); err != nil || !strings.Contains(got, "binary file") {
		t.Errorf("binary file = (%q, %v), want a binary note", got, err)
	}

	// Image file: identified as image-specific guidance, not generic binary.
	if got, _, err := readFileRef(imagePath, ""); err != nil || !strings.Contains(got, "image file") {
		t.Errorf("image file = (%q, %v), want an image note", got, err)
	}
	if got, _, err := readFileRef(imagePath, ""); err != nil || !strings.Contains(got, "not sent as direct model image input") || !strings.Contains(got, "OCR/image/vision tool") {
		t.Errorf("unscoped image file = (%q, %v), want a non-attached image note", got, err)
	}

	// Large file: truncated with a marker.
	if got, _, err := readFileRef(bigPath, ""); err != nil || !strings.Contains(got, "truncated") {
		t.Errorf("big file should be truncated, got len=%d err=%v", len(got), err)
	}

	// Directory: recursive listing with relative paths including a trailing slash for subdirs.
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "nested.txt"), []byte("nested"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "node_modules", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "node_modules", "pkg", "noise.js"), []byte("noise"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, isDir, err := readFileRef(dir, "")
	if err != nil || !isDir {
		t.Fatalf("dir = (isDir=%v, err=%v)", isDir, err)
	}
	if !strings.Contains(got, "directory listing only") || !strings.Contains(got, "file contents are not inlined") {
		t.Errorf("dir listing = %q, want a directory reference note", got)
	}
	if !strings.Contains(got, "hello.txt") || !strings.Contains(got, "sub/") || !strings.Contains(got, "sub/nested.txt") {
		t.Errorf("dir listing = %q, want hello.txt, sub/, and sub/nested.txt", got)
	}
	if strings.Contains(got, "node_modules") || strings.Contains(got, "noise.js") {
		t.Errorf("dir listing = %q, want generated/vendor directories skipped", got)
	}

	// Missing path: error.
	if _, _, err := readFileRef(filepath.Join(dir, "nope"), ""); err == nil {
		t.Error("missing path should error")
	}
}

func TestReadFileRefPDFExtraction(t *testing.T) {
	dir := t.TempDir()
	pdfPath := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4 fake"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldExtract := extractPDFText
	t.Cleanup(func() { extractPDFText = oldExtract })

	extractPDFText = func(path string) (pdfExtractResult, error) {
		if path != pdfPath {
			t.Fatalf("extract path = %q, want %q", path, pdfPath)
		}
		return pdfExtractResult{text: "Quarterly results\nRevenue up", tool: "test-extractor"}, nil
	}
	got, isDir, err := readFileRef(pdfPath, "")
	if err != nil || isDir {
		t.Fatalf("pdf text = (isDir=%v, err=%v)", isDir, err)
	}
	if !strings.Contains(got, "PDF text extracted") || !strings.Contains(got, "Revenue up") {
		t.Fatalf("pdf text extraction missing from output: %s", got)
	}

	extractPDFText = func(string) (pdfExtractResult, error) {
		return pdfExtractResult{text: "   ", tool: "test-extractor"}, nil
	}
	got, _, err = readFileRef(pdfPath, "")
	if err != nil {
		t.Fatalf("empty pdf text err = %v", err)
	}
	if !strings.Contains(got, "no extractable text") || !strings.Contains(got, "OCR") {
		t.Fatalf("empty pdf should ask for OCR, got: %s", got)
	}

	extractPDFText = func(string) (pdfExtractResult, error) {
		return pdfExtractResult{}, os.ErrNotExist
	}
	got, _, err = readFileRef(pdfPath, "")
	if err != nil {
		t.Fatalf("failed pdf text err = %v", err)
	}
	if !strings.Contains(got, "text extraction unavailable") || !strings.Contains(got, "multimodal/vision") {
		t.Fatalf("failed pdf should mention OCR/vision fallback, got: %s", got)
	}
}

func TestRunPDFTextCommandCapsStderr(t *testing.T) {
	t.Setenv("GO_WANT_PDF_STDERR_HELPER", "1")

	_, _, err := runPDFTextCommand(os.Args[0], []string{"-test.run=TestPDFStderrHelperProcess", "--"})
	if err == nil {
		t.Fatal("expected helper command to fail")
	}
	msg := err.Error()
	if !strings.Contains(msg, "truncated") {
		t.Fatalf("expected stderr truncation marker, got: %q", msg)
	}
	if len(msg) > maxFileRefBytes+1024 {
		t.Fatalf("stderr error grew too large: len=%d", len(msg))
	}
}

func TestPDFStderrHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_PDF_STDERR_HELPER") != "1" {
		return
	}
	_, _ = os.Stderr.WriteString(strings.Repeat("x", maxFileRefBytes+4096))
	os.Exit(7)
}

func TestResolveBareNamesDuplicates(t *testing.T) {
	temp := t.TempDir()

	if err := os.MkdirAll(filepath.Join(temp, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(temp, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(temp, "c"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(temp, "a", "helper.go"), []byte("package a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(temp, "b", "helper.go"), []byte("package b"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(temp, "c", "main.go"), []byte("package c"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldCwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(temp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldCwd); err != nil {
			t.Error(err)
		}
	})

	refs := []ref{
		{kind: refFile, raw: "helper.go"},
		{kind: refFile, raw: "main.go"},
	}

	resolved := resolveBareNames(refs, "")

	if len(resolved) != 2 {
		t.Fatalf("expected 2 resolved refs, got %d", len(resolved))
	}

	helperRef := resolved[0]
	mainRef := resolved[1]

	if helperRef.path != "a/helper.go" && helperRef.path != "b/helper.go" {
		t.Errorf("expected helper.go path to be a/helper.go or b/helper.go, got %q", helperRef.path)
	}
	if mainRef.path != "c/main.go" {
		t.Errorf("expected main.go path to be c/main.go, got %q", mainRef.path)
	}
}

func TestReadFileRefWithBaseDir(t *testing.T) {
	base := t.TempDir()
	sub := filepath.Join(base, "proj")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "hello.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Relative path "proj/hello.txt" resolves via baseDir when not in CWD.
	got, isDir, err := readFileRef("proj/hello.txt", base)
	if err != nil {
		t.Fatalf("readFileRef with baseDir: %v", err)
	}
	if isDir {
		t.Error("expected file, not directory")
	}
	if got != "hello" {
		t.Errorf("got %q, want %q", got, "hello")
	}

	// Empty baseDir falls back to direct path (absolute).
	got2, _, err2 := readFileRef(filepath.Join(sub, "hello.txt"), "")
	if err2 != nil {
		t.Fatalf("readFileRef with empty baseDir: %v", err2)
	}
	if got2 != "hello" {
		t.Errorf("got %q, want %q", got2, "hello")
	}

	if err := os.MkdirAll(filepath.Join(sub, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "src", "main.go"), []byte("package main"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sub, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "dist", "bundle.js"), []byte("generated"), 0o644); err != nil {
		t.Fatal(err)
	}
	gotDir, isDir, err := readFileRef("proj", base)
	if err != nil || !isDir {
		t.Fatalf("readFileRef scoped dir = (isDir=%v, err=%v)", isDir, err)
	}
	if !strings.Contains(gotDir, "directory listing only") || !strings.Contains(gotDir, "src/") || !strings.Contains(gotDir, "src/main.go") {
		t.Fatalf("scoped dir listing missing contract or nested file:\n%s", gotDir)
	}
	if strings.Contains(gotDir, "dist/") || strings.Contains(gotDir, "bundle.js") {
		t.Fatalf("scoped dir listing should skip generated dirs:\n%s", gotDir)
	}
}

func TestResolveBareNamesWithWorkspaceRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "main.go"), []byte("package main"), 0o644); err != nil {
		t.Fatal(err)
	}

	refs := []ref{{kind: refFile, raw: "main.go"}}
	resolved := resolveBareNames(refs, root)

	if len(resolved) != 1 {
		t.Fatalf("expected 1 ref, got %d", len(resolved))
	}
	if resolved[0].path != "src/main.go" {
		t.Errorf("expected src/main.go, got %q", resolved[0].path)
	}
}

func TestResolveBareNamesSkipsAlreadyResolvedRefs(t *testing.T) {
	refs := []ref{{kind: refFile, raw: "main.go", path: "main.go"}}

	resolved := resolveBareNames(refs, t.TempDir())

	if len(resolved) != 1 {
		t.Fatalf("expected 1 ref, got %d", len(resolved))
	}
	if resolved[0].path != "main.go" {
		t.Fatalf("already resolved ref path = %q, want main.go", resolved[0].path)
	}
}

func TestResolveBareNamesWithWorkspaceRootStoresRootFilePath(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main"), 0o644); err != nil {
		t.Fatal(err)
	}

	refs := []ref{{kind: refFile, raw: "main.go"}}
	resolved := resolveBareNames(refs, root)

	if len(resolved) != 1 {
		t.Fatalf("expected 1 ref, got %d", len(resolved))
	}
	if resolved[0].path != "main.go" {
		t.Fatalf("root workspace ref path = %q, want main.go", resolved[0].path)
	}
}

func TestResolveBareNamesRejectsUnsafeBareNames(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "safe.txt"), []byte("safe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bad..name.txt"), []byte("unsafe"), 0o644); err != nil {
		t.Fatal(err)
	}

	refs := []ref{
		{kind: refFile, raw: "safe.txt"},
		{kind: refFile, raw: "bad..name.txt"},
		{kind: refFile, raw: ".."},
	}
	resolved := resolveBareNames(refs, root)

	if resolved[0].path != "safe.txt" {
		t.Fatalf("safe bare name path = %q, want safe.txt", resolved[0].path)
	}
	if resolved[1].path != "" {
		t.Fatalf("unsafe bare name should stay unresolved, got %q", resolved[1].path)
	}
	if resolved[2].path != "" {
		t.Fatalf("parent-dir bare name should stay unresolved, got %q", resolved[2].path)
	}
}

func TestResolveAbsRef(t *testing.T) {
	temp := t.TempDir()

	_, _, ok := resolveAbsRef("foo.txt", "")
	if !ok {
		t.Errorf("empty base: expected ok=true with CLI fallback")
	}

	absInBase := filepath.Join(temp, "foo.txt")
	absPath, absBase, ok := resolveAbsRef(absInBase, temp)
	if !ok || absPath != absInBase || absBase != temp {
		t.Errorf("absolute path under base: got (%q, %q, %v), want (%q, %q, true)", absPath, absBase, ok, absInBase, temp)
	}

	if _, _, ok := resolveAbsRef(filepath.Join(temp, "..", "outside.txt"), temp); ok {
		t.Errorf("absolute path outside base should be rejected")
	}

	want := filepath.Join(temp, "sub", "file.txt")
	absPath, absBase, ok = resolveAbsRef(filepath.Join("sub", "file.txt"), temp)
	if !ok || absPath != want || absBase != temp {
		t.Errorf("relative in base: got (%q, %q, %v), want (%q, %q, true)", absPath, absBase, ok, want, temp)
	}

	if _, _, ok := resolveAbsRef(".."+string(filepath.Separator)+"outside.txt", temp); ok {
		t.Errorf("path traversal should be rejected")
	}
	if _, _, ok := resolveAbsRef("sub/../../escape.txt", temp); ok {
		t.Errorf("path traversal should be rejected")
	}
}

func TestReadFileRefBlocksPathTraversal(t *testing.T) {
	temp := t.TempDir()
	if err := os.WriteFile(filepath.Join(temp, "safe.txt"), []byte("safe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(temp, "..", "outside.txt"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(filepath.Join(temp, "..", "outside.txt")) })

	if _, isDir, err := readFileRef(".."+string(filepath.Separator)+"outside.txt", temp); err == nil {
		t.Errorf("expected traversal to fail, got isDir=%v err=%v", isDir, err)
	}
}

func TestDetectRefsUsesWorkspaceRootNotProcessCWD(t *testing.T) {
	cwd := t.TempDir()
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "cwd-only.txt"), []byte("wrong"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "workspace.txt"), []byte("right"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldCwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldCwd); err != nil {
			t.Error(err)
		}
	})

	refs := (&Controller{workspaceRoot: workspace}).detectRefs("see @cwd-only.txt and @workspace.txt")
	if len(refs) != 1 || refs[0].raw != "workspace.txt" {
		t.Fatalf("detectRefs should only see workspace files, got %+v", refs)
	}

	block, errs := (&Controller{workspaceRoot: workspace}).ResolveRefs(context.Background(), "see @cwd-only.txt")
	if block != "" || len(errs) != 0 {
		t.Fatalf("cwd-only file should not be treated as a ref, block=%q errs=%v", block, errs)
	}
}

// tl2214 revised contract: a hand-typed absolute path (the drop-to-authorize
// registration system serves the @-menu token surface, not pasted paths)
// resolves on the scoped/HTTP surface like anywhere else. The boundary that
// REMAINS is the opaque external-folder token form: an unregistered
// __reasonix_external_folder token must not resolve.
func TestScopedRefsResolveHandTypedAbsolutePathsButNotUnregisteredTokens(t *testing.T) {
	workspace := t.TempDir()
	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, "outside.txt"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}

	c := &Controller{workspaceRoot: workspace}

	// Hand-typed absolute dir path resolves (tl2214).
	block, errs := c.ResolveScopedRefs(context.Background(), "see @"+external)
	if len(errs) != 0 || !strings.Contains(block, "outside.txt") {
		t.Fatalf("hand-typed external dir should resolve under tl2214, block=%q errs=%v", block, errs)
	}

	// Unregistered opaque external-folder token stays unresolved.
	unregistered := externalFolderRefPrefix + "/deadbeefdeadbeef/somewhere"
	tokenBlock, tokenErrs := c.ResolveScopedRefs(context.Background(), "see @"+unregistered)
	if tokenBlock != "" || len(tokenErrs) != 0 {
		t.Fatalf("unregistered external-folder token should not resolve, block=%q errs=%v", tokenBlock, tokenErrs)
	}
}

func TestRegisterExternalFolderRefResolvesScopedDir(t *testing.T) {
	workspace := t.TempDir()
	parent := t.TempDir()
	external := filepath.Join(parent, "Folder With Spaces")
	if err := os.MkdirAll(filepath.Join(external, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, "sub", "outside.txt"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	expectedExternal := external
	if resolved, err := filepath.EvalSymlinks(external); err == nil {
		expectedExternal = resolved
	}
	expectedDisplayPath := filepath.ToSlash(expectedExternal)

	registrar := &recordingExternalFolderToolRefs{}
	c := &Controller{workspaceRoot: workspace, externalFolderToolRefs: registrar}
	token, displayPath, err := c.RegisterExternalFolderRef(external)
	if err != nil {
		t.Fatalf("RegisterExternalFolderRef: %v", err)
	}
	if registrar.token != token || registrar.root != expectedExternal {
		t.Fatalf("tool read root registration = (%q, %q), want (%q, %q)", registrar.token, registrar.root, token, expectedExternal)
	}
	if strings.ContainsAny(token, " \t\r\n") {
		t.Fatalf("external folder token must be whitespace-free, got %q", token)
	}
	if displayPath != expectedDisplayPath {
		t.Fatalf("display path = %q, want %q", displayPath, expectedDisplayPath)
	}

	refs := c.detectRefs("see @" + token + "/")
	if len(refs) != 1 {
		t.Fatalf("detectRefs registered external folder = %+v, want 1 ref", refs)
	}
	if refs[0].path != "." || refs[0].baseDir != expectedExternal || refs[0].displayPath != expectedDisplayPath {
		t.Fatalf("external ref = %+v, want path '.' baseDir/displayPath for external folder", refs[0])
	}

	block, errs := c.ResolveScopedRefs(context.Background(), "see @"+token+"/")
	if len(errs) != 0 {
		t.Fatalf("ResolveScopedRefs errors = %v", errs)
	}
	if !strings.Contains(block, `<dir path="`+expectedDisplayPath+`">`) ||
		!strings.Contains(block, "directory listing only") ||
		!strings.Contains(block, "sub/") ||
		!strings.Contains(block, "sub/outside.txt") {
		t.Fatalf("registered external folder should resolve as a dir listing:\n%s", block)
	}

	block, errs = c.ResolveScopedRefs(context.Background(), "read @"+token+"/sub/outside.txt")
	if len(errs) != 0 {
		t.Fatalf("ResolveScopedRefs child errors = %v", errs)
	}
	if !strings.Contains(block, `<file path="`+expectedDisplayPath+`/sub/outside.txt">`) ||
		!strings.Contains(block, "outside") {
		t.Fatalf("registered external child should resolve as file content:\n%s", block)
	}

	block, errs = c.ResolveScopedRefs(context.Background(), "escape @"+token+"/../secret.txt")
	if block != "" || len(errs) != 0 {
		t.Fatalf("external folder ref must not resolve escaping subpaths, block=%q errs=%v", block, errs)
	}
}

type recordingExternalFolderToolRefs struct {
	token string
	root  string
}

func (r *recordingExternalFolderToolRefs) RegisterReadRoot(token, root string) {
	r.token = token
	r.root = root
}

func TestExternalFolderRefListAndSearch(t *testing.T) {
	parent := t.TempDir()
	external := filepath.Join(parent, "Folder With Spaces")
	if err := os.MkdirAll(filepath.Join(external, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, "src", "outside.txt"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(external, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, "node_modules", "outside.txt"), []byte("noise"), 0o644); err != nil {
		t.Fatal(err)
	}
	expectedExternal := external
	if resolved, err := filepath.EvalSymlinks(external); err == nil {
		expectedExternal = resolved
	}
	expectedDisplayPath := filepath.ToSlash(expectedExternal)

	c := &Controller{}
	token, _, err := c.RegisterExternalFolderRef(external)
	if err != nil {
		t.Fatalf("RegisterExternalFolderRef: %v", err)
	}

	rootEntries, handled := c.ListExternalFolderRefDir(token + "/")
	if !handled {
		t.Fatal("ListExternalFolderRefDir should handle the registered root token")
	}
	if len(rootEntries) != 1 || rootEntries[0].Name != "src" || !rootEntries[0].IsDir {
		t.Fatalf("root entries = %+v, want src/ and skipped node_modules", rootEntries)
	}

	srcEntries, handled := c.ListExternalFolderRefDir(token + "/src/")
	if !handled {
		t.Fatal("ListExternalFolderRefDir should handle registered child dirs")
	}
	if len(srcEntries) != 1 ||
		srcEntries[0].Name != "outside.txt" ||
		srcEntries[0].Path != token+"/src/outside.txt" ||
		srcEntries[0].DisplayPath != expectedDisplayPath+"/src/outside.txt" {
		t.Fatalf("src entries = %+v, want outside.txt token/display path", srcEntries)
	}

	results := c.SearchExternalFolderRefs("outside", 10)
	if len(results) != 1 ||
		results[0].Path != token+"/src/outside.txt" ||
		results[0].DisplayName != "Folder With Spaces/src/outside.txt" ||
		results[0].DisplayPath != expectedDisplayPath+"/src/outside.txt" {
		t.Fatalf("search results = %+v, want external outside.txt with token and display paths", results)
	}
}

func TestResolveRefsWithWorkspaceRootStoresRelativePath(t *testing.T) {
	workspace := t.TempDir()
	absPath := filepath.Join(workspace, "docs", "note.txt")
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(absPath, []byte("workspace note"), 0o644); err != nil {
		t.Fatal(err)
	}

	c := &Controller{workspaceRoot: workspace}
	refs := c.detectRefs("see @" + absPath)
	if len(refs) != 1 {
		t.Fatalf("detectRefs absolute workspace path = %+v, want 1 ref", refs)
	}
	if refs[0].path != "docs/note.txt" {
		t.Fatalf("ref path = %q, want workspace-relative path", refs[0].path)
	}
	block, errs := c.ResolveRefs(context.Background(), "see @"+absPath)
	if len(errs) != 0 {
		t.Fatalf("ResolveRefs errors = %v", errs)
	}
	if !strings.Contains(block, `<file path="docs/note.txt">`) || !strings.Contains(block, "workspace note") {
		t.Fatalf("ResolveRefs block did not use relative workspace path:\n%s", block)
	}
}

func TestWorkspaceImageRefsAlsoAttachAsModelImages(t *testing.T) {
	workspace := t.TempDir()
	diagram := filepath.Join(workspace, "docs", "diagram.png")
	if err := os.MkdirAll(filepath.Dir(diagram), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(diagram, []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	attachment := filepath.Join(workspace, ".reasonix", "attachments", "shot.png")
	if err := os.MkdirAll(filepath.Dir(attachment), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(attachment, []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	writeVisionTestConfig(t, workspace)
	c := &Controller{workspaceRoot: workspace, modelRef: "custom/vision-pro"}
	refs := c.detectRefs("see @" + diagram + " @" + attachment)
	if len(refs) != 2 {
		t.Fatalf("detectRefs = %+v, want two refs", refs)
	}
	if refs[0].kind != refFile || refs[0].path != "docs/diagram.png" {
		t.Fatalf("workspace png ref = %+v, want file ref", refs[0])
	}
	if refs[1].kind != refImage || refs[1].path != ".reasonix/attachments/shot.png" {
		t.Fatalf("attachment png ref = %+v, want image attachment ref", refs[1])
	}

	block, errs := c.ResolveRefs(context.Background(), "see @"+diagram)
	if len(errs) != 0 {
		t.Fatalf("ResolveRefs errors = %v", errs)
	}
	if !strings.Contains(block, `<file path="docs/diagram.png">`) || !strings.Contains(block, "attached as visual input") || strings.Contains(block, "OCR/image/vision tool") {
		t.Fatalf("workspace png on a vision model should ask the model to look at the image, not OCR it:\n%s", block)
	}
	if urls := c.inputImages("see @" + diagram); len(urls) != 1 || !strings.HasPrefix(urls[0], "data:image/png;base64,") {
		t.Fatalf("workspace png inputImages = %v, want one png data URL", urls)
	}
}

func TestResolveRefsWithoutWorkspaceDoesNotClaimImageAttachment(t *testing.T) {
	dir := t.TempDir()
	imagePath := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(imagePath, []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	block, errs := New(Options{}).ResolveRefs(context.Background(), "see @"+imagePath)
	if len(errs) != 0 {
		t.Fatalf("ResolveRefs errors = %v", errs)
	}
	if !strings.Contains(block, "not sent as direct model image input") || !strings.Contains(block, "OCR/image/vision tool") {
		t.Fatalf("unscoped image ref should not claim model image attachment:\n%s", block)
	}
}

func TestReadFileRefPDFExtractionWithBaseDirUsesAbsPath(t *testing.T) {
	base := t.TempDir()
	pdfPath := filepath.Join(base, "docs", "report.pdf")
	if err := os.MkdirAll(filepath.Dir(pdfPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4 fake"), 0o644); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	oldCwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(outside); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldCwd); err != nil {
			t.Error(err)
		}
	})

	oldExtract := extractPDFText
	t.Cleanup(func() { extractPDFText = oldExtract })
	extractPDFText = func(path string) (pdfExtractResult, error) {
		if path != pdfPath {
			t.Fatalf("extract path = %q, want %q", path, pdfPath)
		}
		return pdfExtractResult{text: "workspace pdf", tool: "test-extractor"}, nil
	}

	got, isDir, err := readFileRef("docs/report.pdf", base)
	if err != nil || isDir {
		t.Fatalf("scoped pdf = (isDir=%v, err=%v)", isDir, err)
	}
	if !strings.Contains(got, "workspace pdf") {
		t.Fatalf("scoped pdf extraction missing text: %s", got)
	}
}

// tl1857 (CodeQL go/unsafe-quoting #337-#340): ref context attributes wrap a
// user-controlled @ path in manual double quotes. refAttrValue must keep such
// an attribute unbreakable — no raw '"' may survive in its output — while
// remaining a byte-level no-op over html.EscapeString (the behavior contract
// the 4 video-attr call sites rely on). A filename containing a raw quote
// cannot be created on Windows filesystems, so the probe is helper-level with
// a constructed path rather than a ResolveRefs fixture.
func TestRefAttrValueKeepsQuotedAttributeUnbreakable(t *testing.T) {
	for _, path := range []string{
		`videos/"cut".mp4`,
		`plain.mp4`,
		`C:\temp\reel & <b>tags</b> 'quote'.mp4`,
		`"leading and trailing quotes"`,
	} {
		got := refAttrValue(path)
		if got != html.EscapeString(path) {
			t.Fatalf("refAttrValue(%q) = %q, want html.EscapeString output %q (no-op contract broken)", path, got, html.EscapeString(path))
		}
		attr := `path="` + got + `"`
		if n := strings.Count(attr, `"`); n != 2 {
			t.Fatalf("attribute for %q broke out of its quotes (%d quote chars): %q", path, n, attr)
		}
		if strings.Contains(got, `"`) {
			t.Fatalf("refAttrValue(%q) leaked a raw double quote: %q", path, got)
		}
	}
}

// tl2214: hand-typed absolute paths outside the workspace root RESOLVE — the
// file content injects into the turn like any other @reference (cross-project
// files included). Remove outsideRootPathRef / the detectRefsMode branch and
// every assertion below goes red — that is the break-to-red counterpart for
// the old drop behavior.
func TestResolveRefsInjectsOutsideRootAbsolutePaths(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "cross.txt"), []byte("cross-project body"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Controller{workspaceRoot: root}

	line := "see @" + filepath.Join(outside, "cross.txt")
	block, errs := c.ResolveRefs(context.Background(), line)
	if len(errs) != 0 {
		t.Fatalf("ResolveRefs errs = %v, want none for an existing outside-root absolute path", errs)
	}
	if !strings.Contains(block, "cross-project body") {
		t.Fatalf("outside-root absolute path did not inject, block = %q", block)
	}
	if !c.HasRefs(line) {
		t.Fatal("HasRefs = false for an existing outside-root absolute path")
	}
	// The path-instruction chain is workspace-scoped: an out-of-root reference
	// must not pull instruction docs from the referenced location.
	if strings.Contains(block, "path-instructions") {
		t.Fatalf("outside-root reference pulled path-instructions, block = %q", block)
	}

	// Root-escaping relative form resolves against the workspace root.
	if err := os.WriteFile(filepath.Join(filepath.Dir(root), "escape.txt"), []byte("escaped body"), 0o644); err != nil {
		t.Fatal(err)
	}
	block, errs = c.ResolveRefs(context.Background(), `see @..\escape.txt`)
	if len(errs) != 0 {
		t.Fatalf("root-escape relative errs = %v, want none", errs)
	}
	if !strings.Contains(block, "escaped body") {
		t.Fatalf("root-escape relative did not inject, block = %q", block)
	}

	// Directory form: the outside root itself resolves as a capped listing
	// (the shape a bare "@D:\" lands in).
	block, errs = c.ResolveRefs(context.Background(), "see @"+filepath.Join(outside, "cross.txt")+" and @"+outside+string(filepath.Separator))
	if len(errs) != 0 {
		t.Fatalf("outside-root dir errs = %v, want none", errs)
	}
	if !strings.Contains(block, "cross.txt") {
		t.Fatalf("outside-root dir listing lost the entry, block = %q", block)
	}
}

// tl2214 break-to-red: path-shaped @tokens the resolver could not turn into
// content surface as CODED WARN notices on the turn path — "file does not
// exist" (not_found) vs "could not be resolved to a readable local path"
// (unresolved). Remove the refTurnEvents / unresolvedPathRefNotices wiring and
// every assertion below goes red.
func TestRefTurnEventsWarnNoticesForUnresolvedPaths(t *testing.T) {
	root := t.TempDir()
	c := &Controller{workspaceRoot: root}
	stub := func(context.Context, string) (string, []string) { return "", nil }

	cases := []struct {
		name  string
		line  string
		token string
		code  string
	}{
		{"missing absolute", "see @" + filepath.Join(root, "gone.txt"), filepath.Join(root, "gone.txt"), event.NoticeCodeRefPathNotFound},
		{"missing windows relative", `see @sub\missing.txt`, `sub\missing.txt`, event.NoticeCodeRefPathNotFound},
		{"missing posix relative", "see @sub/missing.txt", "sub/missing.txt", event.NoticeCodeRefPathNotFound},
		{"root escape missing", `see @..\..\definitely-gone-tl2214.txt`, `..\..\definitely-gone-tl2214.txt`, event.NoticeCodeRefPathNotFound},
		{"unc share", `see @\\srv\share\f.txt`, `\\srv\share\f.txt`, event.NoticeCodeRefPathUnresolved},
		{"invalid path syntax", `see @C:\<bad:"name"`, `C:\<bad:"name"`, event.NoticeCodeRefPathUnresolved},
	}
	for _, tc := range cases {
		block, notices := c.refTurnEvents(context.Background(), stub, tc.line)
		if block != "" {
			t.Errorf("%s: block = %q, want empty (misses stay notice-only)", tc.name, block)
		}
		if len(notices) != 1 || notices[0].Code != tc.code || notices[0].Level != event.LevelWarn {
			t.Errorf("%s: notices = %+v, want one %s warn notice", tc.name, notices, tc.code)
			continue
		}
		// Detail carries token=<raw token without @> so the desktop interpolates
		// it into the localized copy (which renders the @ itself).
		if notices[0].Detail != "token="+tc.token || !strings.Contains(notices[0].Text, "@"+tc.token) {
			t.Errorf("%s: notice = %+v, want Detail token=%s and Text naming @%s", tc.name, notices[0], tc.token, tc.token)
		}
	}

	// The scoped/HTTP turn surface carries the same notices.
	_, notices := c.refTurnEvents(context.Background(), c.ResolveScopedRefs, `see @sub\missing.txt`)
	if len(notices) != 1 || notices[0].Code != event.NoticeCodeRefPathNotFound || notices[0].Level != event.LevelWarn {
		t.Fatalf("scoped surface notices = %+v, want one not_found warn notice", notices)
	}
}

// Resolver errors stay first (as warn notices); the coded path-miss notices
// append after them; the resolver block is passed through untouched.
func TestRefTurnEventsMergesNoticesAfterResolverErrors(t *testing.T) {
	c := &Controller{workspaceRoot: t.TempDir()}
	resolve := func(context.Context, string) (string, []string) {
		return "BLOCK", []string{"@a.txt — stat failed"}
	}
	block, notices := c.refTurnEvents(context.Background(), resolve, `also @sub\missing.txt`)
	if block != "BLOCK" {
		t.Fatalf("block = %q, want resolver block untouched", block)
	}
	if len(notices) != 2 {
		t.Fatalf("notices = %+v, want resolver error then path-miss notice", notices)
	}
	if notices[0].Text != "@a.txt — stat failed" || notices[0].Level != event.LevelWarn || notices[0].Code != "" {
		t.Fatalf("resolver error notice = %+v, want verbatim warn with no code", notices[0])
	}
	if notices[1].Code != event.NoticeCodeRefPathNotFound || !strings.Contains(notices[1].Text, "@sub\\missing.txt") {
		t.Fatalf("path-miss notice = %+v, want coded not_found naming the token", notices[1])
	}
}

// False-positive gates: in-root references (relative, absolute) resolve, and
// @mentions, emails, host:port forms, URLs, and bare-name misses never trip a
// notice — exactly the tl2208 zero-regression contract, kept under the new
// coded notices.
func TestUnresolvedPathRefNoticesSkipWorkspaceAndMentionTokens(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "note.txt"), []byte("in"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "readme.md"), []byte("in"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Controller{workspaceRoot: root}
	lines := []string{
		"see @docs/note.txt",                              // relative in-root resolves
		"see @" + filepath.Join(root, "docs", "note.txt"), // absolute in-root resolves
		"ping @team about a@b.com and @user@host:port",    // mention / email / host:port
		"see @https://example.com/page and @http://x/y",   // URLs are not path shapes
		"see @missing.txt",                                // bare-name miss without a separator stays silent
	}
	for _, line := range lines {
		if notices := c.unresolvedPathRefNotices(line); len(notices) != 0 {
			t.Errorf("unresolvedPathRefNotices(%q) = %+v, want none", line, notices)
		}
	}
}

// CLI/TUI (no workspace root) keep the classifyRef fallback semantics: no
// notices, ever.
func TestUnresolvedPathRefNoticesDisabledWithoutWorkspaceRoot(t *testing.T) {
	c := &Controller{}
	if notices := c.unresolvedPathRefNotices(`see @Q:\other\f.txt and @/etc/hosts and @sub\missing.txt`); notices != nil {
		t.Fatalf("empty-root notices = %+v, want none (CLI/TUI zero change)", notices)
	}
}

// ResolveRefs itself stays notice-free: the inbox freeze path turns reference
// errors into a letter-level block reason, so a frozen letter carrying one
// good ref plus one bad path token must keep delivering exactly as before,
// while an existing outside-root absolute path injects through the same
// freeze (tl2214 resolution) with no errors.
func TestResolveRefsStaysHintFreeForInboxFreeze(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "cross.txt"), []byte("cross-project body"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Controller{workspaceRoot: root}

	line := "see @a.txt and @" + filepath.Join(outside, "cross.txt") + ` and @Q:\other\f.txt`
	block, errs := c.ResolveRefs(context.Background(), line)
	if len(errs) != 0 {
		t.Fatalf("ResolveRefs errs = %v, want none (misses are turn-path only)", errs)
	}
	if !strings.Contains(block, "inside") || !strings.Contains(block, "cross-project body") {
		t.Fatalf("refs should resolve, block = %q", block)
	}

	freezeBlock, _, freezeErrs := c.freezeInboxReferences(context.Background(), line, nil)
	if len(freezeErrs) != 0 {
		t.Fatalf("inbox freeze errs = %v, want none (letter must keep delivering)", freezeErrs)
	}
	if !strings.Contains(freezeBlock, "inside") || !strings.Contains(freezeBlock, "cross-project body") {
		t.Fatalf("inbox freeze block lost a resolved ref: %q", freezeBlock)
	}

	onlyMissBlock, onlyMissImages, onlyMissErrs := c.freezeInboxReferences(context.Background(), `only @Q:\other\f.txt`, nil)
	if onlyMissBlock != "" || onlyMissImages != nil || onlyMissErrs != nil {
		t.Fatalf("inbox freeze with only a miss token must stay notice-free: block=%q images=%v errs=%v", onlyMissBlock, onlyMissImages, onlyMissErrs)
	}
}
