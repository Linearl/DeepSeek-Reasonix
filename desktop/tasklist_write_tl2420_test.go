package main

// tl2420 tests —— 目标版本字段（versions 表 + tasks.target_pack）读写通道。
// 覆盖矩阵（任务书 §三 验收 3/6 的 Go 侧钉面）：
//   R1 新库读：QueryTasks targetPack 归一（NULL→0）+ 三态筛选（包号/未排期/不过滤）
//   R2 旧库（无 target_pack 列）nil 形态：QueryTasks/Detail 读不崩；包号筛选恒空集；
//      未排期筛选=全量；TargetPack 行值恒 0
//   R3 ListTasklistVersions：新库 pack 倒序全量；旧库无 versions 表 → 空数组不崩
//   R4 破坏即红①（Go 侧）：target 值形态白名单——负值/字母/超大数拒绝且零 spawn
//   R5 破坏即红②（argv 形状）：target 变化走 tl.py set --target=target-only 形态；
//      0 → clear；同值不 spawn；hash 含 targetPack（target 改动触发保存）
//   R6 tlpyTargetArgv 形状白名单

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// seedTasklistDBWithTarget builds the tl2420-era fixture: tasks 带 target_pack 列
// + versions 表（167 released / 168 planned），行集与 seedTasklistDB 同形外加
// target 归属。
func seedTasklistDBWithTarget(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tasklist.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open fixture db: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE tasks (
		num INTEGER PRIMARY KEY, title TEXT NOT NULL, status TEXT NOT NULL, domain TEXT,
		priority TEXT, prio_mark TEXT, created_at TEXT, done_at TEXT, leftover TEXT,
		block_reason TEXT, group_tag TEXT, body TEXT, commit_ref TEXT, target_pack INTEGER)`); err != nil {
		t.Fatalf("create tasks: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE versions (
		pack INTEGER PRIMARY KEY, version TEXT, release_date TEXT,
		status TEXT NOT NULL DEFAULT 'planned', note TEXT)`); err != nil {
		t.Fatalf("create versions: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO versions VALUES
		(167, '1.38.3-20261222-2020', '2026-12-22', 'released', '内部包'),
		(168, '', '', 'planned', '开发中')`); err != nil {
		t.Fatalf("seed versions: %v", err)
	}
	seed := []struct {
		num  int
		ttl  string
		st   string
		mark string
		tp   any
	}{
		{4, "待办测试任务四", "pending", "P1", nil},     // 未排期（NULL）
		{6, "包167锁定件", "done", "P1", 167},        // released 包内
		{7, "包168在排件", "in_progress", "P2", 168}, // planned 包内
	}
	for _, r := range seed {
		if _, err := db.Exec(`INSERT INTO tasks (num, title, status, domain, prio_mark, created_at, target_pack)
			VALUES (?,?,?,?,?,?,?)`, r.num, r.ttl, r.st, "测试", r.mark, "2026-12-20", r.tp); err != nil {
			t.Fatalf("seed row %d: %v", r.num, err)
		}
	}
	return path
}

// ── R1 新库读 + 三态筛选 ─────────────────────────────────────────────

func TestQueryTasksTargetPackFilters(t *testing.T) {
	path := seedTasklistDBWithTarget(t)
	resetTasklistCaches(t)
	app := &App{}

	// 不过滤：全行带归一值（NULL→0）。
	res, err := app.QueryTasks(path, TasklistQueryFilters{})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	got := map[int]int{}
	for _, r := range res.Rows {
		got[r.Num] = r.TargetPack
	}
	if got[4] != 0 || got[6] != 167 || got[7] != 168 {
		t.Fatalf("targetPack 归一/读取出错: %+v", got)
	}

	// 包号筛选 167：仅 6。
	res, err = app.QueryTasks(path, TasklistQueryFilters{TargetPack: 167})
	if err != nil {
		t.Fatalf("query 167: %v", err)
	}
	if len(res.Rows) != 1 || res.Rows[0].Num != 6 {
		t.Fatalf("target=167 rows: %+v", res.Rows)
	}

	// 未排期筛选（-1）：仅 4。
	res, err = app.QueryTasks(path, TasklistQueryFilters{TargetPack: -1})
	if err != nil {
		t.Fatalf("query none: %v", err)
	}
	if len(res.Rows) != 1 || res.Rows[0].Num != 4 {
		t.Fatalf("target=none rows: %+v", res.Rows)
	}
}

// ── R2 旧库 nil 形态（无 target_pack 列读不崩）────────────────────────

func TestQueryTasksTargetPackLegacyDB(t *testing.T) {
	path := seedTasklistDB(t) // 旧形态 fixture：无 target_pack、无 versions
	resetTasklistCaches(t)
	app := &App{}

	res, err := app.QueryTasks(path, TasklistQueryFilters{})
	if err != nil {
		t.Fatalf("legacy query: %v", err)
	}
	for _, r := range res.Rows {
		if r.TargetPack != 0 {
			t.Fatalf("legacy row %d targetPack=%d, want 0", r.Num, r.TargetPack)
		}
	}
	// 包号筛选恒空集（不是报错）。
	res, err = app.QueryTasks(path, TasklistQueryFilters{TargetPack: 167})
	if err != nil {
		t.Fatalf("legacy query pack filter: %v", err)
	}
	if len(res.Rows) != 0 || res.Total != 0 {
		t.Fatalf("legacy pack filter should be empty: %+v", res)
	}
	// 未排期筛选 = 全量（该库全部未排期，语义等价）。
	resAll, _ := app.QueryTasks(path, TasklistQueryFilters{})
	resNone, err := app.QueryTasks(path, TasklistQueryFilters{TargetPack: -1})
	if err != nil {
		t.Fatalf("legacy query none filter: %v", err)
	}
	if resAll.Total != resNone.Total {
		t.Fatalf("legacy none filter total drift: %d vs %d", resAll.Total, resNone.Total)
	}
	// 详情读不崩、targetPack=0。
	d, err := app.GetTasklistTaskDetail(path, 4)
	if err != nil {
		t.Fatalf("legacy detail: %v", err)
	}
	if d.TargetPack != 0 {
		t.Fatalf("legacy detail targetPack=%d", d.TargetPack)
	}
}

// ── R3 ListTasklistVersions ─────────────────────────────────────────

func TestListTasklistVersions(t *testing.T) {
	app := &App{}

	// 新库：pack 倒序全量。（seed 先注册 TempDir cleanup，reset 后注册关
	// handles cleanup——LIFO 保证删目录前先关池连接，Windows 文件锁不阻塞。）
	path := seedTasklistDBWithTarget(t)
	resetTasklistCaches(t)
	res, err := app.ListTasklistVersions(path)
	if err != nil {
		t.Fatalf("versions: %v", err)
	}
	if !res.HasTable || len(res.Versions) != 2 {
		t.Fatalf("versions result: %+v", res)
	}
	if res.Versions[0].Pack != 168 || res.Versions[1].Pack != 167 {
		t.Fatalf("pack DESC order: %+v", res.Versions)
	}
	if res.Versions[1].Status != "released" || res.Versions[1].Version != "1.38.3-20261222-2020" {
		t.Fatalf("released row meta: %+v", res.Versions[1])
	}

	// 旧库：无 versions 表 → HasTable=false 空数组，不报错。
	legacy := seedTasklistDB(t)
	resetTasklistCaches(t) // 中段第二个 seed：再注册一次关 handles（LIFO 先于其 TempDir 删除）
	res, err = app.ListTasklistVersions(legacy)
	if err != nil {
		t.Fatalf("legacy versions: %v", err)
	}
	if res.HasTable || len(res.Versions) != 0 {
		t.Fatalf("legacy versions should be empty: %+v", res)
	}
}

// ── R4 破坏即红①：target 值形态白名单拒写零 spawn ─────────────────────

func TestSaveTasklistTargetWhitelistRejection(t *testing.T) {
	path := seedTasklistDBWithTarget(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	calls := installTlPyStub(t)
	app := &App{}

	detail, err := app.GetTasklistTaskDetail(path, 7) // 在排件 target=168
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	req := TasklistTaskSaveRequest{
		Path: path, Num: 7, BaseHash: detail.Hash,
		Title: detail.Title, Body: detail.Body, Status: detail.Status,
		Priority: detail.Priority, Domain: detail.Domain, TargetPack: detail.TargetPack,
	}
	for _, bad := range []int{-1, -5, 1 << 31} {
		r := req
		r.TargetPack = bad
		if res := app.SaveTasklistTask(r); res.Ok || res.Error == "" {
			t.Fatalf("bad targetPack %d accepted: %+v", bad, res)
		}
	}
	// 非法形态即便过了 int 关也要在 argv 期拒（1<<31 已归一为 0=clear 的情形
	// 单独钉：负值必须被拒，不许静默归一为 clear——那是语义改变）。
	if len(*calls) != 0 {
		t.Fatalf("runner spawned on rejected targets: %v", *calls)
	}
}

// ── R5 破坏即红②：target 变化走 set --target 形态 + hash 联动 ────────

func TestSaveTasklistTargetArgvAndHash(t *testing.T) {
	path := seedTasklistDBWithTarget(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	stub := installTlPyWriteStub(t)
	app := &App{}

	detail, err := app.GetTasklistTaskDetail(path, 7)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	// 同值保存（target 不变）→ 零 target 步。
	req := TasklistTaskSaveRequest{
		Path: path, Num: 7, BaseHash: detail.Hash,
		Title: detail.Title, Body: detail.Body, Status: detail.Status,
		Priority: detail.Priority, Domain: detail.Domain, TargetPack: detail.TargetPack,
	}
	if res := app.SaveTasklistTask(req); !res.Ok {
		t.Fatalf("no-op save failed: %+v", res)
	}
	for _, c := range writeSteps(stub) {
		if strings.Contains(strings.Join(c.argv, " "), "--target=") {
			t.Fatalf("no-change save spawned a target step: %v", c.argv)
		}
	}
	// 改包 168→169：argv 出现 --target=169（target-only set，不带 status）。
	req.TargetPack = 169
	if res := app.SaveTasklistTask(req); !res.Ok {
		t.Fatalf("target save failed: %+v", res)
	}
	var hit bool
	for _, c := range writeSteps(stub) {
		if containsExact(c.argv, "--target=169") {
			hit = true
			if len(c.argv) != 4 || c.argv[1] != "set" || c.argv[2] != "7" {
				t.Fatalf("target argv shape: %v", c.argv)
			}
		}
	}
	if !hit {
		t.Fatalf("no --target=169 step in %v", writeSteps(stub))
	}
	// 清空：TargetPack=0 → --target=clear。
	req.TargetPack = 0
	if res := app.SaveTasklistTask(req); !res.Ok {
		t.Fatalf("clear save failed: %+v", res)
	}
	var hitClear bool
	for _, c := range writeSteps(stub) {
		if containsExact(c.argv, "--target=clear") {
			hitClear = true
		}
	}
	if !hitClear {
		t.Fatalf("no --target=clear step")
	}
	// hash 联动：保存前外部直改 fixture 库 target_pack（Go 重读哈希随之变化）→
	// 旧 baseHash 必拒（护栏2 覆盖新字段；fixture 为临时测试库，非生产库）。
	xdb, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open fixture for external write: %v", err)
	}
	if _, err := xdb.Exec("UPDATE tasks SET target_pack = 170 WHERE num = 7"); err != nil {
		t.Fatalf("external target_pack write: %v", err)
	}
	xdb.Close()
	stale := TasklistTaskSaveRequest{
		Path: path, Num: 7, BaseHash: detail.Hash, // 旧哈希（target=168 形态）
		Title: detail.Title, Body: detail.Body, Status: detail.Status,
		Priority: detail.Priority, Domain: detail.Domain, TargetPack: 170,
	}
	res := app.SaveTasklistTask(stale)
	if res.Ok || !res.Conflict {
		t.Fatalf("stale hash with externally changed target accepted: %+v", res)
	}
}

// ── R6 tlpyTargetArgv 形状 ──────────────────────────────────────────

func TestTlpyTargetArgvShape(t *testing.T) {
	got := tlpyTargetArgv("tl.py", 42, "167")
	want := []string{"tl.py", "set", "42", "--target=167"}
	if len(got) != len(want) {
		t.Fatalf("argv len: %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("argv[%d]: %q want %q", i, got[i], want[i])
		}
	}
	for _, ok := range []string{"clear", "1", "167"} {
		if !tlpyTargetValuePattern.MatchString(ok) {
			t.Fatalf("pattern rejects %q", ok)
		}
	}
	for _, bad := range []string{"", "0", "-1", "0167", "abc", "167; rm x", "9999999999"} {
		if tlpyTargetValuePattern.MatchString(bad) {
			t.Fatalf("pattern accepts %q", bad)
		}
	}
}
