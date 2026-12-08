// Command eventsagingscan 是 tl2059 的 events 老化治理名单工具。
//
// 铁律（任务书定稿）：本工具只读——扫描、出名单、算校验和，零删除/零移动/
// 零重命名任何会话文件；没有 --confirm/-apply 之类的执行旗（执行属后续另派，
// 名单经用户确认后才允许）。落点与回收语义见派单与交付报告。
//
// 用法：
//
//	go run ./cmd/eventsagingscan                        # 只读盘点，MD 摘要打 stdout
//	go run ./cmd/eventsagingscan -out <目录>            # 另出 A/B/排除四份 CSV + report.md
//	go run ./cmd/eventsagingscan -days 30               # 老化线（默认 30 天）
//	go run ./cmd/eventsagingscan -home <状态根>         # 覆盖 reasonix 状态根（缺省自动发现）
//	go run ./cmd/eventsagingscan -dir <sessions 目录>   # 显式指定（可重复；指定后跳过自动发现）
//
// 名单口径（包143 前置调研 20261206 §3.3，用户拍板 3a 组合）：
//   - A 主名单：sessions/ 顶层、events 文件 mtime > days、同名主转录在
//     （明文或 .jsonl.zst）、branch meta 可读、无 lease、events 仍为明文
//     （已归档态不重复入列）——即「确认后可执行 zstd 归档」的候选集；
//   - A 盲区小名单：同判据但位于 sessions/ 子目录（ListSessionOrder 不递归
//     的盲区，pre-repair 分叉副本等）——单独成表，供用户分批裁决；
//   - 排除审计：>days 但因主转录缺失/meta 不可读/有 lease/已是归档态而
//     不入候选的行——名单完整性可审计（禁止静默漏报）；
//   - B 残渣名单：slug 判据见 classifySlug（temp 根/reasonix 状态树/system32
//     三条机械判据），同样只出名单候确认。
//
// 退出码：0=成功；1=扫描出错；2=用法错误。
package main

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/store"
)

const (
	eventsSuffix        = store.SessionEventLogSuffix
	eventsZstSuffix     = store.SessionEventLogZstSuffix
	transcriptSuffix    = store.SessionTranscriptSuffix
	transcriptZstSuffix = store.SessionTranscriptZstSuffix
)

// agingRow is one events file's inventory reading.
type agingRow struct {
	Path       string
	Slug       string
	Bytes      int64
	ModTime    time.Time
	AgeDays    float64
	Form       string // plain | zst
	InSubdir   bool
	Transcript string // plain | zst | missing
	MetaOK     bool
	Lease      bool
	SHA256     string
}

// slugRow is one test-residue candidate's inventory reading.
type slugRow struct {
	Slug       string
	Criteria   string // temp-root | reasonix-state-tree | system32
	FileCount  int
	TotalBytes int64
	Newest     time.Time
}

func main() {
	os.Exit(run(os.Args[1:]))
}

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

func run(args []string) int {
	fs := flag.NewFlagSet("eventsagingscan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	home := fs.String("home", "", "reasonix 状态根覆盖（缺省自动发现 projects/）")
	var dirs multiFlag
	fs.Var(&dirs, "dir", "显式 sessions 目录（可重复；指定后跳过自动发现）")
	days := fs.Int("days", 30, "老化线（天）：events mtime 早于该线入名单")
	outDir := fs.String("out", "", "CSV/MD 输出目录（缺省只打 stdout 摘要，零写盘）")
	verbose := fs.Bool("v", false, "stdout 附全部 events 明细（不止 >days 行）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "多余参数: %v\n", fs.Args())
		return 2
	}

	sessions, err := resolveSessionDirs(*home, dirs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}
	if len(sessions) == 0 {
		fmt.Fprintln(os.Stderr, "error: 未发现任何 sessions 目录（检查 --home/--dir）")
		return 2
	}

	cutoff := time.Now().Add(-time.Duration(*days) * 24 * time.Hour)
	var rows []agingRow
	for _, s := range sessions {
		if err := scanSessionDir(s, cutoff, &rows); err != nil {
			fmt.Fprintf(os.Stderr, "error: 扫描 %s: %v\n", s, err)
			return 1
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Bytes != rows[j].Bytes {
			return rows[i].Bytes > rows[j].Bytes
		}
		return rows[i].Path < rows[j].Path
	})

	slugRows, err := scanSlugResidues(*home, dirs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: slug 残渣扫描: %v\n", err)
		return 1
	}

	printReport(*days, rows, slugRows, *verbose)

	if *outDir != "" {
		if err := writeOutputs(*outDir, *days, rows, slugRows); err != nil {
			fmt.Fprintf(os.Stderr, "error: 写输出: %v\n", err)
			return 1
		}
		fmt.Printf("\nCSV/MD 已写入 %s（名单仅供确认，工具本身零盘面变更）\n", *outDir)
	}
	return 0
}

// resolveSessionDirs builds the session-directory scan set: the explicit -dir
// list wins; otherwise every projects/<slug>/sessions under the state root.
func resolveSessionDirs(home string, dirs multiFlag) ([]string, error) {
	if len(dirs) > 0 {
		out := make([]string, 0, len(dirs))
		for _, d := range dirs {
			abs, err := filepath.Abs(d)
			if err != nil {
				return nil, err
			}
			if info, err := os.Stat(abs); err != nil || !info.IsDir() {
				return nil, fmt.Errorf("目录不存在: %s", d)
			}
			out = append(out, abs)
		}
		return out, nil
	}
	base := home
	if base == "" {
		base = config.MemoryUserDir()
	}
	if base == "" {
		return nil, fmt.Errorf("状态根不可解析（用 -home 显式指定）")
	}
	projects := filepath.Join(base, "projects")
	entries, err := os.ReadDir(projects)
	if err != nil {
		return nil, fmt.Errorf("读 projects 根 %s: %w", projects, err)
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		s := filepath.Join(projects, e.Name(), "sessions")
		if info, err := os.Stat(s); err == nil && info.IsDir() {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out, nil
}

// scanSessionDir walks one sessions dir (bounded depth) collecting every
// events file's inventory row. Read-only: stat/read/hash only.
func scanSessionDir(dir string, cutoff time.Time, out *[]agingRow) error {
	slug := filepath.Base(filepath.Dir(dir))
	return walkBounded(dir, 0, 3, func(path string, d fs.DirEntry) error {
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		var row agingRow
		switch {
		case strings.HasSuffix(name, eventsZstSuffix):
			row.Form = "zst"
		case strings.HasSuffix(name, eventsSuffix):
			row.Form = "plain"
		default:
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		row.Path = path
		row.Slug = slug
		row.Bytes = info.Size()
		row.ModTime = info.ModTime()
		row.AgeDays = time.Since(row.ModTime).Hours() / 24
		// 子目录判定：相对 sessions 根的第二段存在即为子目录行（盲区形态）。
		rel, relErr := filepath.Rel(dir, path)
		row.InSubdir = relErr == nil && strings.ContainsRune(filepath.ToSlash(rel), '/')
		transcriptPath := strings.TrimSuffix(path, eventsSuffix) + transcriptSuffix
		row.Transcript = transcriptState(transcriptPath)
		row.MetaOK = branchMetaReadable(transcriptPath)
		row.Lease = leaseHeld(transcriptPath)
		sum, err := sha256File(path)
		if err != nil {
			return fmt.Errorf("sha256 %s: %w", path, err)
		}
		row.SHA256 = sum
		*out = append(*out, row)
		return nil
	})
}

func walkBounded(root string, depth, maxDepth int, visit func(path string, d fs.DirEntry) error) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		p := filepath.Join(root, e.Name())
		if err := visit(p, e); err != nil {
			return err
		}
		if e.IsDir() && depth < maxDepth {
			if err := walkBounded(p, depth+1, maxDepth, visit); err != nil {
				return err
			}
		}
	}
	return nil
}

func transcriptState(transcriptPath string) string {
	if _, err := os.Stat(transcriptPath); err == nil {
		return "plain"
	}
	if _, err := os.Stat(transcriptPath + ".zst"); err == nil {
		return "zst"
	}
	return "missing"
}

func branchMetaReadable(transcriptPath string) bool {
	_, ok, _ := agent.LoadBranchMeta(transcriptPath)
	return ok
}

func leaseHeld(transcriptPath string) bool {
	info, err := agent.LoadSessionLeaseInfo(transcriptPath)
	return err == nil && info != nil
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// classifySlug is the B-list judgment: mechanical, name-shape only.
//
//	CORE（残渣候选，可整体呈确认）：temp-root（工作区根在 OS 临时目录下
//	——Go 测试在 %TEMP% 建项目目录的残渣，无真实用户工作区会住 %TEMP%）与
//	system32。
//	ADVISORY（附表，逐条人裁）：worktree-scoped（worktree 删除后会话成孤儿）
//	与 reasonix 树内 tmp 形态——疑似合成但非铁证，绝不与 CORE 混算。
//	红线判例：state 根宽前缀会把 global-workspace 本尊（真实工作区，本机
//	实测 1.1GiB）卷进残渣名单——已收窄，宽前缀判据永不返回。
func classifySlug(slug string) string {
	low := strings.ToLower(slug)
	if low == "" {
		return ""
	}
	if tmp := slugify(os.TempDir()); tmp != "" && strings.HasPrefix(low, tmp) {
		return "temp-root"
	}
	if strings.HasPrefix(low, "c--windows-system32") {
		return "system32"
	}
	if strings.Contains(low, "-worktrees-") {
		return "worktree-orphan"
	}
	if strings.Contains(low, "-global-workspace-tmp-") {
		return "workspace-tmp"
	}
	// 状态根本身/projects 根本身被当工作区打开的合成形态（窄匹配：恰等或
	// 恰一层后缀，不做宽前缀）。
	if base := slugify(config.MemoryUserDir()); base != "" {
		if low == base || low == base+"-projects" {
			return "state-root-self"
		}
	}
	return ""
}

// slugify mirrors the engine's workspace-root → slug spelling for prefix
// judgment: lowercase, every non-alphanumeric run collapses is NOT applied —
// the engine keeps one dash per separator, so this keeps one dash too.
func slugify(path string) string {
	path = strings.ToLower(strings.TrimSpace(path))
	var b strings.Builder
	for _, r := range path {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('-')
	}
	return b.String()
}

// scanSlugResidues inventories every slug dir matching classifySlug.
// home/dirs mirror resolveSessionDirs so -dir runs still cover their slugs.
func scanSlugResidues(home string, dirs multiFlag) ([]slugRow, error) {
	var roots []string
	if len(dirs) > 0 {
		for _, d := range dirs {
			roots = append(roots, filepath.Dir(filepath.Dir(d))) // <slug>/sessions → projects 根外的 slug 目录
		}
	} else {
		base := home
		if base == "" {
			base = config.MemoryUserDir()
		}
		if base == "" {
			return nil, fmt.Errorf("状态根不可解析（用 -home 显式指定）")
		}
		roots = append(roots, filepath.Join(base, "projects"))
	}
	var out []slugRow
	seen := map[string]bool{}
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			if classifySlug(e.Name()) == "" {
				continue
			}
			if seen[e.Name()] {
				continue
			}
			seen[e.Name()] = true
			row := slugRow{Slug: e.Name(), Criteria: classifySlug(e.Name())}
			err := walkBounded(filepath.Join(root, e.Name()), 0, 3, func(p string, d fs.DirEntry) error {
				if d.IsDir() {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				row.FileCount++
				row.TotalBytes += info.Size()
				if info.ModTime().After(row.Newest) {
					row.Newest = info.ModTime()
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			out = append(out, row)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalBytes != out[j].TotalBytes {
			return out[i].TotalBytes > out[j].TotalBytes
		}
		return out[i].Slug < out[j].Slug
	})
	return out, nil
}

const mib = 1024 * 1024

func printReport(days int, rows []agingRow, slugRows []slugRow, verbose bool) {
	now := time.Now()
	var mainList, subList, excluded []agingRow
	for _, r := range rows {
		switch {
		case r.AgeDays <= float64(days):
			// 未老化：不在任何名单（verbose 时另打印）。
		case r.InSubdir:
			subList = append(subList, r)
		case candidacyReason(r) == "":
			mainList = append(mainList, r)
		default:
			excluded = append(excluded, r)
		}
	}
	sum := func(list []agingRow) (int, int64) {
		n, b := 0, int64(0)
		for _, r := range list {
			n++
			b += r.Bytes
		}
		return n, b
	}
	fmt.Printf("== events 老化盘点（老化线 %d 天，盘点时刻 %s）==\n", days, now.Format(time.RFC3339))
	fmt.Printf("events 文件全体: %d 件 / %.1f MiB\n", len(rows), float64(sumAll(rows))/mib)
	n, b := sum(mainList)
	fmt.Printf("A 主名单（顶层·主转录在·meta 可读·无 lease·明文态）: %d 件 / %.1f MiB\n", n, float64(b)/mib)
	n, b = sum(subList)
	fmt.Printf("A 盲区小名单（子目录）: %d 件 / %.1f MiB\n", n, float64(b)/mib)
	n, b = sum(excluded)
	fmt.Printf("排除审计（>老化线但不入候选，原因列在 CSV）: %d 件 / %.1f MiB\n", n, float64(b)/mib)
	fmt.Println("\n-- A 主名单 Top 20（按大小）--")
	limit := len(mainList)
	if limit > 20 {
		limit = 20
	}
	for _, r := range mainList[:limit] {
		fmt.Printf("%9.2f MiB  age=%6.1fd  tx=%-6s meta=%-5v lease=%-5v  %s\n",
			float64(r.Bytes)/mib, r.AgeDays, r.Transcript, r.MetaOK, r.Lease, r.Path)
	}
	if len(slugRows) > 0 {
		core, advisory := splitSlugRows(slugRows)
		fmt.Println("\n-- B 测试残渣 slug 名单（核心=temp 根/system32；附表=逐条人裁）--")
		n, b := 0, int64(0)
		for _, s := range append(append([]slugRow{}, core...), advisory...) {
			n += s.FileCount
			b += s.TotalBytes
			fmt.Printf("%-18s %4d files %9.2f MiB  newest=%s  %s\n",
				s.Criteria, s.FileCount, float64(s.TotalBytes)/mib,
				s.Newest.Format("2006-01-02"), s.Slug)
		}
		fmt.Printf("B 核心: %d slug / %d files / %.2f MiB；B 附表: %d slug / %d files / %.2f MiB\n",
			len(core), func() int {
				k := 0
				for _, s := range core {
					k += s.FileCount
				}
				return k
			}(), float64(sumSlugs(core))/mib,
			len(advisory), func() int {
				k := 0
				for _, s := range advisory {
					k += s.FileCount
				}
				return k
			}(), float64(sumSlugs(advisory))/mib)
	}
	if verbose {
		fmt.Println("\n-- 全部 events 明细 --")
		for _, r := range rows {
			fmt.Printf("%9.2f MiB  age=%6.1fd  form=%-5s  %s\n", float64(r.Bytes)/mib, r.AgeDays, r.Form, r.Path)
		}
	}
}

func sumAll(rows []agingRow) int64 {
	var b int64
	for _, r := range rows {
		b += r.Bytes
	}
	return b
}

// candidacyReason reports why an aging row is NOT an archive candidate (""
// = candidate). The main list must be audit-complete: every exclusion is a
// named reason, never a silent drop.
func candidacyReason(r agingRow) string {
	if r.Form == "zst" {
		return "already-zst"
	}
	switch r.Transcript {
	case "plain", "zst":
	default:
		return "transcript-missing"
	}
	if !r.MetaOK {
		return "meta-unreadable"
	}
	if r.Lease {
		return "lease-held"
	}
	return ""
}

func writeOutputs(dir string, days int, rows []agingRow, slugRows []slugRow) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var mainList, subList, excluded []agingRow
	for _, r := range rows {
		switch {
		case r.AgeDays <= float64(days):
		case r.InSubdir:
			subList = append(subList, r)
		case candidacyReason(r) == "":
			mainList = append(mainList, r)
		default:
			excluded = append(excluded, r)
		}
	}
	if err := writeAgingCSV(filepath.Join(dir, "events-aging-A-main.csv"), mainList); err != nil {
		return err
	}
	if err := writeAgingCSV(filepath.Join(dir, "events-aging-A-subdir.csv"), subList); err != nil {
		return err
	}
	if err := writeExcludedCSV(filepath.Join(dir, "events-aging-excluded.csv"), excluded); err != nil {
		return err
	}
	core, advisory := splitSlugRows(slugRows)
	if err := writeSlugCSV(filepath.Join(dir, "slug-residue-B-core.csv"), core); err != nil {
		return err
	}
	if len(advisory) > 0 {
		if err := writeSlugCSV(filepath.Join(dir, "slug-residue-B-advisory.csv"), advisory); err != nil {
			return err
		}
	}
	return writeReportMD(filepath.Join(dir, "report.md"), days, mainList, subList, excluded, core, advisory)
}

func agingHeader() []string {
	return []string{"path", "bytes", "mib", "form", "last_activity", "age_days", "transcript", "meta_ok", "lease", "sha256"}
}

func agingRecord(r agingRow) []string {
	return []string{r.Path, fmt.Sprint(r.Bytes), fmt.Sprintf("%.2f", float64(r.Bytes)/mib), r.Form,
		r.ModTime.Format(time.RFC3339), fmt.Sprintf("%.1f", r.AgeDays), r.Transcript,
		fmt.Sprint(r.MetaOK), fmt.Sprint(r.Lease), r.SHA256}
}

func writeAgingCSV(path string, list []agingRow) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.Write(agingHeader()); err != nil {
		return err
	}
	for _, r := range list {
		if err := w.Write(agingRecord(r)); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func writeExcludedCSV(path string, list []agingRow) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.Write(append(agingHeader(), "excluded_reason")); err != nil {
		return err
	}
	for _, r := range list {
		if err := w.Write(append(agingRecord(r), candidacyReason(r))); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func writeSlugCSV(path string, list []slugRow) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.Write([]string{"slug", "criteria", "file_count", "total_bytes", "total_mib", "newest_mtime"}); err != nil {
		return err
	}
	for _, s := range list {
		if err := w.Write([]string{s.Slug, s.Criteria, fmt.Sprint(s.FileCount), fmt.Sprint(s.TotalBytes),
			fmt.Sprintf("%.2f", float64(s.TotalBytes)/mib), s.Newest.Format(time.RFC3339)}); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func writeReportMD(path string, days int, mainList, subList, excluded []agingRow, core, advisory []slugRow) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	total := sumAll(mainList) + sumAll(subList)
	fmt.Fprintf(f, "# events 老化名单（tl2059，老化线 %d 天）\n\n", days)
	fmt.Fprintf(f, "生成时刻 %s。本报告由 cmd/eventsagingscan 只读生成；执行（zstd 归档/回收）在用户确认名单后另派。\n\n", time.Now().Format(time.RFC3339))
	fmt.Fprintf(f, "| 名单 | 件数 | 体积 |\n|---|---|---|\n")
	fmt.Fprintf(f, "| A 主名单（顶层候选） | %d | %.1f MiB |\n", len(mainList), float64(sumAll(mainList))/mib)
	fmt.Fprintf(f, "| A 盲区小名单（子目录） | %d | %.1f MiB |\n", len(subList), float64(sumAll(subList))/mib)
	fmt.Fprintf(f, "| 排除审计 | %d | %.1f MiB |\n", len(excluded), float64(sumAll(excluded))/mib)
	fmt.Fprintf(f, "| B 核心（temp 根/system32，候选集） | %d slug | %.2f MiB |\n", len(core), float64(sumSlugs(core))/mib)
	fmt.Fprintf(f, "| B 附表（worktree 孤儿/tmp 形态，逐条人裁） | %d slug | %.2f MiB |\n\n", len(advisory), float64(sumSlugs(advisory))/mib)
	fmt.Fprintf(f, "A 合计可回收（zstd 5-10× 折算）：%.0f-%.0f MiB。\n", float64(total)/mib*0.8, float64(total)/mib*0.9)
	return nil
}

func sumSlugs(list []slugRow) int64 {
	var b int64
	for _, s := range list {
		b += s.TotalBytes
	}
	return b
}

// splitSlugRows partitions the B list: CORE criteria (temp-root/system32 —
// no real workspace can match) vs ADVISORY (worktree orphans / workspace-tmp
// / state-root-self — plausible synthetic, decided one by one). The two are
// never mixed into one confirmation set.
func splitSlugRows(list []slugRow) (core, advisory []slugRow) {
	for _, s := range list {
		switch s.Criteria {
		case "temp-root", "system32":
			core = append(core, s)
		default:
			advisory = append(advisory, s)
		}
	}
	return core, advisory
}
