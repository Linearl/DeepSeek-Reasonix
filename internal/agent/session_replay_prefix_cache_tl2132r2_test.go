package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2132 R2（观察期复发，r1 的另一面）：r1 断掉了 listing 投影的锁内全量
// 解码，但复发现场（desktop.log 2026-12-11 16:29:32-16:30:49）显示 full
// load 本身仍是全价——2650 条 collab 会话 80 秒被 mode=full 加载 45+ 次，
// 每次 transcript_read 440-915ms，load:full 连环互踩（wait_ms 252~1450），
// save 被挤到秒级，切 tab 撞 60s 超时横幅。机制根因：tl1227 读侧单路径化
// 退役 schema-2 图重放后，load 路径不再产出 sessionEventLogState，P18-R1
// 的图缓存读侧在主线上永远 miss——每个消费者每次 LoadSession 都是全量
// wire 重放，在单把 save-path 互斥锁上串行成风暴。
//
// 修（失败模式⑥治标转源头）：schema-1 重放前缀缓存 + 尾部增量重放。
// 重复 load 从 O(全量) 收敛为 O(增量)+O(条数浅拷贝)。
//
// 本文件断言（破坏即红）：
//  1. TestTl2132R2GrowingLogLoadsStayBounded —— 16 次「append→load」连环
//     （直播会话现场形态）总耗时有上界。只用修前已有 API（LoadSession/
//     appendSessionReplaceEvent/appendSessionAppendEvent/replaySession
//     EventLogWithContext），在修前代码上编译并红（16×全量重放），修后绿
//     （1×全量 + 15×尾部增量）。
//  2. TestTl2132R2PrefixCacheCounters —— counter 精断：8 次 append→load
//     全部走缓存扩展（extends=8、misses 增量为零）。
//  3. TestTl2132R2PrefixCacheSemantics —— 语义保持：byte-stable 命中、
//     同尺寸改写 mtime/头指纹守卫变红转全量、replace 尾记录正确重置转录、
//     damaged 尾返回有效前缀且损坏扩展不回存、缩文件 miss 全量自愈。
//  4. TestTl2132R2ConcurrentLoadsWhileAppending —— 并发读+直播写烟测。
//  5. TestTl2132R2GateOffRestoresFullReplay —— 回退开关钉住。

// buildTl2132R2LogSession 种一个 schema-1 原生事件日志（replace 首记录），
// 返回会话路径、消息总数与一次全量重放的实测耗时 D（校准用：红绿阈值都
// 吃 D）。
func buildTl2132R2LogSession(t *testing.T, dir string, msgs, payload int) (string, int, time.Duration) {
	t.Helper()
	path := filepath.Join(dir, "20260927-020815.856309600-collab.jsonl")
	// bulk 行用 assistant 角色：migrateLegacyProviderContent 只扫 user 消息
	// （既有每 load O(字节) 残余，非本件范围），种子全 user 会让红绿阈值混入
	// 与 decode 无关的正则扫描噪声。用户身份锚只在 i==0 留一条。
	rows := make([]provider.Message, 0, msgs)
	for i := 0; i < msgs; i++ {
		role := provider.RoleAssistant
		if i == 0 {
			role = provider.RoleUser
		}
		rows = append(rows, provider.Message{
			Role:    role,
			Content: strings.Repeat("tl2132r2-payload-", i%8) + strings.Repeat("x", payload),
			ID:      "M" + itoaTl2132R2(i),
		})
	}
	digest, err := digestSessionMessages(rows)
	if err != nil {
		t.Fatalf("digest seed transcript: %v", err)
	}
	if err := appendSessionReplaceEvent(path, rows, digest, 0, "tl2132r2-seed"); err != nil {
		t.Fatalf("seed replace event: %v", err)
	}
	logPath := store.SessionEventLog(path)
	started := time.Now()
	if _, replayErr := replaySessionEventLogWithContext(context.Background(), logPath, defaultSessionReplayLimits, newSessionTranscriptHasher()); replayErr != nil {
		t.Fatalf("calibration replay: %v", replayErr)
	}
	return path, msgs, time.Since(started)
}

// appendTl2132R2Message appends one live message the way the save path does:
// MessageIndex 必须等于当时的消息总数（链校验接缝）。
func appendTl2132R2Message(t *testing.T, path string, index int, content string, revision int64) {
	t.Helper()
	msg := provider.Message{Role: provider.RoleUser, Content: content, ID: "Mlive" + itoaTl2132R2(index)}
	digest, err := digestSessionMessages([]provider.Message{msg})
	if err != nil {
		t.Fatalf("digest append: %v", err)
	}
	if err := appendSessionAppendEvent(path, index, []provider.Message{msg}, digest, revision); err != nil {
		t.Fatalf("append event: %v", err)
	}
}

func itoaTl2132R2(i int) string {
	if i == 0 {
		return "0"
	}
	digits := ""
	for ; i > 0; i /= 10 {
		digits = string(rune('0'+i%10)) + digits
	}
	return digits
}

// loadTl2132R2UserTexts 返回加载结果的用户消息文本序列与 damaged 判定。
func loadTl2132R2UserTexts(t *testing.T, path string) ([]string, bool, error) {
	t.Helper()
	s, err := LoadSession(path)
	if err != nil {
		return nil, false, err
	}
	out := make([]string, 0, len(s.Messages))
	for _, m := range s.Messages {
		if m.Role == provider.RoleUser {
			out = append(out, m.Content)
		}
	}
	return out, s.eventLogDamaged, nil
}

// TestTl2132R2GrowingLogLoadsStayBounded 是破坏即红主测：16 次「直播追加→
// load」连环的总耗时有上界。上界自适应（r1 同款校准）：单次全量重放 D 由
// 本机实测，阈值 = 2D+1s。修前每次 load 都是全量重放，16 次 ≈ 16D ≫ 2D+1s
// （D≥150ms 时 2.4s vs 1.3s，红）；修后第 1 次全量、其余 15 次尾部增量
// （每次 ≈ 1 条记录解码 + O(条数) 浅拷贝），总 ≈ D+ε，绿。
func TestTl2132R2GrowingLogLoadsStayBounded(t *testing.T) {
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0") // tl2156 合并后本层降级为 tl2169 禁用态回退层——测试该层须关 tl2169
	dir := t.TempDir()
	msgs, payload := 600, 4096
	var path string
	var decode time.Duration
	for attempt := 0; attempt < 4; attempt++ {
		path, msgs, decode = buildTl2132R2LogSession(t, dir, msgs, payload)
		if decode >= 150*time.Millisecond {
			break
		}
		// Machine too fast for the payload: grow until one full replay is
		// unambiguously replay-bound (the assertion must be able to fail
		// against the pre-fix always-full-replay behavior).
		msgs *= 2
		payload *= 2
	}
	if decode < 150*time.Millisecond {
		t.Fatalf("calibration: full replay = %v after growth, want >= 150ms", decode)
	}

	// Prime: the first load pays the full replay and seeds the prefix cache
	// (post-fix). Pre-fix this is just another full replay.
	if _, _, err := loadTl2132R2UserTexts(t, path); err != nil {
		t.Fatalf("prime load: %v", err)
	}

	chainStart := time.Now()
	const chain = 16
	for i := 0; i < chain; i++ {
		appendTl2132R2Message(t, path, msgs+i, "live turn message for the growing log", int64(1+i))
		if _, _, err := loadTl2132R2UserTexts(t, path); err != nil {
			t.Fatalf("chained load %d: %v", i, err)
		}
	}
	chainElapsed := time.Since(chainStart)

	budget := 2*decode + time.Second
	if chainElapsed > budget {
		t.Fatalf("%d growing-log loads took %v; want <= %v (one full replay %v + slack). Every load paid a full wire replay of the grown log — the tl2132 R2 lock-storm source",
			chain, chainElapsed, budget, decode)
	}
}

// TestTl2132R2PrefixCacheCounters 是 counter 精断：8 次「追加→load」全部由
// 前缀缓存扩展服务（extends +8、misses 增量为零），且每次 load 的用户消息
// 序列长度与最新内容正确（转录身份不受缓存影响）。
func TestTl2132R2PrefixCacheCounters(t *testing.T) {
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0") // tl2156 合并后本层降级为 tl2169 禁用态回退层——测试该层须关 tl2169
	dir := t.TempDir()
	path, msgs, _ := buildTl2132R2LogSession(t, dir, 40, 128)

	_, _, extends0, _, _, _ := SessionReplayPrefixCacheStats()
	// Prime: full replay seeds the cache.
	if _, _, err := loadTl2132R2UserTexts(t, path); err != nil {
		t.Fatalf("prime load: %v", err)
	}

	const chain = 8
	for i := 0; i < chain; i++ {
		appendTl2132R2Message(t, path, msgs+i, "counter live message", int64(1+i))
		texts, damaged, err := loadTl2132R2UserTexts(t, path)
		if err != nil || damaged {
			t.Fatalf("chained load %d: err=%v damaged=%v", i, err, damaged)
		}
		if got, want := len(texts), 1+i+1; got != want {
			t.Fatalf("load %d user messages = %d, want %d", i, got, want)
		}
		if tail := texts[len(texts)-1]; tail != "counter live message" {
			t.Fatalf("load %d newest user message = %q", i, tail)
		}
	}

	_, _, extends1, _, _, _ := SessionReplayPrefixCacheStats()
	if extends1-extends0 != chain {
		t.Fatalf("prefix cache extends = %d, want %d (each growing load must extend the cached prefix)", extends1-extends0, chain)
	}
}

// TestTl2132R2PrefixCacheSemantics 钉语义保持面：
//  a. byte-stable（不追加再 load）命中缓存且转录一致；
//  b. 同尺寸改写（mtime 变）→ 守卫转红 → 全量重放给出新内容；
//  c. 尾部 replace 记录 → 转录重置为 replace 载荷（与全量重放同语义），
//     且重置后的 byte-stable load 保持服务同一转录；
//  d. damaged 尾（撕一行垃圾）→ 返回损坏前有效前缀且 damaged=true；
//     损坏的扩展不回存（缓存里的前缀仍是损坏前位置，每次 load 重付撕裂
//     尾的小额解码），直到 heal 换代走全量；
//  e. 缩文件（轮转/重写）→ miss → 全量重放自愈。
func TestTl2132R2PrefixCacheSemantics(t *testing.T) {
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0") // tl2156 合并后本层降级为 tl2169 禁用态回退层——测试该层须关 tl2169
	dir := t.TempDir()
	path, _, _ := buildTl2132R2LogSession(t, dir, 12, 64)
	logPath := store.SessionEventLog(path)

	// (a) byte-stable hit serves the identical transcript.
	if _, _, err := loadTl2132R2UserTexts(t, path); err != nil {
		t.Fatalf("seed load: %v", err)
	}
	texts1, damaged1, err := loadTl2132R2UserTexts(t, path)
	if err != nil || damaged1 {
		t.Fatalf("stable load: err=%v damaged=%v", err, damaged1)
	}
	if len(texts1) != 1 || texts1[0] == "" {
		t.Fatalf("stable load user texts = %d entries, want the single seed anchor", len(texts1))
	}

	// (b) same-size rewrite with a different head record: the mtime + head
	// probe must fail the cache and serve the fresh content.
	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	rowsB := []provider.Message{{Role: provider.RoleUser, Content: "rewritten transcript", ID: "MRW1"}}
	digestB, derr := digestSessionMessages(rowsB)
	if derr != nil {
		t.Fatalf("digest rewrite: %v", derr)
	}
	wire, merr := json.Marshal(sessionEventRecord{
		SchemaVersion: sessionEventSchemaVersion,
		Type:          sessionEventTypeReplace,
		Revision:      1,
		BaseRevision:  0,
		MessageIndex:  0,
		Messages:      rowsB,
		ContentDigest: digestString(digestB),
		Reason:        "tl2132r2-same-size-rewrite",
	})
	if merr != nil {
		t.Fatalf("marshal rewrite record: %v", merr)
	}
	pad := len(logBytes) - len(wire) - 1
	if pad < 0 {
		t.Fatalf("rewrite seed larger than original log; shrink the seed transcript")
	}
	rewritten := append(append([]byte(nil), wire...), '\n')
	rewritten = append(rewritten, []byte(strings.Repeat(" ", pad))...) // size-preserving whitespace tail
	if werr := os.WriteFile(logPath, rewritten, 0o600); werr != nil {
		t.Fatalf("rewrite log: %v", werr)
	}
	texts2, damaged2, err := loadTl2132R2UserTexts(t, path)
	if err != nil || damaged2 {
		t.Fatalf("post-rewrite load: err=%v damaged=%v", err, damaged2)
	}
	if len(texts2) != 1 || texts2[0] != "rewritten transcript" {
		t.Fatalf("same-size rewrite served stale content: %+v", texts2)
	}

	// (b2) growing rewrite that keeps the same FIRST message (the recovery
	// consolidate promote shape): the file grows, the 128-byte head probe is
	// identical (same schema/type/prefix of message one), so a head-only
	// guard would wrongly extend into the middle of the new record and serve
	// the stale prefix as damaged. The damaged-extension-miss contract must
	// send this to the full replay, which returns the honest new transcript.
	rowsB2 := []provider.Message{
		{Role: provider.RoleUser, Content: "promoted turn one", ID: "MP1"},
		{Role: provider.RoleAssistant, Content: "promoted reply", ID: "MP2"},
		{Role: provider.RoleUser, Content: "promoted turn two", ID: "MP3"},
	}
	digestB2, derr2 := digestSessionMessages(rowsB2)
	if derr2 != nil {
		t.Fatalf("digest promote: %v", derr2)
	}
	wireB2, merr2 := json.Marshal(sessionEventRecord{
		SchemaVersion: sessionEventSchemaVersion,
		Type:          sessionEventTypeReplace,
		Revision:      2,
		BaseRevision:  1,
		MessageIndex:  0,
		Messages:      rowsB2,
		ContentDigest: digestString(digestB2),
		Reason:        "tl2132r2-growing-rewrite",
	})
	if merr2 != nil {
		t.Fatalf("marshal promote record: %v", merr2)
	}
	if werr := os.WriteFile(logPath, append(append([]byte(nil), wireB2...), '\n'), 0o600); werr != nil {
		t.Fatalf("growing rewrite: %v", werr)
	}
	textsB2, damagedB2, err := loadTl2132R2UserTexts(t, path)
	if err != nil || damagedB2 {
		t.Fatalf("growing-rewrite load: err=%v damaged=%v", err, damagedB2)
	}
	if len(textsB2) != 2 || textsB2[0] != "promoted turn one" {
		t.Fatalf("growing rewrite served stale or wrong transcript: %+v", textsB2)
	}

	// (c) a replace record inside the tail resets the transcript (the fold
	// the full replay applies), and the cache keeps serving it correctly.
	rowsC := []provider.Message{
		{Role: provider.RoleUser, Content: "reset base", ID: "MR2a"},
		{Role: provider.RoleAssistant, Content: "reset answer", ID: "MR2b"},
	}
	digestC, _ := digestSessionMessages(rowsC)
	if err := appendSessionReplaceEvent(path, rowsC, digestC, 1, "tl2132r2-tail-replace"); err != nil {
		t.Fatalf("tail replace: %v", err)
	}
	texts3, damaged3, err := loadTl2132R2UserTexts(t, path)
	if err != nil || damaged3 {
		t.Fatalf("tail-replace load: err=%v damaged=%v", err, damaged3)
	}
	if len(texts3) != 1 || texts3[0] != "reset base" {
		t.Fatalf("tail replace did not reset the transcript: %+v", texts3)
	}
	// The next load (byte-stable now) must serve the same reset transcript.
	texts4, _, err := loadTl2132R2UserTexts(t, path)
	if err != nil || len(texts4) != 1 || texts4[0] != "reset base" {
		t.Fatalf("stable load after tail replace drifted: %+v err=%v", texts4, err)
	}

	// (e) shrink (rotation/rewrite-compact shape) must miss and recover via
	// a full replay of the shorter log.
	rowsE := []provider.Message{{Role: provider.RoleUser, Content: "compacted transcript", ID: "MC1"}}
	digestE, _ := digestSessionMessages(rowsE)
	if err := appendSessionReplaceEvent(path, rowsE, digestE, 2, "tl2132r2-pre-compact"); err != nil {
		t.Fatalf("pre-compact append: %v", err)
	}
	if _, _, err := loadTl2132R2UserTexts(t, path); err != nil {
		t.Fatalf("pre-compact load: %v", err)
	}
	if err := os.Truncate(logPath, 0); err != nil {
		t.Fatalf("truncate log: %v", err)
	}
	if err := appendSessionReplaceEvent(path, rowsE, digestE, 2, "tl2132r2-compact"); err != nil {
		t.Fatalf("compact rewrite: %v", err)
	}
	texts5, damaged5, err := loadTl2132R2UserTexts(t, path)
	if err != nil || damaged5 {
		t.Fatalf("post-shrink load: err=%v damaged=%v", err, damaged5)
	}
	if len(texts5) != 1 || texts5[0] != "compacted transcript" {
		t.Fatalf("shrink recovery served stale content: %+v", texts5)
	}

	// (d) damaged tail: re-seed a clean one-record log, cache it, then tear
	// the tail. The load returns the valid prefix with damaged=true; the
	// damaged extension is not cached, so the next load re-pays the small
	// torn-tail decode with the identical verdict (the heal chain's shape).
	if err := os.Remove(logPath); err != nil {
		t.Fatalf("remove log for damage phase: %v", err)
	}
	rowsD := []provider.Message{{Role: provider.RoleUser, Content: "damage base", ID: "MD1"}}
	digestD, _ := digestSessionMessages(rowsD)
	if err := appendSessionReplaceEvent(path, rowsD, digestD, 0, "tl2132r2-damage-base"); err != nil {
		t.Fatalf("damage base: %v", err)
	}
	if _, _, err := loadTl2132R2UserTexts(t, path); err != nil {
		t.Fatalf("damage-base load: %v", err)
	}
	f, openErr := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if openErr != nil {
		t.Fatalf("open log for damage: %v", openErr)
	}
	_, werr := f.WriteString(`{"schema_version":1,"type":"append","revision":1,"base_revision":0,"message_index":1,"messages":[{"role":"user","content":"tor`)
	_ = f.Close()
	if werr != nil {
		t.Fatalf("write torn line: %v", werr)
	}
	textsD, damagedD, err := loadTl2132R2UserTexts(t, path)
	if err != nil {
		t.Fatalf("damaged load: %v", err)
	}
	if !damagedD {
		t.Fatalf("torn tail must report damaged=true")
	}
	if len(textsD) != 1 || textsD[0] != "damage base" {
		t.Fatalf("damaged load lost the valid prefix: %+v", textsD)
	}
	// Second load: identical verdict (the damaged extension stays uncached),
	// no error, prefix intact.
	textsD2, damagedD2, err := loadTl2132R2UserTexts(t, path)
	if err != nil || !damagedD2 || len(textsD2) != 1 || textsD2[0] != "damage base" {
		t.Fatalf("repeat damaged load drifted: %+v damaged=%v err=%v", textsD2, damagedD2, err)
	}
}

// TestTl2132R2ConcurrentLoadsWhileAppending 是并发烟测：一个写方按直播节奏
// 追加，多个读者并发 LoadSession。所有读者都拿到有效转录（长度下界、无
// 错误、无 damaged、无死锁）——锁上串行的是廉价扩展而非全量重放。
func TestTl2132R2ConcurrentLoadsWhileAppending(t *testing.T) {
	t.Setenv("REASONIX_EVENT_LOG_REPLAY_CACHE", "0") // tl2156 合并后本层降级为 tl2169 禁用态回退层——测试该层须关 tl2169
	dir := t.TempDir()
	path, msgs, _ := buildTl2132R2LogSession(t, dir, 24, 128)

	if _, _, err := loadTl2132R2UserTexts(t, path); err != nil {
		t.Fatalf("prime load: %v", err)
	}

	const readers = 6
	const rounds = 8
	done := make(chan error, readers)
	var wg sync.WaitGroup
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for i := 0; i < rounds; i++ {
			appendTl2132R2Message(t, path, msgs+i, "concurrent live message", int64(1+i))
			time.Sleep(2 * time.Millisecond)
		}
	}()
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds*2; i++ {
				s, err := LoadSession(path)
				if err != nil {
					done <- err
					return
				}
				if s.eventLogDamaged {
					done <- errors.New("concurrent load reported a damaged log")
					return
				}
				if len(s.Messages) < msgs {
					done <- errors.New("concurrent load lost messages")
					return
				}
			}
		}()
	}
	wg.Wait()
	<-writerDone
	select {
	case err := <-done:
		t.Fatalf("concurrent reader failed: %v", err)
	default:
	}
}

// TestTl2132R2GateOffRestoresFullReplay 钉回退开关：REASONIX_REPLAY_PREFIX_
// CACHE=0 时扩展计数不动（每次 load 都是全量重放），转录结果不变。
func TestTl2132R2GateOffRestoresFullReplay(t *testing.T) {
	dir := t.TempDir()
	path, msgs, _ := buildTl2132R2LogSession(t, dir, 16, 64)
	t.Setenv("REASONIX_REPLAY_PREFIX_CACHE", "0")

	if _, _, err := loadTl2132R2UserTexts(t, path); err != nil {
		t.Fatalf("prime load: %v", err)
	}
	_, _, extends0, _, _, _ := SessionReplayPrefixCacheStats()
	for i := 0; i < 4; i++ {
		appendTl2132R2Message(t, path, msgs+i, "gate-off live message", int64(1+i))
		texts, damaged, err := loadTl2132R2UserTexts(t, path)
		if err != nil || damaged {
			t.Fatalf("gate-off load %d: err=%v damaged=%v", i, err, damaged)
		}
		if got, want := len(texts), 1+i+1; got != want {
			t.Fatalf("gate-off load %d user messages = %d, want %d", i, got, want)
		}
	}
	_, _, extends1, _, _, _ := SessionReplayPrefixCacheStats()
	if extends1 != extends0 {
		t.Fatalf("gate-off extends grew by %d, want 0 (the gate must restore the always-full-replay path)", extends1-extends0)
	}
}
