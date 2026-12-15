package collabinbox

// tl2233 方案 A 的读路径基准：面板读法（applyRetention=true + 首屏 20 条）下，
// 「全量扫盘」对比「缓存命中」的单次耗时。
//
//   go test ./internal/collabinbox/ -run '^$' -bench BenchmarkPanelList -benchtime 20x
//
// 默认用合成目录，形态对齐 20261215 本机实测的生产信件库：623 个信箱文件、
// 261 个 seen 游标、817 个无关文件、493 封信共约 730KB——开销在文件数而不在
// 字节数，所以基准按文件数还原。设置 COLLABINBOX_BENCH_MAILDIR=<信件目录>
// 则改为把该目录的文件浅拷贝进临时目录后压测（压的是副本，原目录只读）。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/sessioncollab"
)

// seedProductionShapedMailDir lays out the production-shaped synthetic mail dir.
func seedProductionShapedMailDir(tb testing.TB, dir string) {
	tb.Helper()
	const inboxes, cursors, unrelated, letters, perInbox = 623, 261, 817, 493, 8
	contacts := make([]string, inboxes)
	for i := range contacts {
		contacts[i] = fmt.Sprintf("sc_%024x", i)
	}
	body := strings.Repeat("x", 1400)              // ~730KB / 493 封
	base := time.Now().Add(-time.Hour).UnixMilli() // 落在 7 天保留期内，首轮 sweep 不裁
	mails := make([][]sessioncollab.MailMessage, inboxes)
	n := 0
	for i := 0; n < letters; i++ {
		for j := 0; j < perInbox && n < letters; j++ {
			mails[i] = append(mails[i], sessioncollab.MailMessage{
				ID: fmt.Sprintf("msg_%06d", n), From: contacts[(i+1)%inboxes], To: contacts[i],
				At: base + int64(n)*1000,
				// 正文各异：同发收方 + 同正文的信会被「同内容折叠」并成一条
				// （duplicateFoldWindow 内），全同正文会把 493 封折成每信箱 1 条，
				// 低估派生成本——真实库的正文互不相同。
				Body: fmt.Sprintf("%s letter %06d", body, n),
			})
			n++
		}
	}
	for i, c := range contacts {
		var b strings.Builder
		for _, m := range mails[i] {
			line, err := json.Marshal(m)
			if err != nil {
				tb.Fatal(err)
			}
			b.Write(line)
			b.WriteByte('\n')
		}
		if err := os.WriteFile(filepath.Join(dir, c+".inbox.jsonl"), []byte(b.String()), 0o600); err != nil {
			tb.Fatal(err)
		}
		if i < cursors {
			seen := []string{}
			for j, m := range mails[i] {
				if j < 2 {
					seen = append(seen, m.ID)
				}
			}
			if len(seen) == 0 {
				seen = []string{"msg_000000"}
			}
			out, err := json.MarshalIndent(seen, "", "  ")
			if err != nil {
				tb.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, c+".seen.json"), out, 0o600); err != nil {
				tb.Fatal(err)
			}
		}
	}
	for i := 0; i < unrelated; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("sc_%024x.sent.jsonl", i)), nil, 0o600); err != nil {
			tb.Fatal(err)
		}
	}
}

// copyMailDir shallow-copies every regular file of src into dst (locks and
// unreadable files are skipped — the copy is read-only input for a benchmark).
func copyMailDir(tb testing.TB, src, dst string) {
	tb.Helper()
	entries, err := os.ReadDir(src)
	if err != nil {
		tb.Fatalf("read the source mail dir: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			continue
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o600); err != nil {
			tb.Fatal(err)
		}
	}
}

func BenchmarkPanelList(b *testing.B) {
	dir := b.TempDir()
	if src := os.Getenv("COLLABINBOX_BENCH_MAILDIR"); src != "" {
		copyMailDir(b, src, dir)
	} else {
		seedProductionShapedMailDir(b, dir)
	}
	oldWindow := historyCacheQuietWindow
	historyCacheQuietWindow = 0 // 基准只量「扫描 vs 命中」，不受静默准入影响
	defer func() {
		historyCacheQuietWindow = oldWindow
		historyCacheReset()
	}()
	store := New(dir, nil)
	ctx := context.Background()
	list := func() Snapshot {
		snap, err := store.List(ctx, Query{Limit: 20}, true) // 面板读法
		if err != nil {
			b.Fatal(err)
		}
		return snap
	}
	list() // 预热：完成节流闸的首轮维护，之后的迭代只剩读路径

	b.Run("warm-cache", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			list()
		}
	})
	b.Run("cold-scan", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			historyCacheReset()
			list()
		}
	})
}
