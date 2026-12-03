package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl1987 验收矩阵（派单书 W 节 + 任务书四条验收）：
//  1. 跨进程时序（模拟旧 writer 晚到）→ 盖写被拒且留痕，新 lineage 完整
//     —— TestTL1987PromotionDeclinedWhenDiskLineageIsYoungerGeneration（转正闸）
//     + TestTL1987ConsolidationDeclinesYoungerDiskOnDefaultPath（合并默认路径）；
//  2. 正常单进程读写零回归 —— TestTL1987PromotionAllowsLegacyOlderAndSameGeneration
//     （不可解析 meta / legacy 0 / 更老 / 同代际全放行）+ 既有 1390/1964 转正族
//     测试全绿（包级跑）；
//  3. 破坏即红 —— 每条拒绝腿都以闸存在为前提：移除 PromoteRecoveryBranchToMain
//     的闸调用 → 转正拒绝腿红；移除 guardLineageGenerationOverwrite 的代际比较
//     → TestTL1987GuardScalarTable 红；移除合并默认路径的闸 → 合并拒绝腿红；
//  4. 与 tl1983 边界（同进程错配不误伤）—— TestTL1987GuardScalarTable 的
//     same-generation 腿：WriterID 不同（同进程双 lineage 双视图）但 StartedAt
//     相等 ⇒ 闸放行；判定只进代际标量，内容/前缀/身份一概不进。

// writeTL1987Meta 写一份最小可解析 BranchMeta JSON（代际标量可控）。
func writeTL1987Meta(t *testing.T, path string, startedAt int64, writerID string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"id":                BranchID(path),
		"writer_id":         writerID,
		"writer_started_at": startedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.SessionMeta(path), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// withTL1987ProcessGeneration 把「本进程出生时刻」钉成指定值（测试替身）。
func withTL1987ProcessGeneration(t *testing.T, startedAt int64) {
	t.Helper()
	prev := sessionWriterStartedAt
	sessionWriterStartedAt = startedAt
	t.Cleanup(func() { sessionWriterStartedAt = prev })
}

// captureTL1987Logs 收集 slog 输出供断言（留痕验收：双代际标量必须齐）。
func captureTL1987Logs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// 现场同形（tl1968 归因③）：主文件持有新代际进程的落盘 lineage（现场的
// diet 884），旧代际进程晚到想把自己旧 lineage 的副本转正回主名（现场的
// 540 盖回）。闸必须拒绝：主字节完整（884 不丢）、副本完整（540 不丢）、
// 零半搬，且 slog 留双代际标量。
func TestTL1987PromotionDeclinedWhenDiskLineageIsYoungerGeneration(t *testing.T) {
	dir := seedTL1390Promotion(t, t.TempDir(), true, true)
	main := filepath.Join(dir, tl1390MainPath)
	copyPath := filepath.Join(dir, tl1390CopyPath)

	mine := SessionWriterStartedAt()
	// 盘上主 lineage 由「更新代际」（更晚出生的进程）落盘；本进程自带旧代际。
	writeTL1987Meta(t, main, mine+int64(time.Hour), "writer-new-38624")
	writeTL1987Meta(t, copyPath, mine, "writer-old-36828")

	logs := captureTL1987Logs(t)
	_, err := PromoteRecoveryBranchToMain(copyPath, main)
	if !errors.Is(err, ErrLineageGenerationGuarded) {
		t.Fatalf("promotion must decline with the typed guard error, got %v", err)
	}

	// 新 lineage 完整：主字节一字未动，meta 保留新代际签名。
	raw, err := os.ReadFile(main)
	if err != nil || string(raw) != tl1390MainBytes {
		t.Fatalf("main lineage must stay intact after the decline: err=%v raw=%q", err, string(raw))
	}
	metaRaw, err := os.ReadFile(store.SessionMeta(main))
	if err != nil {
		t.Fatal(err)
	}
	var meta BranchMeta
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatalf("main meta must stay parseable: %v", err)
	}
	if meta.WriterStartedAt != mine+int64(time.Hour) || meta.WriterID != "writer-new-38624" {
		t.Fatalf("main meta must keep the younger generation signature: %+v", meta)
	}
	// 旧副本完整：拒绝后副本名全族原位（隔离状态不变，会话继续可用）。
	for _, p := range []struct{ path, want string }{
		{copyPath, tl1390CopyBytes},
		{store.SessionEventLog(copyPath), "events-new"},
		{store.SessionTurnEventLog(copyPath), "turns-new"},
	} {
		r, err := os.ReadFile(p.path)
		if err != nil || string(r) != p.want {
			t.Fatalf("copy sidecar must stay in place: %s err=%v raw=%q", p.path, err, string(r))
		}
	}
	// 零半搬：无 staging 残留（闸在任何字节移动之前拒绝）。
	assertNoStagingLeftovers(t, dir)

	// 留痕验收：双代际标量齐备（disk/writer 各自 started_at + writer_id）。
	line := logs.String()
	for _, want := range []string{
		"lineage generation guard",
		"disk_writer_started_at=" + strconv.FormatInt(mine+int64(time.Hour), 10),
		"disk_writer_id=writer-new-38624",
		"writer_started_at=" + strconv.FormatInt(mine, 10),
		"writer_id=" + SessionWriterID(),
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("guard trace must carry %q, log:\n%s", want, line)
		}
	}
}

// 正常单进程零回归：meta 不可解析（1390 纯文本 fixture 同形）、legacy 0
// （旧版无字段）、更老代际、同代际异 WriterID（1983 的同进程双视图形态）
// ——四腿全放行，转正照常落位。
func TestTL1987PromotionAllowsLegacyOlderAndSameGeneration(t *testing.T) {
	mine := SessionWriterStartedAt()
	cases := []struct {
		name      string
		stampMeta bool
		startedAt int64
		writerID  string
	}{
		{name: "unreadable plain-text meta passes", stampMeta: false},
		{name: "legacy zero started_at passes", stampMeta: true, startedAt: 0, writerID: "legacy-build"},
		{name: "older generation passes", stampMeta: true, startedAt: mine - 600_000, writerID: "older-writer"},
		{name: "same generation foreign writer passes (tl1983 boundary)", stampMeta: true, startedAt: mine, writerID: "same-process-other-lineage"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := seedTL1390Promotion(t, t.TempDir(), true, true)
			main := filepath.Join(dir, tl1390MainPath)
			copyPath := filepath.Join(dir, tl1390CopyPath)
			if tc.stampMeta {
				writeTL1987Meta(t, main, tc.startedAt, tc.writerID)
			}
			if _, err := PromoteRecoveryBranchToMain(copyPath, main); err != nil {
				t.Fatalf("promotion must not be blocked: %v", err)
			}
			raw, err := os.ReadFile(main)
			if err != nil || string(raw) != tl1390CopyBytes {
				t.Fatalf("promoted main must hold copy bytes: err=%v raw=%q", err, string(raw))
			}
			if _, err := os.Lstat(copyPath); !os.IsNotExist(err) {
				t.Fatalf("copy must be gone after promotion, lstat err=%v", err)
			}
		})
	}
}

// 闸标量单元表（破坏即红的比较逻辑钉）：只有 StartedAt 决定闸——1983 的
// 同进程错配（同代际、异 WriterID、内容任意）从这里被结构性排除。
func TestTL1987GuardScalarTable(t *testing.T) {
	mine := SessionWriterStartedAt()
	dir := t.TempDir()
	path := filepath.Join(dir, "topic.jsonl")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name      string
		startedAt int64
		writerID  string
		wantGuard bool
	}{
		{name: "younger disk generation guards", startedAt: mine + 1, writerID: "younger", wantGuard: true},
		{name: "same generation never guards even with foreign writer", startedAt: mine, writerID: "other-lineage-same-process"},
		{name: "older generation never guards", startedAt: mine - 1, writerID: "older"},
		{name: "legacy zero never guards", startedAt: 0, writerID: "legacy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeTL1987Meta(t, path, tc.startedAt, tc.writerID)
			meta, reason := guardLineageGenerationOverwrite(path)
			if tc.wantGuard && reason == "" {
				t.Fatalf("guard must decline (disk=%d mine=%d)", tc.startedAt, mine)
			}
			if !tc.wantGuard && reason != "" {
				t.Fatalf("guard must pass, reason=%q", reason)
			}
			if tc.wantGuard && meta.WriterID != tc.writerID {
				t.Fatalf("declined meta must carry the disk writer signature: %+v", meta)
			}
		})
	}
}

// 合并默认路径的代际闸：主 lineage 更新代际 + 赢家副本更全 → 默认合并必须
// 结构化阻止（不 rename、双方字节不变、留痕）；Force（用户裁决）豁免照常。
func TestTL1987ConsolidationDeclinesYoungerDiskOnDefaultPath(t *testing.T) {
	dir := t.TempDir()
	mainPath := seedMainTranscript(t, dir, "topic")
	base := loadSnapshot(t, mainPath)
	copyPath := forkCopyFromSnapshot(t, mainPath, base, []provider.Message{
		{Role: provider.RoleUser, Content: "recovered turn a"},
		{Role: provider.RoleAssistant, Content: "recovered reply b"},
	})
	mainCount := sessionMessageCount(t, mainPath)
	copyCount := sessionMessageCount(t, copyPath)

	mine := SessionWriterStartedAt()
	// 本进程钉成确定的老代际，主 lineage 由更新代际落盘（现场：另一实例的
	// diet/续写晚于本进程 fork）。
	withTL1987ProcessGeneration(t, mine-10_000)
	writeTL1987Meta(t, mainPath, mine, "writer-new-38624")

	logs := captureTL1987Logs(t)
	report, err := ConsolidateSessionRecoveryBranches(mainPath)
	if err != nil {
		t.Fatalf("consolidation must report the block structurally, not error: %v", err)
	}
	if !report.BlockedByNewerGeneration {
		t.Fatalf("BlockedByNewerGeneration = false, want true: %+v", report)
	}
	if report.Promoted || report.WinnerPath == "" {
		t.Fatalf("blocked run must not promote and must name the winner: %+v", report)
	}
	// 双方完整：主/副本转录条数与阻断前一致（零字节级移动）。
	if got := sessionMessageCount(t, mainPath); got != mainCount {
		t.Fatalf("main transcript after block = %d messages, want the untouched %d", got, mainCount)
	}
	if got := sessionMessageCount(t, copyPath); got != copyCount {
		t.Fatalf("copy transcript after block = %d messages, want the untouched %d", got, copyCount)
	}
	if !strings.Contains(logs.String(), "lineage generation guard") {
		t.Fatalf("decline must leave the dual-generation trace, log:\n%s", logs.String())
	}

	// Force（用户裁决）豁免：同现场下显式 Force 照常合并（不扩面到用户选择面）。
	forced, err := ConsolidateSessionRecoveryBranchesWithOptions(mainPath, ConsolidateOptions{Force: true})
	if err != nil {
		t.Fatalf("forced consolidation must proceed: %v", err)
	}
	if !forced.Promoted || forced.BlockedByNewerGeneration {
		t.Fatalf("forced run must promote past the guard: %+v", forced)
	}
}

// 破坏即红的对偶半边：闸的输入消失（双端都是 legacy 0）时放行——证明闸只
// 在「双端都有标量且盘上更新」时咬合，legacy 双向零成本。
func TestTL1987GuardInputsVanishPassThrough(t *testing.T) {
	dir := seedTL1390Promotion(t, t.TempDir(), true, true)
	main := filepath.Join(dir, tl1390MainPath)
	copyPath := filepath.Join(dir, tl1390CopyPath)
	withTL1987ProcessGeneration(t, 0)
	writeTL1987Meta(t, main, 0, "old-build-a")
	if _, err := PromoteRecoveryBranchToMain(copyPath, main); err != nil {
		t.Fatalf("zero-vs-zero must pass: %v", err)
	}
	raw, err := os.ReadFile(main)
	if err != nil || string(raw) != tl1390CopyBytes {
		t.Fatalf("promoted main must hold copy bytes: err=%v raw=%q", err, string(raw))
	}
}
