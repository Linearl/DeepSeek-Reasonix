package agent

// tl2397 出包前真实数据冒烟门（包165 出厂启动必崩事故的机制修复④）：出包链此前
// 没有任何一步「用真实数据跑一遍启动读路径」，合成夹具覆盖不到真实形态，第一次
// 真实运行就是用户装机（18/18 panic 判例，cursor.go:342）。细节与红线见 RELEASE-GUIDE 第六节。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2397RealDataSmokeMaxOtherSessions 是「无 cursor 会话」的采样上限：事故形态
// （带 cursor）全会话覆盖，其余只取最近修改的 N 个控总时长（验收线 ≤3 分钟）。
const tl2397RealDataSmokeMaxOtherSessions = 20

// tl2397RealDataSmokeMaxWalkDepth 限制源目录扫描深度（防符号链接环与误入
// 无关深树）；真实布局 projects/<工作区>/sessions/<file> 仅两层。
const tl2397RealDataSmokeMaxWalkDepth = 5

type tl2397SmokeSession struct {
	sessionPath string // 源侧主转录路径（…/<stem>.jsonl）
	hasCursor   bool   // 源侧存在 <stem>.events-cursor.json（事故形态）
}

type tl2397FileStamp struct {
	size    int64
	modTime time.Time
}

// tl2397ScanSourceSessions 扫描源目录下的主转录（store.IsSessionTranscriptName
// 口径，防 .events.jsonl / .turns.jsonl 等侧车以主转录身份入选），按「cursor
// 会话全取 + 其余按内容 mtime 取最近 N 个」取样。
func tl2397ScanSourceSessions(t *testing.T, src string) []tl2397SmokeSession {
	t.Helper()
	var all []tl2397SmokeSession
	walkErr := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			// 个别目录不可读（权限/占用）不致命：跳过并在取样行里可见。
			t.Logf("[smoke] scan skip %s: %v", path, err)
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			rel, relErr := filepath.Rel(src, path)
			if relErr == nil && rel != "." && strings.Count(rel, string(filepath.Separator)) >= tl2397RealDataSmokeMaxWalkDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if !store.IsSessionTranscriptName(d.Name()) {
			return nil
		}
		hasCursor := false
		if _, statErr := os.Stat(store.SessionEventCursor(path)); statErr == nil {
			hasCursor = true
		}
		all = append(all, tl2397SmokeSession{sessionPath: path, hasCursor: hasCursor})
		return nil
	})
	if walkErr != nil {
		t.Fatalf("扫描源目录失败（%s）: %v", src, walkErr)
	}
	if len(all) == 0 {
		t.Fatalf("源目录 %s 下没有扫到任何主转录会话——REASONIX_REALDATA_SMOKE_SRC 指向的目录形态不对（本机应为 %%APPDATA%%\\reasonix\\projects）", src)
	}
	var cursorSessions, otherSessions []tl2397SmokeSession
	for _, s := range all {
		if s.hasCursor {
			cursorSessions = append(cursorSessions, s)
		} else {
			otherSessions = append(otherSessions, s)
		}
	}
	// 其余会话：按内容最近修改降序（SessionContentModTime = checkpoint 与事件
	// 日志取新者——只看 checkpoint 会把活跃会话排到冷会话之后）。
	sort.Slice(otherSessions, func(i, j int) bool {
		return SessionContentModTime(otherSessions[i].sessionPath).After(
			SessionContentModTime(otherSessions[j].sessionPath))
	})
	if len(otherSessions) > tl2397RealDataSmokeMaxOtherSessions {
		otherSessions = otherSessions[:tl2397RealDataSmokeMaxOtherSessions]
	}
	selected := append(cursorSessions, otherSessions...)
	sort.Slice(selected, func(i, j int) bool { // 稳定读数顺序：cursor 会话在前
		if selected[i].hasCursor != selected[j].hasCursor {
			return selected[i].hasCursor
		}
		return selected[i].sessionPath < selected[j].sessionPath
	})
	return selected
}

// tl2397ReadSessionFileFamily 枚举一个会话在源侧的文件族：与主转录同目录、以
// 「<stem>.」为前缀的全部文件（checkpoint、事件日志、cursor、meta、索引、
// zst 归档、ckpt、审计侧车……）。读路径以 size+mtime 锚定 sidecar，漏拷任一
// 族员都可能让副本读偏——按前缀整族拷贝而不是按已知后缀清单。
func tl2397ReadSessionFileFamily(sessionPath string) (map[string]tl2397FileStamp, error) {
	dir := filepath.Dir(sessionPath)
	stem := strings.TrimSuffix(filepath.Base(sessionPath), store.SessionTranscriptSuffix)
	prefix := stem + "."
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("枚举会话文件族失败（%s）: %w", dir, err)
	}
	family := make(map[string]tl2397FileStamp)
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		info, statErr := e.Info()
		if statErr != nil {
			return nil, fmt.Errorf("stat 文件族成员失败（%s）: %w", filepath.Join(dir, e.Name()), statErr)
		}
		family[filepath.Join(dir, e.Name())] = tl2397FileStamp{size: info.Size(), modTime: info.ModTime()}
	}
	return family, nil
}

// tl2397CopySessionToTemp 把会话文件族整族拷入 dstDir 并逐个保留 mtime
// （cursor 以文件大小+修改时间为锚——丢 mtime 会静默回退全量重放路径、测不到
// 断点续放的崩溃路径）。源文件只以只读句柄打开、流式拷出。
// 返回副本侧主转录路径 + 打不开而被跳过的源文件集合：桌面在跑时，活跃会话的
// .lease.lock/.lease.json 等写侧互斥件可能被他进程独占（Windows 共享冲突连只读
// 都拒）；它们不参与启动读路径——跳过并从对账集合排除（调用方拿 skipped），
// 只有主转录本身打不开才是致命。
func tl2397CopySessionToTemp(t *testing.T, family map[string]tl2397FileStamp, dstDir string) (string, map[string]bool) {
	t.Helper()
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		t.Fatalf("mkdir 副本目录: %v", err)
	}
	var copiedSession string
	skipped := make(map[string]bool)
	for src, stamp := range family {
		in, err := os.Open(src) // 源侧唯一触碰：只读句柄
		if err != nil {
			if store.IsSessionTranscriptName(filepath.Base(src)) {
				t.Fatalf("只读打开源主转录失败（%s）: %v", src, err)
			}
			t.Logf("[smoke] skip（他进程独占/不可读；退出桌面后重跑可消除）: %s (%v)", src, err)
			skipped[src] = true
			continue
		}
		dst := filepath.Join(dstDir, filepath.Base(src))
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			in.Close()
			t.Fatalf("写副本失败（%s）: %v", dst, err)
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		in.Close()
		if copyErr != nil {
			t.Fatalf("流式拷贝失败（%s）: %v", src, copyErr)
		}
		if closeErr != nil {
			t.Fatalf("关闭副本句柄失败（%s）: %v", dst, closeErr)
		}
		if err := os.Chtimes(dst, stamp.modTime, stamp.modTime); err != nil {
			t.Fatalf("副本恢复 mtime 失败（%s）: %v", dst, err)
		}
		if store.IsSessionTranscriptName(filepath.Base(dst)) {
			copiedSession = dst
		}
	}
	if copiedSession == "" {
		t.Fatalf("文件族里没有主转录（拷贝了 %d 个文件）", len(family))
	}
	return copiedSession, skipped
}

// tl2397RequireSameLoad 断言 nil-hasher 路与 hasher 路的加载结果在转录内容上
// 逐字节一致（msgs JSON、times、damaged 旗标）——缓存/续放只许省工作，不许改
// 字节（tl2169 契约在真实数据上的复核）。
//
// 唯一折叠=记录级时间戳（msgs 的 CreatedAt 与 times 同源）：tl1642 的记录级
// wall-clock 回填只存在于事件重放路径，cursor resume 的 checkpoint 基态无记录级
// 时间可回填（CreatedAt=0 / times 全零；provider.go:102 明文 CreatedAt=local UI
// metadata、messageForSessionIdentity 同款折叠出身份/摘要漏斗）。真实数据上该
// 字段的两路差异是既有合法不对称、非崩溃类缺陷——CreatedAt 差作为读数
// （stampDiff）上报、times 任一侧零值放行，均不判门红；其余任何字节差异
// （正文/角色/顺序/ID/结构/双方非零的 times）都判红。
func tl2397RequireSameLoad(t *testing.T, got, want sessionLoadResult, label string) int {
	t.Helper()
	if len(got.msgs) != len(want.msgs) {
		t.Fatalf("%s: 消息数不一致: nil-hasher 路 %d vs hasher 路 %d", label, len(got.msgs), len(want.msgs))
	}
	stampDiffs := 0
	for i := range want.msgs {
		if got.msgs[i].CreatedAt != want.msgs[i].CreatedAt {
			stampDiffs++
		}
		gotMsg, wantMsg := got.msgs[i], want.msgs[i]
		gotMsg.CreatedAt, wantMsg.CreatedAt = 0, 0
		gotJSON, err := json.Marshal(gotMsg)
		if err != nil {
			t.Fatalf("%s: marshal got msg[%d]: %v", label, i, err)
		}
		wantJSON, err := json.Marshal(wantMsg)
		if err != nil {
			t.Fatalf("%s: marshal want msg[%d]: %v", label, i, err)
		}
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("%s: 两路读路径结果逐字节不一致（msg[%d]，已折叠 CreatedAt；nil 路 %d bytes vs hasher 路 %d bytes）",
				label, i, len(gotJSON), len(wantJSON))
		}
	}
	if len(got.times) != len(want.times) {
		t.Fatalf("%s: times 长度不一致: got %d want %d", label, len(got.times), len(want.times))
	}
	for i := range want.times {
		// times 与 createdAt 同源（tl1642 记录级 wall-clock 只在事件重放路径存在，
		// checkpoint 基态无时间可回填）。折叠口径：任一侧零值放行，双方非零必须
		// 相等（真差异仍红）。
		if got.times[i].IsZero() || want.times[i].IsZero() {
			continue
		}
		if !got.times[i].Equal(want.times[i]) {
			t.Fatalf("%s: times[%d] 两路均非零但不相等: nil-hasher 路 %v vs hasher 路 %v", label, i, got.times[i], want.times[i])
		}
	}
	if got.damaged != want.damaged {
		t.Fatalf("%s: damaged 旗标不一致: got %v want %v", label, got.damaged, want.damaged)
	}
	return stampDiffs
}

// TestStartupReadPathRealDataSmoke 在真实会话数据的只读副本上跑启动读路径：
// nil-hasher 三入口（崩溃栈同款）+ hasher 对照逐字节比对 + schema-1 导出。
// 触发=REASONIX_REALDATA_SMOKE_SRC（未设 t.Skip）；源零写入；跑前跑后对账。
func TestStartupReadPathRealDataSmoke(t *testing.T) {
	src := strings.TrimSpace(os.Getenv("REASONIX_REALDATA_SMOKE_SRC"))
	if src == "" {
		t.Skip("真实数据冒烟跳过：未设 REASONIX_REALDATA_SMOKE_SRC（CI 无真实数据属预期；本机出包冒烟门由 build-local-installer.sh 自动探测设置，手工跑法见 docs/RELEASE-GUIDE.zh-CN.md「真实数据冒烟门」）")
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("REASONIX_REALDATA_SMOKE_SRC 指向的目录不存在（%s）: %v", src, err)
	}

	selected := tl2397ScanSourceSessions(t, src)
	nCursor := 0
	for _, s := range selected {
		if s.hasCursor {
			nCursor++
		}
	}
	// tl2404 实战修正：reasonix-desktop 运行中出包是常态（构建安装包不碰会话
	// 数据），但活跃会话的文件族每几秒被宿主追加一次 events——零写入对账对它
	// 天然误报。活跃会话（文件族任一文件 mtime 距启动 <90s）跳过读路径与对账
	// 并留痕（与独占锁 skip 同款）；历史会话照常全量对账，门的有效性不变。
	nowT := time.Now()
	var activeSkip []string
	kept := selected[:0]
	for _, s := range selected {
		fam, famErr := tl2397ReadSessionFileFamily(s.sessionPath)
		if famErr != nil {
			kept = append(kept, s)
			continue
		}
		active := false
		for _, st := range fam {
			if nowT.Sub(st.modTime) < 90*time.Second {
				active = true
				break
			}
		}
		if active {
			activeSkip = append(activeSkip, filepath.Base(s.sessionPath))
			continue
		}
		kept = append(kept, s)
	}
	selected = kept
	sort.Slice(selected, func(i, j int) bool { return selected[i].hasCursor && !selected[j].hasCursor })
	t.Logf("[smoke] 取样: %d 个会话（cursor 事故形态 %d + 最近其它 %d）, src=%s；活跃跳过 %d（%v）",
		len(selected), nCursor, len(selected)-nCursor, src, len(activeSkip), activeSkip)

	// 跑前快照：所有选中会话的源侧文件族（size+mtime）。
	families := make(map[string]map[string]tl2397FileStamp, len(selected))
	for _, s := range selected {
		fam, err := tl2397ReadSessionFileFamily(s.sessionPath)
		if err != nil {
			t.Fatalf("跑前快照: %v", err)
		}
		families[s.sessionPath] = fam
	}

	root := t.TempDir()
	ctx := context.Background()
	totalStart := time.Now()
	var failures []string
	cursorHitCount := 0
	totalStampDiff := 0
	reconcileSkip := make(map[string]bool) // 拷贝时被独占锁跳过的源文件：不参与对账

	for i, s := range selected {
		stem := filepath.Base(s.sessionPath)
		copyDir := filepath.Join(root, fmt.Sprintf("s%03d", i))
		sessionPath, skipped := tl2397CopySessionToTemp(t, families[s.sessionPath], copyDir)
		for p := range skipped {
			reconcileSkip[p] = true
		}
		logPath := store.SessionEventLog(sessionPath)
		hasLog := false
		if _, err := os.Stat(logPath); err == nil {
			hasLog = true
		} else if _, err := os.Stat(logPath + store.SessionEventLogZstSuffix); err == nil {
			hasLog = true
		}
		// 直读只对 native schema-1 日志做：与 loadSessionTranscriptMode 的 native
		// 门对齐（tl1227 读侧单路径化——schema-2 残余日志生产语义=弃读封存、
		// checkpoint 兜底；对它直读报 unsupported schema version 2 是用错入口）。
		probeNative := false
		if hasLog {
			if probe, probeErr := probeSessionEventLogWithLimits(sessionPath, defaultSessionReplayLimits); probeErr == nil {
				probeNative = probe.native && probe.size > 0
			}
		}

		sessStart := time.Now()
		hitsBefore := SessionReplayCursorHits()

		// ① 崩溃栈同款只读路径（包165 panic 的生产入口链）：
		//    AppliedSteerReceiptTexts → LoadSessionUserMessages → nil-hasher 读。
		//    任何一步 panic = 测试进程崩溃（红证形态，出包门拦下）。
		if probeNative {
			if _, err := replaySessionEventLogForRead(ctx, logPath, defaultSessionReplayLimits, nil); err != nil {
				failures = append(failures, fmt.Sprintf("%s: nil-hasher 事件日志直读报错: %v", stem, err))
			}
		}
		_ = AppliedSteerReceiptTexts(sessionPath)
		nilRes, err := loadSessionTranscript(ctx, sessionPath, defaultSessionReplayLimits, nil)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: nil-hasher 读路径报错: %v", stem, err))
		}
		cursorHit := probeNative && SessionReplayCursorHits()-hitsBefore > 0
		if cursorHit {
			cursorHitCount++
		}

		// ② 带 hasher 对照（缓存失效后独立加载——两路各自从缓存空态出发）。
		invalidateSessionReplayCache(sessionPath)
		invalidateSessionReplayCache(logPath)
		hasher := newSessionTranscriptHasher()
		hashRes, hashErr := loadSessionTranscript(ctx, sessionPath, defaultSessionReplayLimits, hasher)
		stampDiff := 0
		if hashErr != nil {
			failures = append(failures, fmt.Sprintf("%s: hasher 对照加载报错: %v", stem, hashErr))
		} else if err == nil {
			stampDiff = tl2397RequireSameLoad(t, nilRes, hashRes, stem)
			totalStampDiff += stampDiff
		}

		// ③ schema-1 导出（第二个 nil-hasher 生产入口，崩溃报告只浮出第一个）。
		exportDst := filepath.Join(copyDir, "export.jsonl")
		if err := ExportSessionSchemaOne(sessionPath, exportDst); err != nil {
			failures = append(failures, fmt.Sprintf("%s: ExportSessionSchemaOne 报错: %v", stem, err))
		}

		cursorLabel := "miss"
		if !hasLog {
			cursorLabel = "n/a(no-log)"
		} else if !probeNative {
			cursorLabel = "n/a(schema2)"
		} else if cursorHit {
			cursorLabel = "hit"
		}
		msgCount, userCount := -1, -1
		if err == nil {
			msgCount = len(nilRes.msgs)
			userCount = 0
			for _, m := range nilRes.msgs {
				if m.Role == provider.RoleUser {
					userCount++
				}
			}
		}
		t.Logf("[smoke] %3d/%d cursor=%-11s msgs=%-5d user=%-5d stampdiff=%-3d %8dms %s",
			i+1, len(selected), cursorLabel, msgCount, userCount, stampDiff, time.Since(sessStart).Milliseconds(), stem)
	}

	// 跑后对账：源文件族 size+mtime 逐个不变（零写入红线；独占锁跳过的文件不
	// 参与——没进测试，lock 类族员本就随桌面活动变动）。跑后新增族员只记读数
	// 不判红：桌面活跃时新建 sidecar 属外部行为，与测试是否零写入无关。
	for _, s := range selected {
		after, err := tl2397ReadSessionFileFamily(s.sessionPath)
		if err != nil {
			failures = append(failures, fmt.Sprintf("跑后对账重扫失败: %v", err))
			continue
		}
		fam := families[s.sessionPath]
		for p, stBefore := range fam {
			if reconcileSkip[p] {
				continue
			}
			stAfter, ok := after[p]
			if !ok {
				failures = append(failures, fmt.Sprintf("源文件消失（零写入红线）: %s", p))
				continue
			}
			if stAfter.size != stBefore.size || !stAfter.modTime.Equal(stBefore.modTime) {
				failures = append(failures, fmt.Sprintf("源文件 size/mtime 变化（零写入红线）: %s（before size=%d mtime=%s / after size=%d mtime=%s；若 reasonix-desktop 正在运行并写入该会话属外部写入，退出桌面后重跑对账）",
					p, stBefore.size, stBefore.modTime, stAfter.size, stAfter.modTime))
			}
		}
		for p := range after {
			if _, ok := fam[p]; !ok {
				t.Logf("[smoke] 读数: 跑后源目录新增族员（外部写入, 不判红）: %s", p)
			}
		}
	}

	totalDur := time.Since(totalStart)
	passed := len(selected) - len(failures)
	t.Logf("[smoke] summary: sessions=%d（活跃跳过 %d）passed=%d cursorHit=%d total=%dms (上限 3 分钟)",
		len(selected), len(activeSkip), passed, cursorHitCount, totalDur.Milliseconds())
	if totalStampDiff > 0 {
		t.Logf("[smoke] 读数: stampdiff 合计 %d 条（tl1642 记录级时间戳回填只在事件重放路径存在、checkpoint 基态无时间可回填——已知合法不对称，身份/摘要漏斗外字段，非门红项；如需对齐另立 tl 修 checkpoint 基态回填）", totalStampDiff)
	}
	if len(failures) > 0 {
		for _, f := range failures {
			t.Errorf("[smoke] FAIL: %s", f)
		}
		t.Fatalf("真实数据冒烟 %d/%d 通过——出包前必须全过（详见上方 FAIL 行）", passed, len(selected))
	}
	// 时长读数（超线不红——门拦的是「读路径在真实数据上坏」，时长只是采样策略
	// 信号；任务书要求超 3 分钟时改采样策略并重新给读数）。
	if totalDur > 3*time.Minute {
		t.Logf("[smoke] WARN: 总耗时 %s 超过 3 分钟验收线——按任务书应收紧采样策略并重新给读数", totalDur)
	}
}
