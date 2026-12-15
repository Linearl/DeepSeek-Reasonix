package collabinbox

// 历史读取缓存（tl2233 方案 A：后端索引缓存）。
//
// 根因：面板每次打开 / 每次筛选变化都走 buildIndex → mail.History 全量扫盘
// 重建索引（ReadDir + 逐个打开每个信箱与游标文件 + JSON 解析），零缓存。
// 实测口径（20261215 本机）：623 个信箱 + 261 个游标、目录 1701 项，但信件
// 只有 493 条 / 730KB——开销不在字节，而在约 884 次「开文件 + 读 + 解析」的
// 固定成本。本缓存把「无变化」的读取降为一次目录列举。
//
// 缓存的是什么：传输层的原始行（mail.History 的结果）。只缓存这一层是有意的
// ——buildIndex 的派生（折叠、分桶、已隐藏/已裁决装饰、viewer 子态）每次照常
// 运行，于是：
//   - 状态文件（dismiss/decide/保留期/清理规则）的变化根本不经过缓存，恒新鲜；
//   - resolver / viewer / 意见箱根目录等每 Store 各异的输入不进入缓存键；
//   - 调用方拿到的 entries 仍是每次新建的，原有「无别名共享」契约不变。
//
// 哨兵为什么是磁盘元数据而不是进程内 revision：
//   - 信件由其他会话进程投递（.mail.lock 跨进程锁即为此存在），进程内
//     「写侧 bump」管不到别的进程；MailStore 本身也没有 revision 概念。
//   - 指纹 = 目录下全部 *.inbox.jsonl 与 *.seen.json 的 (文件名, 大小, mtime)。
//     History 只读这两类文件，所以指纹不变 ⇔ History 的输入不变。
//
// 「静默窗口准入」封死元数据哨兵的经典漏洞：
//   mtime 有时钟粒度（NTFS 实际约 15.6ms）。同一滴答内「同尺寸重写」（游标
//   文件是原子替换写）会让前后指纹完全相同——若把滴答中途读到的那份结果写进
//   缓存，之后的读取会永远命中陈旧副本。因此只有当目录里相关文件都已静默
//   ≥ historyCacheQuietWindow 时，一份新扫描结果才被准入缓存。静默期准入的
//   指纹，其 mtime 都比准入时刻早至少一个窗口；此后任何写入的 mtime 必然更晚，
//   指纹必然改变——不存在永久陈旧。代价是写入后的短窗口内读取照旧全量扫描
//   （与改造前完全一致，不是回退）。
//
// 已知边界（如实登记，不假装不存在）：写方若刻意保持大小与 mtime 都不变地改
// 写内容，任何元数据哨兵都发现不了——本仓写路径没有这种行为（信箱只追加，
// 游标原子替换且只增 id，清理只缩行），静默窗口准入正是为其中的同滴答情形兜底。

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"reasonix/internal/sessioncollab"
)

// historyCacheQuietWindow is how long every mail data file must have been
// unmodified before a fresh scan may be admitted into the cache. 2s is the
// coarsest mtime granularity among filesystems a mail dir plausibly lives on
// (FAT family), so the guard holds everywhere. Tests set 0 to disable the
// quiet requirement (admit every fresh scan).
var historyCacheQuietWindow = 2 * time.Second

// historyCacheMaxDirs bounds the process-level cache: production has one mail
// dir; tests create one temp dir per store, so the map needs an eviction floor
// or it would grow with the test binary's lifetime. Least-recently-used out.
const historyCacheMaxDirs = 4

// historyCache is process-level ON PURPOSE: the desktop binding constructs a
// fresh Store per request (collab.InboxStore), so an instance-level cache would
// never hit in production. Keyed by the transport root directory.
var historyCache = struct {
	sync.Mutex
	entries map[string]*historyCacheEntry
}{entries: map[string]*historyCacheEntry{}}

type historyCacheEntry struct {
	fingerprint string
	rows        []sessioncollab.HistoryRow // immutable once stored; handed out as copies
	used        time.Time
}

// mailFingerprint is the on-disk sentinel of one mail directory.
type mailFingerprint struct {
	// value lists every mail data file as "name|size|mtimeNs;", sorted by name.
	value string
	// newestMod is the newest mtime among them (zero when the dir holds none).
	newestMod time.Time
	// ok is false when the directory could not be listed — the caller must
	// then bypass the cache entirely and let History report degradation itself.
	ok bool
}

// isMailDataFile reports whether History reads the file: inbox files (rows)
// and seen cursors (read flags). Nothing else under the root feeds the index.
func isMailDataFile(name string) bool {
	return strings.HasSuffix(name, ".inbox.jsonl") || strings.HasSuffix(name, ".seen.json")
}

// fingerprintMailDir takes the sentinel. One directory listing — sizes and
// mtimes ride along on the entries, so no per-file open is needed (every
// MailStore write path is open→write→close or atomic replace, so the listed
// metadata is fresh once a write has completed).
func fingerprintMailDir(dir string) mailFingerprint {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return mailFingerprint{}
	}
	var b strings.Builder
	var newest time.Time
	// os.ReadDir already sorts by filename; the explicit sort only pins that
	// contract locally (cost: microseconds) so the value stays canonical.
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && isMailDataFile(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	byName := make(map[string]os.DirEntry, len(names))
	for _, e := range entries {
		byName[e.Name()] = e
	}
	for _, name := range names {
		info, err := byName[name].Info()
		if err != nil {
			return mailFingerprint{} // a file vanished mid-listing: no cache this round
		}
		mod := info.ModTime()
		fmt.Fprintf(&b, "%s|%d|%d;", name, info.Size(), mod.UnixNano())
		if mod.After(newest) {
			newest = mod
		}
	}
	return mailFingerprint{value: b.String(), newestMod: newest, ok: true}
}

// quiet reports whether the directory has been unmodified for long enough that
// a scan taken now can be admitted (see the package comment: a mid-tick scan
// must never become the cached copy).
func (fp mailFingerprint) quiet(now time.Time) bool {
	if historyCacheQuietWindow <= 0 {
		return true
	}
	return fp.newestMod.IsZero() || now.Sub(fp.newestMod) >= historyCacheQuietWindow
}

// historyCacheGet answers a copy of the cached rows when dir holds an entry
// with exactly the given fingerprint. A copy, because callers historically got
// a fresh slice from History on every call.
func historyCacheGet(dir string, fp mailFingerprint) ([]sessioncollab.HistoryRow, bool) {
	historyCache.Lock()
	defer historyCache.Unlock()
	e := historyCache.entries[dir]
	if e == nil || e.fingerprint != fp.value {
		return nil, false
	}
	e.used = time.Now()
	out := make([]sessioncollab.HistoryRow, len(e.rows))
	copy(out, e.rows)
	return out, true
}

// historyCachePut admits one fresh, non-degraded scan.
func historyCachePut(dir string, fp mailFingerprint, rows []sessioncollab.HistoryRow) {
	historyCache.Lock()
	defer historyCache.Unlock()
	if historyCache.entries[dir] == nil && len(historyCache.entries) >= historyCacheMaxDirs {
		var oldestKey string
		var oldest time.Time
		for k, v := range historyCache.entries {
			if oldestKey == "" || v.used.Before(oldest) {
				oldestKey, oldest = k, v.used
			}
		}
		delete(historyCache.entries, oldestKey)
	}
	historyCache.entries[dir] = &historyCacheEntry{fingerprint: fp.value, rows: rows, used: time.Now()}
}

// historyCacheReset drops every entry (tests and benchmarks).
func historyCacheReset() {
	historyCache.Lock()
	defer historyCache.Unlock()
	historyCache.entries = map[string]*historyCacheEntry{}
}

// historyRows answers the transport rows buildIndex derives from, through the
// read cache. The returned cached flag says whether the rows came from cache
// (list paths log it, so "did the second open reuse the index" is answerable
// from the desktop log).
//
// Contract preserved end to end: a degraded History (lock busy / directory
// unreadable) is returned as degraded exactly as before and is never admitted.
func (s *Store) historyRows(ctx context.Context) (rows []sessioncollab.HistoryRow, degraded, cached bool) {
	fp := fingerprintMailDir(s.mail.Dir())
	if fp.ok {
		if hit, ok := historyCacheGet(s.mail.Dir(), fp); ok {
			return hit, false, true
		}
	}
	rows, degraded = s.mail.History(ctx)
	if fp.ok && !degraded && fp.quiet(time.Now()) {
		historyCachePut(s.mail.Dir(), fp, rows)
	}
	return rows, degraded, false
}
