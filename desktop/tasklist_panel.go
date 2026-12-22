package main

// tl1746 phase 1 — 任务面板只读直读层（方案文档
// docs/reasonix/report/任务面板设计-demo技术方案用户故事-20261121.md，架构专家
// 对齐定稿 §八：一期纯读零风险）。
//
// 只读红线（SSOT 纪律）：本文件对 sqlite 的全部访问都以 mode=ro 打开
// （readOnlyTasklistDSN），且只执行 SELECT / PRAGMA 读语句——绝不写库；
// 写仍走 tl.py（db=权威源，回写自带 changelog+backup）。runtime query 层的
// 红线由 TestTasklistPanelReadOnly 钉住（经本层 DSN 打开的句柄写库必须失败），
// 静态红线由 TasklistPanelNoWriteSQL 钉住（本文件不得出现写类 SQL 动词）。
//
// 数据面：tasks 表 8 态（pending|in_progress|partial|watching|blocked|done|
// verified|cancelled）。总览口径与 tl.py stats 对齐：
//   total    = COUNT(*)（全量）
//   pending  = 非 done/verified/cancelled（待办，含 blocked/partial/watching）
//   done     = done+verified（完成）
//   cancelled= cancelled
// 分布按原始值 GROUP BY（优先级取 prio_mark 列——tl.py list 显示与 --prio
// 过滤的权威列；priority 为遗留列只作历史留档，不做归并，前端只做显示层
// 归一——与 tl.py stats/list 的逐行原值口径一致，验收对账免换算）。
//
// 缓存：总览 30s TTL（按解析后路径逐库缓存）；QueryTasks 不缓存（1697 行级
// 全量查本身 <10ms 量级）；refresh=true 强制重查（面板手动刷新按钮）。

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"reasonix/internal/proc"
	"reasonix/internal/tasklist"

	_ "modernc.org/sqlite" // 纯 Go 零 CGO（仓内既有依赖，projectiondb/memory 同驱动）
)

// tasklistCacheTTL is the overview cache window (方案 §三.3：30s 缓存).
const tasklistCacheTTL = 30 * time.Second

// tasklistQueryLimit 默认批次值（tl2159：单页行数不变；页满后由前端滚动到
// 底自动以 offset 续载下一批——批次语义替代旧的「截断即终点」）。
const tasklistQueryLimit = 500

// TasklistCount is one distribution bucket (status / domain / priority).
type TasklistCount struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

// TasklistOverview is the 总览 tab payload: four stat cards + distributions.
type TasklistOverview struct {
	Path           string          `json:"path"`           // 解析后的实际 db 路径（前端展示/错误引导用）
	Total          int             `json:"total"`          // 全量任务数
	Pending        int             `json:"pending"`        // 待办 = 非 done/verified/cancelled
	Done           int             `json:"done"`           // 完成 = done+verified
	Cancelled      int             `json:"cancelled"`      // 已取消
	ByStatus       []TasklistCount `json:"byStatus"`       // 8 态全量分布
	ByDomain       []TasklistCount `json:"byDomain"`       // 全量按领域
	ByPriority     []TasklistCount `json:"byPriority"`     // 全量按优先级（原值）
	OpenByDomain   []TasklistCount `json:"openByDomain"`   // 未完成按领域（tl.py stats 口径）
	OpenByPriority []TasklistCount `json:"openByPriority"` // 未完成按优先级（原值）
	GeneratedAt    string          `json:"generatedAt"`    // 本次聚合时间（缓存命中时为首次生成时间）
	Cached         bool            `json:"cached"`         // true = 30s 窗口内缓存命中
}

// TasklistTaskRow is one row of the 任务列表 tab.
type TasklistTaskRow struct {
	Num         int    `json:"num"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Priority    string `json:"priority"` // = prio_mark（tl.py list 显示列；priority 为遗留列）
	Domain      string `json:"domain"`
	CreatedAt   string `json:"createdAt"`
	DoneAt      string `json:"doneAt"`
	Leftover    string `json:"leftover"`    // partial 备注
	BlockReason string `json:"blockReason"` // blocked 原因
	GroupTag    string `json:"groupTag"`
	// Note = commit_ref 备注列（tl2160 第12项：
	// watching 行的观察期起算/截止日从这里解析（「观察期 20261216→20261230」
	// 现行格式）；其余行为空或普通备注，前端零消费。
	Note string `json:"note"`
	// TargetPack = 排期目标包号（tl2420）。0 = 未排期（tasks.target_pack IS NULL
	// 归一）；旧库无该列时恒 0——读侧用 tasklistTasksHasTargetPack 探测降级，
	// 不依赖迁移先跑（nil 形态验收：旧库读不崩）。
	TargetPack int `json:"targetPack"`
}

// TasklistQueryFilters is the 任务列表 tab filter bar（全部可空 = 不过滤）。
type TasklistQueryFilters struct {
	Status      string `json:"status"`      // 精确匹配 8 态之一；"" = 全部
	Priority    string `json:"priority"`    // = prio_mark（tl.py list 显示列；priority 为遗留列）    // 大小写不敏感精确匹配（原值列大小写混存）
	Domain      string `json:"domain"`      // 精确匹配
	Search      string `json:"search"`      // 标题+正文子串（tl2159：与 tool:tasklist search 口径对齐 title+body，LIKE，%/_ 转义）
	CreatedFrom string `json:"createdFrom"` // YYYY-MM-DD（含），按 created_at 前缀比较
	CreatedTo   string `json:"createdTo"`   // YYYY-MM-DD（含）
	Limit       int    `json:"limit"`       // 行上限；<=0 用 tasklistQueryLimit
	Offset      int    `json:"offset"`      // tl2159 懒加载续载：跳过前 offset 行（分页；0 = 首批）
	// TargetPack（tl2420）：0 = 不过滤；-1 = 仅未排期（target_pack IS NULL/0）；
	// >0 = 精确包号。旧库无列时：未排期筛选等价于全量（该库全部未排期），
	// 包号筛选返回空集（buildTasklistWhere 内降级）。
	TargetPack int `json:"targetPack"`
}

// TasklistQueryResult is the 任务列表 tab payload.
type TasklistQueryResult struct {
	Path      string            `json:"path"` // 解析后的实际 db 路径
	Rows      []TasklistTaskRow `json:"rows"`
	Total     int               `json:"total"`     // 命中总数（不受 limit 截断影响）
	Limited   bool              `json:"limited"`   // true = rows 被 limit 截断
	ElapsedMs int64             `json:"elapsedMs"` // 本次查询耗时（性能验收 <10ms 量级可见化）
}

// TasklistVersion is one row of the tl2420 versions 表（包级元数据：包号 /
// 版本串 / 出包日期 / 状态 planned|released|void / 备注）。status=released 的包
// target 锁定（tl.py set --target 拒改），前端据此在下拉里置灰。
type TasklistVersion struct {
	Pack        int    `json:"pack"`
	Version     string `json:"version"`
	ReleaseDate string `json:"releaseDate"`
	Status      string `json:"status"`
	Note        string `json:"note"`
}

// TasklistVersionsResult is the ListTasklistVersions payload. Versions 在 Go
// 侧保证非 null 空数组；旧库无 versions 表 → 空数组 + HasTable=false（前端下拉
// 退化为「未排期」单项，不报错——nil 形态）。
type TasklistVersionsResult struct {
	Path     string            `json:"path"`
	HasTable bool              `json:"hasTable"`
	Versions []TasklistVersion `json:"versions"`
}

// ListTasklistVersions reads the tl2420 versions table (pack DESC) for the
// 面板「目标版本」下拉与筛选选项。只读直连（同 QueryTasks 通道）；表不存在
// （旧库）返回空数组不报错。
func (a *App) ListTasklistVersions(path string) (*TasklistVersionsResult, error) {
	resolved := resolveTasklistDBPath(path)
	if err := statTasklistDB(resolved); err != nil {
		return nil, err
	}
	db, err := openTasklistReadOnly(resolved)
	if err != nil {
		return nil, fmt.Errorf("任务数据库无法打开（只读模式）：%w", err)
	}
	out := &TasklistVersionsResult{Path: resolved, Versions: []TasklistVersion{}}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='versions'`).Scan(&n); err != nil || n == 0 {
		return out, nil // 旧库无 versions 表：空结果（nil 形态，不崩）
	}
	rows, err := db.Query(`SELECT pack, COALESCE(version,''), COALESCE(release_date,''), status, COALESCE(note,'') FROM versions ORDER BY pack DESC`)
	if err != nil {
		return nil, fmt.Errorf("任务数据库读取失败：%w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var v TasklistVersion
		if err := rows.Scan(&v.Pack, &v.Version, &v.ReleaseDate, &v.Status, &v.Note); err != nil {
			return nil, fmt.Errorf("任务数据库读取失败：%w", err)
		}
		out.Versions = append(out.Versions, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("任务数据库读取失败：%w", err)
	}
	out.HasTable = true
	return out, nil
}

// TestTasklistDBResult is the 实验室「测试连接」payload.
type TestTasklistDBResult struct {
	Path      string `json:"path"`     // 解析后的路径
	OK        bool   `json:"ok"`       // true = 可读
	Tasks     int    `json:"tasks"`    // 可读时的任务总数
	Error     string `json:"error"`    // 不可读时的原因（前端直接展示）
	ReadWrite bool   `json:"readOnly"` // 恒 true——探测句柄同样 mode=ro（红线可见化）
}

// tasklistOverviewCacheEntry is one cached overview snapshot.
type tasklistOverviewCacheEntry struct {
	overview  *TasklistOverview
	fetchedAt time.Time
}

// tasklistOverviewCache caches overviews per resolved db path (30s TTL).
var tasklistOverviewCache = struct {
	sync.Mutex
	entries map[string]tasklistOverviewCacheEntry
}{entries: map[string]tasklistOverviewCacheEntry{}}

// tasklistHandles keeps one pooled *sql.DB per resolved path so repeated
// panel queries skip the file-open cost while staying read-only. Handles are
// mode=ro connections; idle pooled connections hold no read locks (WAL), so
// tl.py writes proceed concurrently.
var tasklistHandles sync.Map // map[string]*sql.DB

// defaultTasklistDBPath builds the built-in default database location —
// delegated to internal/tasklist (1746 Q2 single source: the agent tool and
// this panel share one path implementation so the readers cannot drift).
// 方案 §三.2 定稿：写死默认值+可配置覆盖，不做首开探测.
func defaultTasklistDBPath() string {
	return tasklist.DefaultPath()
}

// resolveTasklistDBPath applies the override precedence: explicit argument
// (the frontend forwards the settings-view tasklistDbPath value, possibly "")
// wins; empty falls back to the built-in default. Returns "" when neither
// yields a usable location (the caller reports a friendly error).
func resolveTasklistDBPath(override string) string {
	p := strings.TrimSpace(override)
	if p != "" {
		return filepath.Clean(p)
	}
	p = strings.TrimSpace(defaultTasklistDBPath())
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

// readOnlyTasklistDSN builds a mode=ro file URI for the driver (projectiondb
// diskFileDSN 先例：Windows 盘符路径转 file:///C:/... 形式). mode=ro only —
// 不加 immutable=1：tl.py 活写时 WAL 里可能有未 checkpoint 的新数据，
// immutable 会无视 WAL 读到旧快照。
func readOnlyTasklistDSN(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	slash := filepath.ToSlash(abs)
	if runtime.GOOS == "windows" && len(slash) >= 2 && slash[1] == ':' {
		// C:/Users/... → /C:/Users/... so the URI becomes file:///C:/Users/...
		slash = "/" + slash
	}
	u := &url.URL{Scheme: "file", Path: slash}
	// busy_timeout：tl.py 拿写锁的瞬间读侧多等 150ms 而非立刻报忙。
	return u.String() + "?_pragma=busy_timeout%28150%29&mode=ro"
}

// openTasklistReadOnly returns the pooled read-only handle for path.
func openTasklistReadOnly(path string) (*sql.DB, error) {
	if h, ok := tasklistHandles.Load(path); ok {
		return h.(*sql.DB), nil
	}
	db, err := sql.Open("sqlite", readOnlyTasklistDSN(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	actual, ok := tasklistHandles.LoadOrStore(path, db)
	if !ok {
		return db, nil
	}
	// Another goroutine won the race; drop ours, use theirs.
	db.Close()
	return actual.(*sql.DB), nil
}

// tasklistDBMissingError is the friendly missing-database message shared by
// the panel error card and the lab 测试连接 row (方案 §三.4：明确错误+引导).
func tasklistDBMissingError(path string) error {
	return fmt.Errorf("任务数据库不存在：%s（可在 实验室 → 可观测性 → 任务面板 修改数据库路径，或先运行 tl.py 建库）", path)
}

// statTasklistDB validates the db file exists before opening (sql.Open is
// lazy; a missing file would otherwise surface as a raw driver error).
func statTasklistDB(path string) error {
	if path == "" {
		return fmt.Errorf("无法确定任务数据库路径（APPDATA 未设置），请在 实验室 → 可观测性 → 任务面板 手动指定数据库路径")
	}
	if fi, err := os.Stat(path); err != nil || fi.IsDir() {
		return tasklistDBMissingError(path)
	}
	return nil
}

// GetTasklistOverview returns the 总览 tab payload (four stat cards +
// distributions). refresh=true bypasses the 30s cache (手动刷新按钮).
func (a *App) GetTasklistOverview(path string, refresh bool) (*TasklistOverview, error) {
	resolved := resolveTasklistDBPath(path)
	if !refresh {
		tasklistOverviewCache.Lock()
		entry, ok := tasklistOverviewCache.entries[resolved]
		tasklistOverviewCache.Unlock()
		if ok && time.Since(entry.fetchedAt) < tasklistCacheTTL {
			cached := *entry.overview
			cached.Cached = true
			return &cached, nil
		}
	}
	overview, err := buildTasklistOverview(resolved)
	if err != nil {
		return nil, err
	}
	tasklistOverviewCache.Lock()
	tasklistOverviewCache.entries[resolved] = tasklistOverviewCacheEntry{overview: overview, fetchedAt: time.Now()}
	tasklistOverviewCache.Unlock()
	cached := *overview
	return &cached, nil
}

// buildTasklistOverview runs the aggregates in one pass over the db.
func buildTasklistOverview(resolved string) (*TasklistOverview, error) {
	if err := statTasklistDB(resolved); err != nil {
		return nil, err
	}
	db, err := openTasklistReadOnly(resolved)
	if err != nil {
		return nil, fmt.Errorf("任务数据库无法打开（只读模式）：%w", err)
	}
	ov := &TasklistOverview{Path: resolved, GeneratedAt: time.Now().Format(time.RFC3339)}
	if err := db.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&ov.Total); err != nil {
		return nil, fmt.Errorf("任务数据库读取失败：%w", err)
	}
	const openCond = `WHERE status NOT IN ('done','verified','cancelled')`
	if err := db.QueryRow(`SELECT COUNT(*) FROM tasks ` + openCond).Scan(&ov.Pending); err != nil {
		return nil, fmt.Errorf("任务数据库读取失败：%w", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM tasks WHERE status IN ('done','verified')`).Scan(&ov.Done); err != nil {
		return nil, fmt.Errorf("任务数据库读取失败：%w", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM tasks WHERE status = 'cancelled'`).Scan(&ov.Cancelled); err != nil {
		return nil, fmt.Errorf("任务数据库读取失败：%w", err)
	}
	groups := []struct {
		dst   *[]TasklistCount
		query string
	}{
		{&ov.ByStatus, `SELECT status, COUNT(*) FROM tasks GROUP BY status ORDER BY COUNT(*) DESC`},
		{&ov.ByDomain, `SELECT COALESCE(domain,''), COUNT(*) FROM tasks GROUP BY domain ORDER BY COUNT(*) DESC`},
		// 优先级分布按 prio_mark（tl.py stats「未完成按优先级」同列口径；
		// 空桶由前端显示为「未标」）。
		{&ov.ByPriority, `SELECT COALESCE(prio_mark,''), COUNT(*) FROM tasks GROUP BY prio_mark ORDER BY COUNT(*) DESC`},
		{&ov.OpenByDomain, `SELECT COALESCE(domain,''), COUNT(*) FROM tasks ` + openCond + ` GROUP BY domain ORDER BY COUNT(*) DESC`},
		{&ov.OpenByPriority, `SELECT COALESCE(prio_mark,''), COUNT(*) FROM tasks ` + openCond + ` GROUP BY prio_mark ORDER BY COUNT(*) DESC`},
	}
	for _, g := range groups {
		rows, err := db.Query(g.query)
		if err != nil {
			return nil, fmt.Errorf("任务数据库读取失败：%w", err)
		}
		buckets := []TasklistCount{}
		for rows.Next() {
			var c TasklistCount
			if err := rows.Scan(&c.Key, &c.Count); err != nil {
				rows.Close()
				return nil, fmt.Errorf("任务数据库读取失败：%w", err)
			}
			buckets = append(buckets, c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("任务数据库读取失败：%w", err)
		}
		*g.dst = buckets
	}
	return ov, nil
}

// QueryTasks runs the 任务列表 tab query (filters AND-combined; all empty =
// 全量按 num 倒序).
func (a *App) QueryTasks(path string, filters TasklistQueryFilters) (*TasklistQueryResult, error) {
	resolved := resolveTasklistDBPath(path)
	if err := statTasklistDB(resolved); err != nil {
		return nil, err
	}
	started := time.Now()
	db, err := openTasklistReadOnly(resolved)
	if err != nil {
		return nil, fmt.Errorf("任务数据库无法打开（只读模式）：%w", err)
	}
	where, args := buildTasklistWhere(filters, tasklistTasksHasTargetPack(db))
	limit := filters.Limit
	if limit <= 0 || limit > 2000 {
		limit = tasklistQueryLimit
	}
	// tl2159 懒加载续载：offset 分页跳过前 offset 行（负值/越界安全——SQL
	// OFFSET 负值按 0 处理，越界返回空页，前端据此停止续载）。
	offset := filters.Offset
	if offset < 0 {
		offset = 0
	}
	var total int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tasks`+where, args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("任务数据库读取失败：%w", err)
	}
	// tl2420：target_pack 列按库探测（旧库无列 → 字面 0，全行归一未排期，读不崩）。
	tpCol := "0"
	if tasklistTasksHasTargetPack(db) {
		tpCol = "COALESCE(target_pack,0)"
	}
	rows, err := db.Query(`SELECT num, title, status, COALESCE(prio_mark,''), COALESCE(domain,''), COALESCE(created_at,''), COALESCE(done_at,''), COALESCE(leftover,''), COALESCE(block_reason,''), COALESCE(group_tag,''), COALESCE(commit_ref,''), `+tpCol+` FROM tasks`+where+` ORDER BY num DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, fmt.Errorf("任务数据库读取失败：%w", err)
	}
	defer rows.Close()
	// Limited 语义（tl2159 批次化）：「本页之后还有更多行」。首屏 offset=0
	// 时与旧口径 total>limit 等价（页满时）；续载页按累计行数判定。
	out := &TasklistQueryResult{Path: resolved, Total: total, Limited: total > offset+limit, Rows: []TasklistTaskRow{}}
	for rows.Next() {
		var r TasklistTaskRow
		if err := rows.Scan(&r.Num, &r.Title, &r.Status, &r.Priority, &r.Domain, &r.CreatedAt, &r.DoneAt, &r.Leftover, &r.BlockReason, &r.GroupTag, &r.Note, &r.TargetPack); err != nil {
			return nil, fmt.Errorf("任务数据库读取失败：%w", err)
		}
		out.Rows = append(out.Rows, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("任务数据库读取失败：%w", err)
	}
	out.ElapsedMs = time.Since(started).Milliseconds()
	return out, nil
}

// buildTasklistWhere AND-combines the filter bar into a WHERE clause with
// bound parameters (无字符串拼接用户输入——搜索词走参数化+LIKE 转义).
// hasTargetPack（tl2420）：false = 旧库无 target_pack 列——「未排期」筛选
// 退化为无条件（该库全部行都未排期，语义等价），包号筛选恒空集（0=1）。
func buildTasklistWhere(filters TasklistQueryFilters, hasTargetPack bool) (string, []any) {
	var conds []string
	var args []any
	if s := strings.TrimSpace(filters.Status); s != "" {
		conds = append(conds, `status = ?`)
		args = append(args, s)
	}
	if p := strings.TrimSpace(filters.Priority); p != "" {
		// prio_mark 列 = tl.py list 显示与 --prio 过滤的权威列（priority 为
		// 遗留列，仅历史行有值）；大小写不敏感精确匹配。
		conds = append(conds, `LOWER(COALESCE(prio_mark,'')) = LOWER(?)`)
		args = append(args, p)
	}
	if d := strings.TrimSpace(filters.Domain); d != "" {
		conds = append(conds, `COALESCE(domain,'') = ?`)
		args = append(args, d)
	}
	if q := strings.TrimSpace(filters.Search); q != "" {
		// tl2159：搜索口径从标题扩到 title+body（与 tool:tasklist search
		// 口径对齐：LOWER 两侧大小写不敏感子串）；LIKE 转义保留。tl2047：
		// 纯数字搜索词三通道——编号精确匹配 OR 标题含 OR 正文含该数字串。
		// 超 int64 的长数字串 Atoi 失败 → 回落 title+body LIKE，不报错不崩溃。
		like := "%" + strings.ToLower(escapeTasklistLike(q)) + "%"
		if n, err := strconv.Atoi(q); err == nil {
			conds = append(conds, `(num = ? OR LOWER(title) LIKE ? ESCAPE '\' OR LOWER(COALESCE(body,'')) LIKE ? ESCAPE '\')`)
			args = append(args, n, like, like)
		} else {
			conds = append(conds, `(LOWER(title) LIKE ? ESCAPE '\' OR LOWER(COALESCE(body,'')) LIKE ? ESCAPE '\')`)
			args = append(args, like, like)
		}
	}
	if from := strings.TrimSpace(filters.CreatedFrom); from != "" {
		conds = append(conds, `COALESCE(created_at,'') >= ?`)
		args = append(args, from)
	}
	if to := strings.TrimSpace(filters.CreatedTo); to != "" {
		conds = append(conds, `COALESCE(created_at,'') < date(?, '+1 day')`)
		args = append(args, to)
	}
	// tl2420 排期筛选：TargetPack<0 = 未排期（含历史 NULL 与 0）；>0 = 精确包号。
	if f := filters.TargetPack; f != 0 && hasTargetPack {
		if f < 0 {
			conds = append(conds, `COALESCE(target_pack,0) = 0`)
		} else {
			conds = append(conds, `COALESCE(target_pack,0) = ?`)
			args = append(args, f)
		}
	} else if f > 0 {
		conds = append(conds, `0 = 1`) // 旧库无列：包号筛选必空（无行能匹配）
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// tasklistTasksHasTargetPack probes whether this db's tasks table carries the
// tl2420 target_pack column（旧库兼容：无列 → false，读路径全部降级为「未排期」，
// 不依赖迁移先跑）。探测走 sqlite_master 建表 SQL 文本包含性——PRAGMA table_info
// 各驱动 Scan 形态不稳，文本探测零 Scan 面且只读。不缓存：迁移只加列，缓存会
// 在「迁移后首个查询」给出 stale false（纯优化层失败模式第九族：缓存不得成为
// 失败源）；单次探测一条读语句，成本可忽略。
func tasklistTasksHasTargetPack(db *sql.DB) bool {
	var createSQL sql.NullString
	err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='tasks'`).Scan(&createSQL)
	if err != nil {
		return false
	}
	return strings.Contains(createSQL.String, "target_pack")
}

// escapeTasklistLike escapes LIKE wildcards in user search input.
func escapeTasklistLike(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(q)
}

// TestTasklistDB probes the configured database for the lab sub-item's
// 测试连接 button. The probe opens the same mode=ro DSN — it never writes.
func (a *App) TestTasklistDB(path string) TestTasklistDBResult {
	resolved := resolveTasklistDBPath(path)
	res := TestTasklistDBResult{Path: resolved, ReadWrite: true}
	if err := statTasklistDB(resolved); err != nil {
		res.Error = err.Error()
		return res
	}
	db, err := openTasklistReadOnly(resolved)
	if err != nil {
		res.Error = fmt.Sprintf("任务数据库无法打开（只读模式）：%v", err)
		return res
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&res.Tasks); err != nil {
		res.Error = fmt.Sprintf("任务数据库读取失败：%v", err)
		return res
	}
	res.OK = true
	return res
}

// CreateTasklistDB bootstraps an EMPTY tasklist database at path (tl1872：
// 面板错误卡「创建任务库」按钮）。MkdirAll + schema 全幂等——已存在即原样
// 返回。写的是空文件本身，不插入任何任务行（只读红线保持：任务数据仍走
// tl.py / 技能脚本 SSOT）。
func (a *App) CreateTasklistDB(path string) (string, error) {
	return tasklist.Create(path)
}

// OpenTasklistDBLocation reveals the resolved database file in the system
// file manager (lab sub-item 打开所在位置; revealPath launches detached and
// never waits — OpenLogDir precedent).
func (a *App) OpenTasklistDBLocation(path string) error {
	resolved := resolveTasklistDBPath(path)
	if resolved == "" {
		return fmt.Errorf("无法确定任务数据库路径（APPDATA 未设置），请手动指定数据库路径")
	}
	return a.RevealPath(resolved)
}

// ----- tl1775 从浏览器打开看板 -----

// TasklistBoardOpenResult is the 面板头部「浏览器打开」按钮 payload.
type TasklistBoardOpenResult struct {
	Path         string `json:"path"`         // 看板 html 实际路径
	Stale        bool   `json:"stale"`        // true = 打开时看板仍早于数据库（刷新失败时可能成立）
	Opened       bool   `json:"opened"`       // true = 已交给系统默认浏览器
	Error        string `json:"error"`        // 非空 = 失败原因（前端直接展示）
	Refreshed    bool   `json:"refreshed"`    // tl2363: true = 本次点击实际跑了 tl.py export
	RefreshMs    int64  `json:"refreshMs"`    // tl2363: 刷新耗时毫秒（未触发/未成功为 0）
	RefreshError string `json:"refreshError"` // tl2363: 刷新失败原因（空=成功或未触发；已打开旧看板时前端提示）
}

// tasklistBoardFileName 与 tl.py HTML_PATH 同名同目录约定（<TLDIR>/
// tasklist.html）：tl.py export 的 html 产物固定落在 db 同目录。
const tasklistBoardFileName = "tasklist.html"

// openTasklistBoardFile hands the board file to the OS shell（注入缝：
// 测试替换为捕获桩，绝不真开浏览器）.
var openTasklistBoardFile = defaultOpenTasklistBoardFile

// defaultOpenTasklistBoardFile opens the board in the system default browser
// without blocking and without flashing a terminal: cmd /c start backgrounds
// the file-association launch and proc.Command hides the console window on
// Windows（AGENTS 纪律：禁 explorer 前台阻塞——start 后台化；首个 "" 是 start
// 的窗口标题占位，路径含空格由 exec 的 argv 转义自动加引号）. Never Waits.
func defaultOpenTasklistBoardFile(path string) error {
	switch runtime.GOOS {
	case "windows":
		return proc.Command("cmd", "/c", "start", "", path).Start()
	case "darwin":
		return proc.Command("open", path).Start()
	default:
		return proc.Command("xdg-open", path).Start()
	}
}

// tasklistDataModTime returns the freshest mtime over the db and its WAL
// companion（tl2363 过期判定修正：SQLite 写入先落 tasklist.db-wal，主库文件
// mtime 可能数小时不动——本机实测主库停在 12:41 而 wal 到 13:57。只比主库会
// 漏判过期；取两者较大值，wal 不存在时即主库自身）.
func tasklistDataModTime(dbPath string) time.Time {
	latest := time.Time{}
	for _, p := range []string{dbPath, dbPath + "-wal"} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.ModTime().After(latest) {
			latest = fi.ModTime()
		}
	}
	return latest
}

// boardState is the staleness verdict over the board file: exists=false 表示
// 看板尚未导出；stale = 看板 mtime 早于 db/db-wal 的最新 mtime.
func boardState(resolved, board string) (exists bool, stale bool) {
	bfi, err := os.Stat(board)
	if err != nil || bfi.IsDir() {
		return false, false
	}
	return true, bfi.ModTime().Before(tasklistDataModTime(resolved))
}

// OpenTasklistBoard opens the tl.py export 看板（tasklist.html，与 db 同目录）
// in the system default browser（tl1775：方案 a=静态看板，file 关联打开；
// tl serve 动态版不在本期）. tl2363 起打开前兜底保证新鲜：看板缺失或过期
// （含 WAL 判定）先经 tl.py 子进程通道跑 `export --no-xlsx`（tl.py 旧版不认
// 该旗标时退回全量 export），互斥保证连点只跑一个导出。纯优化层：刷新失败
// 不拦截打开——看板还在就照样开并把原因带回 RefreshError；只有看板根本
// 不存在且刷新失败才报错.
func (a *App) OpenTasklistBoard(path string) TasklistBoardOpenResult {
	resolved := resolveTasklistDBPath(path)
	res := TasklistBoardOpenResult{}
	if err := statTasklistDB(resolved); err != nil {
		res.Error = err.Error()
		return res
	}
	board := filepath.Join(filepath.Dir(resolved), tasklistBoardFileName)
	res.Path = board
	exists, stale := boardState(resolved, board)
	if !exists || stale {
		if tasklistBoardRefreshMu.TryLock() {
			outcome := refreshTasklistBoard(resolved)
			tasklistBoardRefreshMu.Unlock()
			res.Refreshed = outcome.refreshed
			res.RefreshMs = outcome.elapsedMs
			res.RefreshError = outcome.err
			exists, stale = boardState(resolved, board)
		}
		// TryLock 未拿到 = 已有刷新在飞（连点第二击）：不重复起导出、不等待，
		// 直接按当前板状态走（多半 stale=true 照样打开旧板）。
	}
	if !exists {
		if res.RefreshError != "" {
			res.Error = fmt.Sprintf("看板不存在且自动导出失败：%s。导出依赖本机 Python + tl.py（%s）；修复后重新点击「浏览器打开」即会自动生成", res.RefreshError, tlPyScriptPath())
		} else {
			res.Error = fmt.Sprintf("看板尚未导出：%s（点击「浏览器打开」会自动运行 tl.py export 生成，需本机可用 Python）", board)
		}
		return res
	}
	if err := openTasklistBoardFile(board); err != nil {
		res.Error = fmt.Sprintf("无法在系统浏览器打开看板：%v", err)
		return res
	}
	res.Opened = true
	res.Stale = stale
	return res
}
