package agent

import (
	"bufio"
	"context"
	"os"
	"testing"

	"github.com/klauspost/compress/zstd"

	"reasonix/internal/store"
)

// tl2059 验收②：归档机制读路径兼容的测试钉。归档形态（<id>.events.jsonl.zst
// 唯一在位）的会话经产品读路径（replaySessionEventLog → limitsForSessionLog →
// ensureSessionEventLogPlain 物化）读回：不炸、消息逐字一致、明文物化回归。
// hydrate 多形态兼容=零变化铁律的钉子：任何让归档态读回路径退化的改动在此红。

// tl2059 验收②（读回不炸）：归档态的 schema-2 日志走产品读链——
// MigrateSessionEventLog（tl1227 读侧单路径化后的入口：limitsForSessionLog →
// ensureSessionEventLogPlain 物化 → schema-2 重放 → 落 schema-1）→
// replaySessionEventLog 读回：消息逐字一致、明文物化回归、过期归档清掉。
// 老化 lane 的目标客恰是老会话（大概率 schema-2），此钉证明 lane 压过的
// 会话在被用户重新打开时全链兼容。
func TestSessionEventsZstReplayReadPathAfterArchive(t *testing.T) {
	path := eventLogTestSession(t)
	plain := store.SessionEventLog(path)
	samples, count := schema2BigFixture(t, path)
	if _, _, err := CompressSessionEventLogZstWithReason(path, "tl2059-aging-lane"); err != nil {
		t.Fatalf("compress: %v", err)
	}
	if _, statErr := os.Stat(plain); !os.IsNotExist(statErr) {
		t.Fatalf("fixture must be archived before the read-back, stat err = %v", statErr)
	}

	mig, err := MigrateSessionEventLog(context.Background(), path, SessionEventLogMigrationApply)
	if err != nil {
		t.Fatalf("migrate on archived-at-rest log: %v", err)
	}
	if mig.Status != SessionEventLogMigrated {
		t.Fatalf("migration status = %s, want migrated", mig.Status)
	}
	if mig.MessageCount != count {
		t.Fatalf("migration message count = %d, want %d", mig.MessageCount, count)
	}

	rep, err := replaySessionEventLog(store.SessionEventLog(path))
	if err != nil {
		t.Fatalf("replay after migration: %v", err)
	}
	if rep.damaged {
		t.Fatal("healthy archive replay must not report damaged")
	}
	if len(rep.msgs) != count {
		t.Fatalf("replayed message count = %d, want %d", len(rep.msgs), count)
	}
	if err := samplesPresent(rep.msgs, samples); err != nil {
		t.Fatalf("verbatim check after archive+materialize: %v", err)
	}
	if _, statErr := os.Stat(plain); statErr != nil {
		t.Fatalf("read path did not materialize the plaintext back: %v", statErr)
	}
	if _, statErr := os.Stat(plain + ".zst"); !os.IsNotExist(statErr) {
		t.Fatalf("stale archive must be gone after materialization, stat err = %v", statErr)
	}
}

// tl2059（动作档溯源）：WithReason 把调用方身份写进归档自描述头——lane 压的
// 归档头标 tl2059-aging-lane，slim 压的标 tl1172-slim-oversize；红线「可解释」
// 的落点。头标错了=事故现场无法归因，即红。
func TestSessionEventsZstWithReasonHeaderProvenance(t *testing.T) {
	path := eventLogTestSession(t)
	plain := store.SessionEventLog(path)
	_, count := schema2BigFixture(t, path)
	_ = count
	before, err := os.Stat(plain)
	if err != nil {
		t.Fatalf("stat plain: %v", err)
	}
	if _, _, err := CompressSessionEventLogZstWithReason(path, "tl2059-aging-lane"); err != nil {
		t.Fatalf("compress: %v", err)
	}
	if got := archiveHeaderReason(t, plain+".zst"); got != "tl2059-aging-lane" {
		t.Fatalf("archive header reason = %q, want tl2059-aging-lane", got)
	}

	// 既有入口（slim lane）的溯源不变：物化回明文再压，头标仍是 tl1172。
	if _, err := ensureSessionEventLogPlain(path); err != nil {
		t.Fatalf("materialize for second round: %v", err)
	}
	if _, _, err := CompressSessionEventLogZst(path); err != nil {
		t.Fatalf("legacy compress: %v", err)
	}
	if got := archiveHeaderReason(t, plain+".zst"); got != "tl1172-slim-oversize" {
		t.Fatalf("legacy archive header reason = %q, want tl1172-slim-oversize", got)
	}
	if hdr := archiveHeaderPlainBytes(t, plain+".zst"); hdr != before.Size() {
		t.Fatalf("header plain_bytes = %d, want %d", hdr, before.Size())
	}
}

func archiveHeaderReason(t *testing.T, zst string) string {
	t.Helper()
	hdr := readArchiveHeaderForTest(t, zst)
	return hdr.Reason
}

func archiveHeaderPlainBytes(t *testing.T, zst string) int64 {
	t.Helper()
	hdr := readArchiveHeaderForTest(t, zst)
	return hdr.PlainBytes
}

func readArchiveHeaderForTest(t *testing.T, zst string) sessionEventZstHeader {
	t.Helper()
	f, err := os.Open(zst)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer f.Close()
	dec, err := zstd.NewReader(f, zstd.WithDecoderConcurrency(1))
	if err != nil {
		t.Fatalf("decoder: %v", err)
	}
	defer dec.Close()
	header, err := readZstArchiveHeader(bufio.NewReaderSize(dec.IOReadCloser(), 64<<10), sessionEventZstKind)
	if err != nil {
		t.Fatalf("read header: %v", err)
	}
	return header
}
