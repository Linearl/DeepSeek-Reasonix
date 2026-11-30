package agent

// tl1899 阶段二件：live compact 的 shadow 审计备份（可选件，竞品 dsh
// compaction-spine/shadow 的降级搬）。切割是投影层操作且原文权威在
// canonical——审计件只服务「切错回查/人工抽检」（主报告 §五风险口径：
// 回滚率/切错率），不是正确性前提；指针表承担快速重装（方案 Z）。
//
// 三条纪律（竞品同款，验收③）：
//   - fail-closed：备份写失败 = 该刀不切 + 原文保留（liveCompactCutLocked
//     在装配占位前调用本件，非 nil 返回即放弃该刀）；
//   - 熔断：一次不可恢复失败置进程级断路器——后续所有轮末切割跳刀，进程内
//     告警一次；重启即重试（磁盘临时故障的自愈面，竞品为进程级熔断同形态）；
//   - LRU：shadow 总量超帽删最旧（单文件删不掉跳过该文件继续），逐出后仍
//     超帽 = 不可恢复失败 → 熔断。
//
// 路径（tl1867 惯例）：session 落在
// <MemoryUserDir>/projects/<slug>/sessions[-v4]/<file>.jsonl，上两级即项目
// slug 目录；shadow 并入 <项目slug>/live-compact-shadow/<transcriptStem>/。
// LRU 帽按项目 slug 目录各自结算（我方 shadow 天然按项目分目录——与竞品
// 全局单帽的差异是有意的：分项目隔离删除面，观测后再议全局化）。

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/provider"
)

const (
	// liveCompactShadowDirName 是项目 slug 目录下的 shadow 审计目录名。
	liveCompactShadowDirName = "live-compact-shadow"
	// liveCompactShadowMaxBytes 是单个项目 shadow 目录的 LRU 总帽（dsh
	// 256MB 同量级）。
	liveCompactShadowMaxBytes = 256 << 20
)

// errLiveCompactShadowBroken 是熔断态的拒绝错误：切割放弃、原文保留。
var errLiveCompactShadowBroken = errors.New("live-compact shadow circuit is broken (a prior backup write failed); cuts stay disabled until restart")

var (
	// liveCompactShadowBroken 是进程级断路器（验收③熔断面）。
	liveCompactShadowBroken atomic.Bool
	// liveCompactShadowWarnOnce 让熔断告警进程内只出一次（竞品「每会话告警
	// 一次」的进程级收敛形态——告警是给人的，刷屏没有信息量）。
	liveCompactShadowWarnOnce sync.Once
)

// liveCompactShadowResetForTest 清熔断态（测试隔离面；生产路径不调用）。
func liveCompactShadowResetForTest() {
	liveCompactShadowBroken.Store(false)
	liveCompactShadowWarnOnce = sync.Once{}
}

// liveCompactShadowBackupImpl 是审计件的落地实现，装配在
// liveCompactShadowBackupFn 上。切换 off/无路径/无用户目录都不是失败——
// 审计面未启用与审计失败是两件事，只有后者才跳刀。
func liveCompactShadowBackupImpl(a *Agent, cut []liveCompactCutRecord, canonical, msgs []provider.Message) error {
	if len(cut) == 0 {
		return nil
	}
	if liveCompactShadowBroken.Load() {
		return errLiveCompactShadowBroken
	}
	if a.sess.path == "" {
		return nil // 未落盘会话：审计面不适用（非失败）
	}
	base := config.MemoryUserDir()
	if base == "" {
		return nil // 无用户目录：审计面不可用（非失败，与 metrics 侧车同语义）
	}
	shadowDir, err := liveCompactShadowDirFor(a.sess.path, base)
	if err != nil {
		liveCompactShadowTrip(err)
		return err
	}
	if err := os.MkdirAll(shadowDir, 0o700); err != nil {
		err = fmt.Errorf("live-compact shadow mkdir %s: %w", shadowDir, err)
		liveCompactShadowTrip(err)
		return err
	}
	// 逐出旧审计件（写入前先腾地方；删不掉的跳过继续）。
	if err := liveCompactShadowEvict(shadowDir, liveCompactShadowMaxBytes); err != nil {
		liveCompactShadowTrip(err)
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "live-compact shadow audit — session %s, cut at %s, %d pointerized tool result(s)\n\n",
		filepath.Base(a.sess.path), time.Now().UTC().Format(time.RFC3339Nano), len(cut))
	for _, c := range cut {
		m := msgs[c.viewIdx]
		fmt.Fprintf(&b, "=== canonical index %d (advisory) | tool %s | ~%d billed tokens | sha %s ===\n",
			c.canonicalIdx, m.Name, c.tokens, liveCompactContentHash(m.Content))
		b.WriteString(m.Content)
		b.WriteString("\n\n")
	}
	name := fmt.Sprintf("%d-%d.cut.txt", time.Now().UnixMilli(), len(cut))
	if err := os.WriteFile(filepath.Join(shadowDir, name), []byte(b.String()), 0o600); err != nil {
		err = fmt.Errorf("live-compact shadow write: %w", err)
		liveCompactShadowTrip(err)
		return err
	}
	return nil
}

// liveCompactShadowDirFor 解析会话的项目 shadow 目录：session 在
// <MemoryUserDir>/projects/<slug>/sessions[-v4]/ 下，上两级 = 项目 slug
// 目录；非惯例布局（父目录不叫 sessions*）以会话文件目录为宿主（仍是
// 确定性路径，不失败）。
func liveCompactShadowDirFor(sessionPath, base string) (string, error) {
	rel, err := filepath.Rel(base, sessionPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		// 会话不在 MemoryUserDir 下（外置存储形态）：以会话自身目录为宿主。
		return filepath.Join(filepath.Dir(sessionPath), liveCompactShadowDirName,
			strings.TrimSuffix(filepath.Base(sessionPath), filepath.Ext(sessionPath))), nil
	}
	sessionDir := filepath.Dir(sessionPath)
	projDir := filepath.Dir(sessionDir)
	if !strings.HasPrefix(filepath.Base(sessionDir), "sessions") {
		projDir = sessionDir
	}
	return filepath.Join(projDir, liveCompactShadowDirName,
		strings.TrimSuffix(filepath.Base(sessionPath), filepath.Ext(sessionPath))), nil
}

// liveCompactShadowEvict 把 shadowRoot 的审计总量压回帽内：最旧先删，单文件
// 删不掉跳过继续；逐出全部可删文件后仍超帽 = 不可恢复，返回错误（熔断面）。
func liveCompactShadowEvict(shadowRoot string, cap int64) error {
	type shadowFile struct {
		path    string
		size    int64
		modTime time.Time
	}
	var files []shadowFile
	var total int64
	err := filepath.WalkDir(shadowRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // 不可读的角落跳过（不因审计面的统计盲区阻塞切割）
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".cut.txt") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files = append(files, shadowFile{path: path, size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
		return nil
	})
	if err != nil {
		return fmt.Errorf("live-compact shadow walk %s: %w", shadowRoot, err)
	}
	if total <= cap {
		return nil
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	for _, f := range files {
		if rmErr := os.Remove(f.path); rmErr != nil {
			slog.Debug("agent: live-compact shadow eviction skipped a file",
				"path", f.path, "err", rmErr)
			continue
		}
		total -= f.size
		if total <= cap {
			return nil
		}
	}
	return fmt.Errorf("live-compact shadow budget %d still exceeded after eviction (%d bytes remain)", cap, total)
}

// liveCompactShadowTrip 置熔断并进程内告警一次。
func liveCompactShadowTrip(err error) {
	liveCompactShadowBroken.Store(true)
	liveCompactShadowWarnOnce.Do(func() {
		slog.Warn("agent: live-compact shadow backup failed — circuit broken, turn-end cuts are disabled until restart (原文保留, fail-closed)",
			"err", err.Error())
	})
}
