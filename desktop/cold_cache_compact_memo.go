package main

import (
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"sort"

	"reasonix/internal/config"
	"reasonix/internal/fileutil"
	"reasonix/internal/secrets"
)

// tl2239：冷缓存循环的 park/done 戳备忘落盘。两张表原先只活在进程内存，应用
// 一重启就清零——下一轮 tick 把活动戳没变过的会话原样再 headless 扫一遍。
// 20261215 装机日志实证（v1.38.3-20261215-0618）：08:25 重启后首轮 74 轮 parked
// 全是 07:03 已 park 会话的复扫（bytes 与活动戳均未变，189.6s）；无重启的 14
// 小时窗内复扫为 0。判据不动——仍是活动戳变了才 re-arm，只是让同一份戳活过
// 重启。形态沿用 crash ledger（crash_pending.go）。
const (
	coldCacheMemoVersion = 1
	coldCacheMemoFile    = "cold-cache-compact-state.json"
)

// 阈值用变量而非常量，仅供测试下调；生产保持下列默认值。
var (
	// coldCacheMemoPruneFrom：条目数超过它才按「会话文件已不存在」清理
	// （每条一次 stat，不在每次落盘都做）。
	coldCacheMemoPruneFrom = 512
	// coldCacheMemoMaxStamps：硬上限，超出后先丢活动戳最旧的条目。
	coldCacheMemoMaxStamps = 4096
)

// coldCacheCompactMemo 是 done/parked 两张表的落盘形态：会话路径 → 当次尝试
// 对应的 LastActivityAt。它自身不承载事实——每轮 tick 都重读会话的实时活动戳，
// 备忘丢失或过期最多付出一次复扫（即 tl2239 之前的行为）。
type coldCacheCompactMemo struct {
	Version int              `json:"version"`
	Parked  map[string]int64 `json:"parked"`
	Done    map[string]int64 `json:"done"`
}

// coldCacheMemoPath 返回用户目录下的备忘文件路径；用户目录不可解析时返回空
// （循环随之保持纯内存）。
func coldCacheMemoPath() string {
	dir := config.MemoryUserDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, coldCacheMemoFile)
}

// loadColdCacheMemo 读备忘：文件缺失、损坏或版本不符一律读作空表
// （下一次落盘会把它重写掉）。
func loadColdCacheMemo(path string) coldCacheCompactMemo {
	empty := coldCacheCompactMemo{Version: coldCacheMemoVersion, Parked: map[string]int64{}, Done: map[string]int64{}}
	if path == "" {
		return empty
	}
	body, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Info("desktop: cold cache compact memo unreadable, starting empty", "err", secrets.RedactError(err))
		}
		return empty
	}
	var memo coldCacheCompactMemo
	if json.Unmarshal(body, &memo) != nil || memo.Version != coldCacheMemoVersion {
		slog.Info("desktop: cold cache compact memo ignored (corrupt or other schema version), starting empty")
		return empty
	}
	if memo.Parked == nil {
		memo.Parked = map[string]int64{}
	}
	if memo.Done == nil {
		memo.Done = map[string]int64{}
	}
	return memo
}

// saveColdCacheMemo 先修剪再原子落盘；空路径是 no-op。
func saveColdCacheMemo(path string, memo coldCacheCompactMemo) error {
	if path == "" {
		return nil
	}
	memo.Version = coldCacheMemoVersion
	memo.Parked, memo.Done = pruneColdCacheMemo(memo.Parked, memo.Done)
	body, err := json.Marshal(memo)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(path, body, 0o600)
}

// pruneColdCacheMemo 给备忘定界：条目数过 coldCacheMemoPruneFrom 后清掉会话
// 文件已不存在的条目；仍超 coldCacheMemoMaxStamps 时丢活动戳最旧的。
// 两个入参 map 会被就地修改（调用方传的是克隆）。
func pruneColdCacheMemo(parked, done map[string]int64) (map[string]int64, map[string]int64) {
	total := len(parked) + len(done)
	if total > coldCacheMemoPruneFrom {
		total -= dropDeadStamps(parked)
		total -= dropDeadStamps(done)
	}
	if total <= coldCacheMemoMaxStamps {
		return parked, done
	}
	type row struct {
		path     string
		at       int64
		inParked bool
	}
	rows := make([]row, 0, total)
	for path, at := range parked {
		rows = append(rows, row{path: path, at: at, inParked: true})
	}
	for path, at := range done {
		rows = append(rows, row{path: path, at: at})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].at == rows[j].at {
			return rows[i].path < rows[j].path
		}
		return rows[i].at < rows[j].at
	})
	for _, r := range rows[:total-coldCacheMemoMaxStamps] {
		if r.inParked {
			delete(parked, r.path)
		} else {
			delete(done, r.path)
		}
	}
	return parked, done
}

// dropDeadStamps 删除会话文件已不存在的条目，返回删除数。
func dropDeadStamps(stamps map[string]int64) int {
	dropped := 0
	for path := range stamps {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			delete(stamps, path)
			dropped++
		}
	}
	return dropped
}

// ensureMemoLoaded 在首次调用时把落盘的戳恢复进内存表（内存已有者优先）。
// 只在开关开启路径上被调用——关态 tick 在此之前就已早退，不碰文件。
func (l *coldCacheCompactLoop) ensureMemoLoaded() {
	if l.memoPath == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.memoLoaded {
		return
	}
	l.memoLoaded = true
	if l.parked == nil {
		l.parked = map[string]int64{}
	}
	if l.done == nil {
		l.done = map[string]int64{}
	}
	memo := loadColdCacheMemo(l.memoPath)
	restored := 0
	for path, at := range memo.Parked {
		if _, ok := l.parked[path]; !ok {
			l.parked[path] = at
			restored++
		}
	}
	for path, at := range memo.Done {
		if _, ok := l.done[path]; !ok {
			l.done[path] = at
			restored++
		}
	}
	if restored > 0 {
		slog.Info("desktop: cold cache compact memo restored (parked sessions stay parked across restart)",
			"parked", len(l.parked), "done", len(l.done))
	}
}

// persistMemo 把当前戳写回磁盘。写失败只意味着下次重启多一次复扫，故只记日志
// （同一错误文本只记一次），绝不向用户弹窗。
func (l *coldCacheCompactLoop) persistMemo() {
	if l.memoPath == "" {
		return
	}
	l.ensureMemoLoaded()
	l.mu.Lock()
	memo := coldCacheCompactMemo{
		Version: coldCacheMemoVersion,
		Parked:  maps.Clone(l.parked),
		Done:    maps.Clone(l.done),
	}
	l.mu.Unlock()
	if err := saveColdCacheMemo(l.memoPath, memo); err != nil {
		msg := secrets.RedactError(err)
		l.mu.Lock()
		repeated := l.memoSaveErr == msg
		l.memoSaveErr = msg
		l.mu.Unlock()
		if !repeated {
			slog.Warn("desktop: cold cache compact memo save failed (staying in memory)", "err", msg)
		}
		return
	}
	l.mu.Lock()
	l.memoSaveErr = ""
	l.mu.Unlock()
}

// markDone 记下「本次活动戳已成功压缩」并落盘，与 parkNoFoldable 共用一份备忘。
func (l *coldCacheCompactLoop) markDone(path string, lastActivityAt int64) {
	l.mu.Lock()
	l.done[path] = lastActivityAt
	l.mu.Unlock()
	l.persistMemo()
}
