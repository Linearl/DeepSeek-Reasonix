package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/tool"
)

// tl2394 隔离复测（工具级）：并行编辑时快照校验与外部写入冲突，调研08
// 复核退回件。全部样本走真实读写入口（edit_file / multi_edit 的 Execute，
// 含 expected 乐观基线与 overlay 路线）；外部写者 = 裸 os.WriteFile（模拟
// 外部编辑器，不取租约、不进账本、不过门禁）。竞态样本按固定顺序（外部
// 写 → RX 写）复现三次，每次把最终文件逐字节与期望串全等比对。
// 注意：原表「S1 非重叠直接合并」只在工具级成立；默认管道级还有门禁快照
// 过滤（见 agent 包同名复测文件）。
const t2394Initial = "标题\n甲\n尾注\n"

func t2394Seed(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func t2394ExternalWrite(t *testing.T, path, content string) {
	t.Helper()
	// 外部编辑器落盘：不走 RX 的租约、账本与门禁，只改磁盘字节。
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func t2394ExpectBytes(t *testing.T, path, want, label string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("%s: final bytes diverge (label=%s)\n got: %q\nwant: %q", path, label, got, want)
	}
}

func t2394Edit(t *testing.T, path, oldString, newString, expected string) (string, error) {
	t.Helper()
	args := map[string]any{"path": path, "old_string": oldString, "new_string": newString}
	if expected != "" {
		args["expected"] = expected
	}
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return editFile{}.Execute(context.Background(), raw)
}

func t2394DiagnosticCode(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		return ""
	}
	var opErr *tool.OperationError
	if !errors.As(err, &opErr) {
		return ""
	}
	return opErr.Diagnostic.Code
}

// E1 竞态样本（×3）。配置：默认工具面（无 expected、门禁在管道级另测）。
// 写者身份：外部编辑器改同一行（校验前注入）→ RX edit_file。
// 预期：old_string 在当前内容已不存在 → 拒（WriteEvidenceStale），
// 文件保持外部内容，无部分写入。
func TestTL2394ExternalSameRegionWriteBeforeCheckRejects(t *testing.T) {
	const external = "标题\n乙\n尾注\n" // 外部编辑器把目标行改成不含旧目标的字
	for attempt := 1; attempt <= 3; attempt++ {
		path := t2394Seed(t, "same-region.txt", t2394Initial)
		t2394ExternalWrite(t, path, external)
		_, err := t2394Edit(t, path, "甲", "甲A", "")
		if err == nil {
			t.Fatalf("attempt %d: an edit over an externally rewritten region must fail", attempt)
		}
		if code := t2394DiagnosticCode(t, err); code != tool.WriteEvidenceStale {
			t.Fatalf("attempt %d: diagnostic code = %q (%v), want %s", attempt, code, err, tool.WriteEvidenceStale)
		}
		if !strings.Contains(err.Error(), "old_string not found") {
			t.Fatalf("attempt %d: error must name the miss: %v", attempt, err)
		}
		t2394ExpectBytes(t, path, external, "attempt "+string(rune('0'+attempt)))
	}
}

// E2 竞态样本（×3）。配置：默认工具面，无 expected、无令牌。
// 写者身份：外部编辑器只改尾注行（校验前注入）→ RX edit_file 改中间行。
// 预期：非重叠改动在工具级直接合并成功（调研08 S1 在工具级成立）；
// 最终字节 = 双方改动都保留。
func TestTL2394ExternalDisjointWriteBeforeCheckMerges(t *testing.T) {
	const external = "标题\n甲\n尾注B\n"
	for attempt := 1; attempt <= 3; attempt++ {
		path := t2394Seed(t, "disjoint.txt", t2394Initial)
		t2394ExternalWrite(t, path, external)
		if _, err := t2394Edit(t, path, "甲", "甲A", ""); err != nil {
			t.Fatalf("attempt %d: a disjoint external change must not block the edit: %v", attempt, err)
		}
		t2394ExpectBytes(t, path, "标题\n甲A\n尾注B\n", "attempt "+string(rune('0'+attempt)))
	}
}

// E3a 竞态样本（×3）。配置：显式乐观写入——expected 携带调用方记忆中的
// 旧基线。写者身份：外部编辑器改中间行（校验前注入）→ RX edit_file。
// 预期：expected 与磁盘内容失配 → "stale content" 拒绝（乐观写中止），
// 文件保持外部内容。
func TestTL2394OptimisticStaleExpectedRejects(t *testing.T) {
	const external = "标题\n乙\n尾注\n"
	for attempt := 1; attempt <= 3; attempt++ {
		path := t2394Seed(t, "expected-stale.txt", t2394Initial)
		t2394ExternalWrite(t, path, external)
		_, err := t2394Edit(t, path, "甲", "甲A", t2394Initial)
		if err == nil {
			t.Fatalf("attempt %d: a stale expected baseline must abort the optimistic write", attempt)
		}
		if !strings.Contains(err.Error(), "stale content") {
			t.Fatalf("attempt %d: want the optimistic stale-content error, got: %v", attempt, err)
		}
		t2394ExpectBytes(t, path, external, "attempt "+string(rune('0'+attempt)))
	}
}

// E3b 对照（×1）。expected = 外部写后的真实内容 → 知情覆盖成功：
// 调用方见过当前内容后仍选择替换，最终字节只有 RX 的编辑生效。
func TestTL2394OptimisticFreshExpectedApplies(t *testing.T) {
	path := t2394Seed(t, "expected-fresh.txt", t2394Initial)
	const external = "标题\n乙\n尾注\n"
	t2394ExternalWrite(t, path, external)
	if _, err := t2394Edit(t, path, "乙", "甲新", external); err != nil {
		t.Fatalf("an expected baseline matching disk must apply: %v", err)
	}
	t2394ExpectBytes(t, path, "标题\n甲新\n尾注\n", "informed overwrite")
}

// E3c 空白对照（×1）。expected = 全空白串：按实现（TrimSpace 判空）与
// 缺省参数等价——外部写不同区时照常合并，不产生乐观拒绝。
func TestTL2394BlankExpectedBehavesAsOmitted(t *testing.T) {
	path := t2394Seed(t, "expected-blank.txt", t2394Initial)
	t2394ExternalWrite(t, path, "标题\n甲\n尾注B\n")
	if _, err := t2394Edit(t, path, "甲", "甲A", "   \n\t"); err != nil {
		t.Fatalf("a blank baseline must behave as omitted: %v", err)
	}
	t2394ExpectBytes(t, path, "标题\n甲A\n尾注B\n", "blank expected merges")
}

// E3d 对照（×1）。expected 只差结尾换行也必须拒：乐观基线是严格字节
// 全等（判空用 TrimSpace，比对不 trim、无容错）。
func TestTL2394ExpectedIsByteExact(t *testing.T) {
	path := t2394Seed(t, "expected-exact.txt", t2394Initial)
	_, err := t2394Edit(t, path, "甲", "甲A", "标题\n甲\n尾注")
	if err == nil || !strings.Contains(err.Error(), "stale content") {
		t.Fatalf("a baseline missing the trailing newline must be rejected, got: %v", err)
	}
	t2394ExpectBytes(t, path, t2394Initial, "byte-exact baseline keeps file")
}

// E3e 对照（×1）。expected 非空但文件不存在：拒绝乐观写（不是当作空文件
// 放行）。
func TestTL2394ExpectedOnMissingFileRefuses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.txt")
	_, err := t2394Edit(t, path, "甲", "甲A", "曾经的内容\n")
	if err == nil || !strings.Contains(err.Error(), "refusing optimistic write") {
		t.Fatalf("an optimistic write against a missing file must refuse, got: %v", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("the refusal must not create the file: %v", statErr)
	}
}

// E4a 竞态样本（×3）。配置：multi_edit 默认原子语义（skipFailed 关）。
// 写者身份：外部编辑器改第 2 步的目标行（校验前注入）→ RX multi_edit 三步批。
// 预期：第 2 步 old_string 失配 → 整批原子拒绝，文件保持外部内容，
// 前后步骤都不落盘（无部分写入）。
func TestTL2394MultiEditMidBatchExternalConflictStaysAtomic(t *testing.T) {
	const external = "标题\n乙\n尾注\n"
	for attempt := 1; attempt <= 3; attempt++ {
		path := t2394Seed(t, "multi-atomic.txt", t2394Initial)
		t2394ExternalWrite(t, path, external)
		_, err := runMultiEdit(t, multiEdit{}, path, []map[string]any{
			{"old_string": "标题", "new_string": "标题X"},
			{"old_string": "甲", "new_string": "甲B"},
			{"old_string": "尾注", "new_string": "尾注X"},
		})
		if err == nil {
			t.Fatalf("attempt %d: a mid-batch conflict must abort the whole batch", attempt)
		}
		if !strings.Contains(err.Error(), "edit 2:") || !strings.Contains(err.Error(), "old_string not found") {
			t.Fatalf("attempt %d: the per-step error must surface: %v", attempt, err)
		}
		t2394ExpectBytes(t, path, external, "attempt "+string(rune('0'+attempt)))
	}
}

// E4b 对照（×1）。同 E4a 但 skipFailed 开（tl-1218 ③ 实验开关）：
// 失败步跳过、其余步骤应用、文件落盘并带逐条报告——部分写入是该开关
// 的显式语义，不是默认行为。
func TestTL2394MultiEditSkipFailedPartiallyApplies(t *testing.T) {
	const external = "标题\n乙\n尾注\n"
	path := t2394Seed(t, "multi-skip.txt", t2394Initial)
	t2394ExternalWrite(t, path, external)
	out, err := runMultiEdit(t, multiEdit{skipFailed: true}, path, []map[string]any{
		{"old_string": "标题", "new_string": "标题X"},
		{"old_string": "甲", "new_string": "甲B"},
		{"old_string": "尾注", "new_string": "尾注X"},
	})
	if err != nil {
		t.Fatalf("skip-failed mode must not abort: %v", err)
	}
	for _, want := range []string{"2 edits applied", "edit 2: failed:", "old_string not found"} {
		if !strings.Contains(out, want) {
			t.Fatalf("report must carry %q, got:\n%s", want, out)
		}
	}
	t2394ExpectBytes(t, path, "标题X\n乙\n尾注X\n", "skip-failed partial apply")
}

// E4c 竞态样本（×3）。外部编辑器改尾注（批外区域，校验前注入）：
// 三步批全部命中 → 合并成功，外部改动保留。
func TestTL2394MultiEditDisjointExternalChangeMerges(t *testing.T) {
	const external = "标题\n甲\n尾注B\n"
	for attempt := 1; attempt <= 3; attempt++ {
		path := t2394Seed(t, "multi-disjoint.txt", t2394Initial)
		t2394ExternalWrite(t, path, external)
		if _, err := runMultiEdit(t, multiEdit{}, path, []map[string]any{
			{"old_string": "标题", "new_string": "标题X"},
			{"old_string": "甲", "new_string": "甲B"},
		}); err != nil {
			t.Fatalf("attempt %d: a disjoint external change must not block the batch: %v", attempt, err)
		}
		t2394ExpectBytes(t, path, "标题X\n甲B\n尾注B\n", "attempt "+string(rune('0'+attempt)))
	}
}

// E5a 反例（×1，任务书点名的「甲A 仍含甲」）。写者身份：RX A 与 RX B
// 都是真实 edit_file 入口；B 持旧读知识、无门禁（工具级隔离面）。
// A 把「甲」→「甲A」后，B 的 old_string=「甲」仍精确命中「甲A」中的
// 子串且唯一 → 叠写成功，最终「甲BA」：A 的改动被揉进 B 的替换。
// 这就是调研08 竞品样本的缺陷形态——RX 工具级（无门禁）同样存在，
// 防线在管道级快照门禁（见 agent 包复测：B 会被门禁拦下强制重读）。
func TestTL2394OldTargetStillInsideReplacementOverlapsAtToolLevel(t *testing.T) {
	path := t2394Seed(t, "overlap.txt", t2394Initial)
	if _, err := t2394Edit(t, path, "甲", "甲A", ""); err != nil {
		t.Fatalf("writer A must apply: %v", err)
	}
	// B 没有重读，仍用旧知识 old=甲 发起编辑。
	out, err := t2394Edit(t, path, "甲", "甲B", "")
	if err != nil {
		t.Fatalf("tool level: a stale writer whose old target is still a unique substring must apply: %v", err)
	}
	// 命中必须是精确子串命中，不是 fuzzy 兜底——匹配语义变了结论就不成立。
	if strings.Contains(out, "(fuzzy match)") {
		t.Fatalf("the overlap must be an exact substring hit, got a fuzzy match:\n%s", out)
	}
	t2394ExpectBytes(t, path, "标题\n甲BA\n尾注\n", "stale writer overlapped A's edit")
}

// E5b 对照（×1，任务书点名的「不含旧目标的替代串」）。A 改「甲」→「乙」
// 后，B 的 old_string=「甲」零精确命中、窄 fuzzy（尾空白/tab/行号前缀）
// 也不命中 → oldStringNotFoundError 拒，文件保持 A 的结果。替代串不含
// 旧目标时，工具级也不再给旧知识写者叠写机会。
func TestTL2394ReplacementWithoutOldTargetRejectsStaleWriter(t *testing.T) {
	path := t2394Seed(t, "no-overlap.txt", t2394Initial)
	if _, err := t2394Edit(t, path, "甲", "乙", ""); err != nil {
		t.Fatalf("writer A must apply: %v", err)
	}
	_, err := t2394Edit(t, path, "甲", "甲B", "")
	if err == nil {
		t.Fatal("a stale writer must not find a target that no longer exists")
	}
	if code := t2394DiagnosticCode(t, err); code != tool.WriteEvidenceStale {
		t.Fatalf("diagnostic code = %q (%v), want %s", code, err, tool.WriteEvidenceStale)
	}
	t2394ExpectBytes(t, path, "标题\n乙\n尾注\n", "stale writer rejected cleanly")
}

// t2394RaceOverlay 是 FileOverlay 的最小测试实现，用于演示 overlay
// （未保存缓冲）路线「全部校验过后、写应用前」的注入点：WriteTextFile
// 是 src.write 的最后一个校验（assertUnchanged）之后的真实生产接口，
// 在它内部先落一笔外部磁盘写，再应用缓冲写。
type t2394RaceOverlay struct {
	buffer   string
	external string
	raceArm  bool
	diskPath string
}

func (o *t2394RaceOverlay) ReadTextFile(context.Context, string) (string, bool) {
	if o.buffer == "" {
		return "", false
	}
	return o.buffer, true
}

func (o *t2394RaceOverlay) WriteTextFile(_ context.Context, _ string, content string) (bool, error) {
	if o.raceArm {
		// 外部编辑器恰在此刻把旧内容存盘（最终校验已全部通过）。
		if err := os.WriteFile(o.diskPath, []byte(o.external), 0o644); err != nil {
			return false, err
		}
		o.raceArm = false
	}
	o.buffer = content
	return true, nil
}

// E6 边界演示（×1）。overlay 路线下校验与写入之间注入外部磁盘写：
// 工具报成功、缓冲拿到工具产物、磁盘是外部内容——三者如实断言。
// 语义边界（写进结论）：宿主随后保存缓冲会覆盖外部改动，所以该窗口的
// 最终裁决权在宿主存盘动作；纯磁盘路线的等价窗口（assertUnchanged →
// 原子改名之间）无生产接缝，本复测未注入（列入未覆盖）。
func TestTL2394OverlayRouteExternalDiskWriteLandsAfterChecks(t *testing.T) {
	path := t2394Seed(t, "overlay-race.txt", t2394Initial)
	overlay := &t2394RaceOverlay{buffer: t2394Initial, external: "标题\n甲\n外部编辑器已存盘\n", raceArm: true, diskPath: path}
	e := editFile{overlay: overlay}
	raw, err := json.Marshal(map[string]any{"path": path, "old_string": "甲", "new_string": "甲A"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Execute(context.Background(), raw); err != nil {
		t.Fatalf("the overlay-route edit must succeed: %v", err)
	}
	if overlay.buffer != "标题\n甲A\n尾注\n" {
		t.Fatalf("buffer = %q, want the tool's product", overlay.buffer)
	}
	t2394ExpectBytes(t, path, "标题\n甲\n外部编辑器已存盘\n", "external write landed between the last check and the buffer write")
}
