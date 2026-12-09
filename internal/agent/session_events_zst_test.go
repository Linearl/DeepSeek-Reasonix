package agent

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl 1172 验收落测（agent 侧原语；sweep 侧接线在
// desktop/events_idle_sweep_slim_test.go）。

// schema2BigFixture writes a >4MiB schema-2 log (120 messages × ~40KiB) and returns 10
// evenly sampled messages for verbatim comparison. 构造与 107MB 实证会话同形
// （大体量 events；压缩不看折叠收益）。
func schema2BigFixture(t *testing.T, sessionPath string) (samples map[string]string, count int) {
	t.Helper()
	base := time.Date(2026, 1, 8, 10, 0, 0, 0, time.UTC)
	big := strings.Repeat("zstd-slim-roundtrip-payload-", 1500) // ~40KiB
	entries := []sessionEventLogEntry{{Type: sessionEventLogTypeLog, Generation: 1, At: base}}
	parent := ""
	samples = make(map[string]string)
	for i := 0; i < 120; i++ {
		m := dagMsg(provider.RoleUser, fmt.Sprintf("%s#%04d", big, i), fmt.Sprintf("q%d", i))
		entries = append(entries, dagMessageEntry(t, SessionMainHead, parent, "t1", m, base.Add(time.Duration(i)*time.Second)))
		parent = m.ID
		if i%12 == 0 {
			samples[m.ID] = m.Content
		}
	}
	dagAppend(t, sessionPath, entries...)
	return samples, 120
}

func samplesPresent(msgs []provider.Message, samples map[string]string) error {
	byID := make(map[string]provider.Message, len(msgs))
	for _, m := range msgs {
		byID[m.ID] = m
	}
	for id, want := range samples {
		got, ok := byID[id]
		if !ok {
			return fmt.Errorf("sampled message %s missing", id)
		}
		if got.Content != want {
			return fmt.Errorf("sampled message %s content diverged: got %d bytes want %d bytes", id, len(got.Content), len(want))
		}
	}
	return nil
}

// 验收 1（体积）+ 验收 3（读路径/追加路径）：
//   - 压缩后体积下降 ≥50%，明文消失、归档在位；
//   - 压缩态直接 LoadSession（探针/预算/重放全链经 limitsForSessionLog 物化），
//     随机抽 10 条历史逐字一致；
//   - 「压缩 → 追加」直连形态：物化 → 追加 → 明文回归、归档清理、新旧消息俱全。
func TestSessionEventsZstCompressRoundTripAndAppend(t *testing.T) {
	t.Skip("tl1227 schema-2 读退役: zstd 文件层链仍在，读回断言依赖已删读面；存量 schema-2 日志由 MigrateSessionEventLog 一次性迁移为 schema-1，读侧单路径化后本场景不再可达")
	path := eventLogTestSession(t)
	plain := store.SessionEventLog(path)
	samples, count := schema2BigFixture(t, path)
	before, err := os.Stat(plain)
	if err != nil {
		t.Fatalf("stat plain before compress: %v", err)
	}
	if before.Size() < int64(4<<20) {
		t.Fatalf("fixture too small for the compress floor: %d", before.Size())
	}

	gotBefore, gotAfter, err := CompressSessionEventLogZst(path)
	if err != nil {
		t.Fatalf("compress: %v", err)
	}
	if gotBefore != before.Size() {
		t.Fatalf("compress before = %d, want %d", gotBefore, before.Size())
	}
	if _, statErr := os.Stat(plain); !os.IsNotExist(statErr) {
		t.Fatalf("plaintext must be gone after archive, stat err = %v", statErr)
	}
	zst := plain + ".zst"
	info, statErr := os.Stat(zst)
	if statErr != nil {
		t.Fatalf("archive missing after compress: %v", statErr)
	}
	if gotAfter != info.Size() {
		t.Fatalf("compress after = %d, want archive size %d", gotAfter, info.Size())
	}
	if reduction := 1 - float64(gotAfter)/float64(gotBefore); reduction < 0.5 {
		t.Fatalf("archive saved only %.1f%% (before=%d after=%d), want >=50%%", reduction*100, gotBefore, gotAfter)
	}

	// 读路径：压缩态直接加载，抽样逐字一致，且读动作把明文物化回来。
	s, err := LoadSession(path)
	if err != nil {
		t.Fatalf("load after compress: %v", err)
	}
	if len(samples) != 10 {
		t.Fatalf("fixture sampled %d messages, want 10", len(samples))
	}
	if len(s.Messages) != count {
		t.Fatalf("message count after roundtrip = %d, want %d", len(s.Messages), count)
	}
	if err := samplesPresent(s.Messages, samples); err != nil {
		t.Fatalf("roundtrip verbatim check: %v", err)
	}
	if _, statErr := os.Stat(plain); statErr != nil {
		t.Fatalf("read path did not materialize the plaintext back: %v", statErr)
	}
	if _, statErr := os.Stat(zst); !os.IsNotExist(statErr) {
		t.Fatalf("stale archive must be gone after materialization, stat err = %v", statErr)
	}

	// 追加路径（压缩 → 追加直连）：先回到归档态，再加载+追加+保存。
	if _, _, err := CompressSessionEventLogZst(path); err != nil {
		t.Fatalf("re-compress: %v", err)
	}
	s2, err := LoadSession(path)
	if err != nil {
		t.Fatalf("load compressed session for append: %v", err)
	}
	fresh := dagMsg(provider.RoleUser, "post-archive append", "qNEW")
	s2.Add(fresh)
	if err := s2.Save(path); err != nil {
		t.Fatalf("save after append: %v", err)
	}
	s3, err := LoadSession(path)
	if err != nil {
		t.Fatalf("reload after append: %v", err)
	}
	if len(s3.Messages) != count+1 {
		t.Fatalf("message count after append = %d, want %d", len(s3.Messages), count+1)
	}
	got := map[string]provider.Message{}
	for _, m := range s3.Messages {
		got[m.ID] = m
	}
	if m, ok := got[fresh.ID]; !ok || m.Content != fresh.Content {
		t.Fatalf("appended message missing or diverged after materialized append")
	}
	if err := samplesPresent(s3.Messages, samples); err != nil {
		t.Fatalf("history after append: %v", err)
	}
	if _, statErr := os.Stat(plain); statErr != nil {
		t.Fatalf("append did not restore the plaintext log: %v", statErr)
	}
}

// 验收 5（回归面）：小会话不被额外处理——地板之下压缩拒绝、原样保留。
func TestSessionEventsZstCompressFloorRefuses(t *testing.T) {
	path := eventLogTestSession(t)
	eventLogLinearLog(t, path)
	plain := store.SessionEventLog(path)
	before, err := os.Stat(plain)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	b, a, err := CompressSessionEventLogZst(path)
	if err == nil {
		t.Fatal("compress under the floor must refuse")
	}
	if b != before.Size() || a != before.Size() {
		t.Fatalf("refused compress reported sizes %d/%d, want both %d", b, a, before.Size())
	}
	if _, statErr := os.Stat(plain); statErr != nil {
		t.Fatalf("small session log must stay untouched: %v", statErr)
	}
	if _, statErr := os.Stat(plain + ".zst"); !os.IsNotExist(statErr) {
		t.Fatalf("small session must not gain an archive: %v", statErr)
	}
}

// 探针不误判：压缩态会话的 probe 必须经物化看到真实 schema-2 头，绝不能把
// 「明文缺失」读成「无日志」——那会让保存路径另起新明文覆盖历史。
func TestSessionEventsZstProbeClassifiesAfterCompress(t *testing.T) {
	path := eventLogTestSession(t)
	schema2BigFixture(t, path)
	if _, _, err := CompressSessionEventLogZst(path); err != nil {
		t.Fatalf("compress: %v", err)
	}
	if _, statErr := os.Stat(store.SessionEventLog(path)); !os.IsNotExist(statErr) {
		t.Fatalf("fixture must be archived before the probe, stat err = %v", statErr)
	}
	probe, err := probeSessionEventLog(path)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if !probe.schema2 {
		t.Fatalf("probe after compress must classify the schema-2 log, got schema2=%v native=%v size=%d", probe.schema2, probe.native, probe.size)
	}
}

// 坏归档现场保全：解不开的归档挪进 .damaged，明文绝不落半份——保存路径
// 看到的是显式错误，而不是「无日志」。
func TestSessionEventsZstBrokenArchiveGoesDamaged(t *testing.T) {
	path := eventLogTestSession(t)
	plain := store.SessionEventLog(path)
	zst := plain + ".zst"
	if err := os.WriteFile(zst, []byte("definitely-not-a-zstd-frame"), 0o600); err != nil {
		t.Fatalf("seed broken archive: %v", err)
	}
	_, err := ensureSessionEventLogPlain(path)
	if err == nil {
		t.Fatal("broken archive must surface an error, not an empty plaintext")
	}
	if _, statErr := os.Stat(plain); !os.IsNotExist(statErr) {
		t.Fatalf("broken archive must not materialize a plaintext, stat err = %v", statErr)
	}
	if _, statErr := os.Stat(zst); !os.IsNotExist(statErr) {
		t.Fatalf("broken archive must be moved aside, stat err = %v", statErr)
	}
	if _, statErr := os.Stat(zst + ".damaged"); statErr != nil {
		t.Fatalf("broken archive bytes must be preserved as .damaged: %v", statErr)
	}
}

// 并存态明文优先：压缩收尾删除失败留下的「两者并存」时，读取以明文为准、
// 不动归档——归档可能是压缩临界区的fresh 产物，读取侧按路径清它有丢数据
// 窗口（物化不持锁）。残件靠下次压缩覆盖或下次物化成功后清理。
func TestSessionEventsZstBothPresentPlaintextWins(t *testing.T) {
	path := eventLogTestSession(t)
	plain := store.SessionEventLog(path)
	eventLogLinearLog(t, path)
	zst := plain + ".zst"
	if err := os.WriteFile(zst, []byte{0x28, 0xb5, 0x2f, 0xfd, 0x00}, 0o600); err != nil {
		t.Fatalf("seed stale archive: %v", err)
	}
	materialized, err := ensureSessionEventLogPlain(path)
	if err != nil {
		t.Fatalf("ensure with both present: %v", err)
	}
	if materialized {
		t.Fatal("plaintext present: nothing to materialize")
	}
	if SessionEventLogZstSize(path) == 0 {
		t.Fatal("size口径 must report the plaintext while it exists")
	}
	if _, statErr := os.Stat(plain); statErr != nil {
		t.Fatalf("plaintext must survive the both-present read: %v", statErr)
	}
}

// 幂等：对归档态（明文已不在）再压一次不报错、不动归档——sweep 误触发的
// 安全网。
func TestSessionEventsZstCompressIdempotentOnArchived(t *testing.T) {
	path := eventLogTestSession(t)
	zst := store.SessionEventLog(path) + ".zst"
	if err := os.WriteFile(zst, []byte{0x28, 0xb5, 0x2f, 0xfd, 0x00}, 0o600); err != nil {
		t.Fatalf("seed archive: %v", err)
	}
	b, a, err := CompressSessionEventLogZst(path)
	if err != nil {
		t.Fatalf("compress on archived session must be a no-op success: %v", err)
	}
	if b != 0 || a == 0 {
		t.Fatalf("idempotent compress reported before=%d after=%d, want before=0 after=archive size", b, a)
	}
	if _, statErr := os.Stat(zst); errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("archive must survive the idempotent call")
	}
}

// —— tl1318 物化通路验收（压缩→物化→字节全等 + 并发物化不互截）——

// zstRoundTripPayload builds a deterministic payload past any compress floor
// and well beyond the 64KiB bufio read-ahead window. 字节全等断言要求逐字节
// 可重现：纯确定性拼接，无随机源。
func zstRoundTripPayload(t *testing.T, minSize int) []byte {
	t.Helper()
	var buf bytes.Buffer
	line := strings.Repeat("tl1318-roundtrip-payload-", 5) // 125B
	for seq := 0; buf.Len() < minSize; seq++ {
		fmt.Fprintf(&buf, "{\"seq\":%d,\"body\":\"%s#%07d\"}\n", seq, line, seq)
	}
	return buf.Bytes()
}

// zstWorkerPayload builds worker-indexed deterministic payloads for the
// concurrent-materialize tests (tl2137): fixed-width formatting keeps every
// worker's payload the same length, while the embedded worker index makes the
// bytes distinct. 终态明文必须是「某一份完整 payload」：并发 tmp 写若发生
// 交错/截断，产物字节不会匹配任何 worker 的 payload——同长度异内容把
// 「tmp 机制被破坏」变成与改名时序无关的确定性红。
func zstWorkerPayload(t *testing.T, worker int, minSize int, label string) []byte {
	t.Helper()
	var buf bytes.Buffer
	line := strings.Repeat(label+"-", 5)
	for seq := 0; buf.Len() < minSize; seq++ {
		fmt.Fprintf(&buf, "{\"w\":%02d,\"seq\":%07d,\"body\":\"%s\"}\n", worker, seq, line)
	}
	return buf.Bytes()
}

// zstRenameRaceLostTmp classifies err as exactly the Windows same-target
// rename race (an *os.LinkError surfaced by os.Rename after the bounded retry
// inside materialize exhausted) and reports the loser's own tmp basename.
// MoveFileEx「替换已存在目标」非原子互斥，且实时杀软会对刚改名/刚关闭的
// 文件短暂持句柄——满载下扫描延迟可以超过 3 次有界重试窗口（tl2130 R4 /
// tl2137 定谳）。这是 OS 时序结果，不是 tmp 唯一性机制的破坏：机制破坏
// （交错/截断/尺寸不符）走的是 mismatch / decode / CreateTemp 等其他错误
// 形态，绝不允许落入本判定。
func zstRenameRaceLostTmp(err error) (string, bool) {
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) && linkErr.Old != "" {
		return filepath.Base(linkErr.Old), true
	}
	return "", false
}

// 验收核心（tl1318）：压缩 → 物化 → 逐字节全等。旧
// TestSessionEventsZstCompressRoundTripAndAppend 因 tl1227 读面退役 SKIP 后，
// 「物化不丢字节」这条防线一直空缺（头部 bufio 预读吞正文正是从缺口里长出
// 来的 bug 家族，tl1220 生产归档实测丢 65,385B）。文件级断言：头部解析与
// 正文搬运共用同一 bufio 后，物化产物必须与压缩前明文逐字节一致，且归档
// 走完「改名 .damaged」的误判路径即为本测试红。
func TestSessionEventLogZstMaterializeByteIdentity(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "rt.events.jsonl")
	zst := plain + ".zst"
	payload := zstRoundTripPayload(t, 5<<20) // > 4MiB 地板、≫ 64KiB 预读窗口
	if err := os.WriteFile(plain, payload, 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	before, after, err := compressSessionEventLogZstLocked(plain, zst, "tl1318-roundtrip")
	if err != nil {
		t.Fatalf("compress: %v", err)
	}
	if before != int64(len(payload)) {
		t.Fatalf("compress before = %d, want payload %d", before, len(payload))
	}
	if _, statErr := os.Stat(plain); !os.IsNotExist(statErr) {
		t.Fatalf("plaintext must be archived away, stat err = %v", statErr)
	}
	if err := materializeSessionEventLogZst(plain, zst); err != nil {
		t.Fatalf("materialize: %v", err)
	}
	got, err := os.ReadFile(plain)
	if err != nil {
		t.Fatalf("read materialized: %v", err)
	}
	if len(got) != len(payload) {
		t.Fatalf("materialized %d bytes, want %d (delta %d)", len(got), len(payload), len(payload)-len(got))
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("round-trip bytes diverged: payload=%d materialized=%d", len(payload), len(got))
	}
	if _, statErr := os.Stat(zst); !os.IsNotExist(statErr) {
		t.Fatalf("archive must be gone after materialization, stat err = %v", statErr)
	}
	t.Logf("round-trip byte identity: payload=%d compressed=%d materialized=%d equal=true", before, after, len(got))
}

// 验收（并发物化互不截断，tl1318 medium；tl2137 断言去时序化）：N 个并发
// 物化写同一明文目标。修复前共享固定 tmp 路径 + O_TRUNC（并发互相截断/
// 顶住 rename）；修复后随机唯一名各写各的。
//
// tl2137 定谳（tl2130 R4 满载 FAIL，隔离 3/3 过）：8 个 rename 打同一目标
// 时 Windows 的「替换已存在目标」非原子互斥 + 杀软对刚改名文件短暂持句柄，
// 满载下产品侧 3 次有界重试（5/10/15ms）可能全部落空 → Access denied。旧
// 断言「8 个 materialize 全部返回 nil」把这台机器的 OS 时序运气钉成了测试
// 结果（tl2110 同族：竞速断言用例缺陷）——产品契约是**无损**（胜者发布
// 完整 payload；败者干净退出、自己的归档原样留盘待下次物化清理），不是
// 「全部必胜」。本测试改为钉机制不变量（与改名时序无关）：
//   - 任何非 rename 类错误（尺寸不符/解码/建临时文件）= tmp 机制被破坏，
//     硬红；归档被旁移 .damaged 同理；
//   - rename 竞速败者：显式 t.Logf 说明（不静默），且其归档必须原样在盘
//     （无损契约）；
//   - 终态明文必须与 8 份 payload 之一逐字节全等——8 份归档同长度异内容
//     （per-worker 印记），任何交错/截断产物都不可能匹配其中任何一份；
//   - 无 .materializing 残件（仅例外：rename 败者自己的 tmp 收尾清理被
//     杀软句柄顶住——与竞速同一 OS 时序族，显式计数说明，不静默）。
//
// 8 份归档仍是 per-worker 独立路径（消除「归档被第一个成功者删掉」的良性
// 竞态），异内容使终态完备性可判定。同目录并发写的红色回归力保留：注入
// pre-tl1318 固定共享 tmp 后，交错/尺寸不符必然落进硬红通道（tl2137 验收③）。
func TestSessionEventLogZstMaterializeConcurrentTmpUnique(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "conc.events.jsonl")
	const workers = 8
	payloads := make([][]byte, workers)
	for i := range payloads {
		payloads[i] = zstWorkerPayload(t, i, 5<<20, "tl2137-conc-events")
	}
	zsts := make([]string, workers)
	for i := 0; i < workers; i++ {
		zsts[i] = filepath.Join(dir, fmt.Sprintf("conc-archive-%d.zst", i))
		if err := os.WriteFile(plain, payloads[i], 0o600); err != nil {
			t.Fatalf("write fixture for copy %d: %v", i, err)
		}
		if _, _, err := compressSessionEventLogZstLocked(plain, zsts[i], "tl1318-concurrent"); err != nil {
			t.Fatalf("compress copy %d: %v", i, err)
		}
	}
	// plain 放回第 0 份 payload：任意改名次序下终态都是「某一份完整
	// payload」（含全败时保持原样的极端态——也必须无损）。
	if err := os.WriteFile(plain, payloads[0], 0o600); err != nil {
		t.Fatalf("restore fixture: %v", err)
	}
	start := make(chan struct{})
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = materializeSessionEventLogZst(plain, zsts[i])
		}(i)
	}
	close(start)
	wg.Wait()
	raced := 0
	loserTmps := map[string]bool{}
	for i, err := range errs {
		if err == nil {
			continue
		}
		tmpName, isRace := zstRenameRaceLostTmp(err)
		if !isRace {
			t.Fatalf("concurrent materializer %d: non-rename failure (tmp mechanism broken, not an OS timing loss): %v", i, err)
		}
		loserTmps[tmpName] = true
		raced++
		// 失败方自己的归档必须原样留盘——无损红线：rename 竞速失败只允许
		// 「本次没物化成」，绝不允许消费掉归档。
		if _, statErr := os.Stat(zsts[i]); statErr != nil {
			t.Fatalf("rename-race loser %d must keep its archive on disk (lossless contract): %v", i, statErr)
		}
	}
	if raced > 0 {
		// tl2137 纪律：环境性时序败北显式说明，不得静默。
		t.Logf("tl2137: %d/%d same-target renames lost the Windows replace race after the bounded retry (OS timing, not a tmp-mechanism defect); archives of the losers verified intact on disk", raced, workers)
	}
	got, err := os.ReadFile(plain)
	if err != nil {
		t.Fatalf("read final plaintext: %v", err)
	}
	matched := -1
	for i, want := range payloads {
		if bytes.Equal(got, want) {
			matched = i
			break
		}
	}
	if matched < 0 {
		t.Fatalf("final plaintext after %d concurrent materializations is not any worker's intact payload (interleave/truncation = tmp mechanism broken): got %d bytes, payload size %d", workers, len(got), len(payloads[0]))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	toleratedResidue := 0
	for _, e := range entries {
		if strings.Contains(e.Name(), ".materializing") {
			// 败者自己的 tmp：产品收尾 os.Remove 同样可能被杀软句柄顶住
			// （与 rename 竞速同一 OS 时序族）——显式容忍并说明，不静默；
			// 其余任何残件 = tmp 机制被破坏，硬红。
			if loserTmps[e.Name()] {
				toleratedResidue++
				continue
			}
			t.Fatalf("stale materialization temp residue (not a rename loser's own tmp = tmp mechanism broken): %s", e.Name())
		}
		if strings.HasSuffix(e.Name(), ".damaged") {
			t.Fatalf("archive moved aside as damaged during concurrent materialization (plain_bytes mismatch = tmp collision): %s", e.Name())
		}
	}
	t.Logf("concurrent materialize: %d workers, final bytes=%d (worker %d's intact payload), rename-race losers=%d (loser-tmp residue tolerated=%d), no unexpected tmp residue, no .damaged", workers, len(got), matched, raced, toleratedResidue)
}
