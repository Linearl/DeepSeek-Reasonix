package main

// tl2159 批1 tests —— 写通道（tl.py 子进程）+ 详情读 + offset 续载 + body 搜索。
//
// 破坏即红对偶钉面（任务书验收 7 与安全面逐条）：
//   ① 白名单对偶：非法状态值/非法优先级/非法编号 → 拒绝且 runner 零调用
//      （TestSaveTasklistTaskWhitelistRejection——过滤器拆除即红：删掉
//      validateTlPyFieldChange 后本测试必红）。
//   ② 护栏2 对偶：哈希不一致 → Conflict 拒写零 spawn（TestSaveTasklistTaskConflict
//      ——删掉 BaseHash 比对即红）。
//   ③ 护栏3 对偶：tl.py 非零退出 → stderr 原文进 Error（TestSaveTasklistTaskNonZeroExit）。
//   ④ 护栏1 对偶：tl.py 缺失 → probe Available=false 带原因（TestProbeTasklistWriteUnavailable）。
//   ⑤ offset 续载 + Limited 逐页语义（TestQueryTasksOffsetPagination）。
//   ⑥ body 全文搜索命中标题不含词的任务（TestQueryTasksSearchBody——验收 5）。
//
// runner seam：tlpyRun 全程用捕获桩替换——单测零真 python、零真 spawn。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// installTlPyStub swaps the runner seam (argv capture, all-success) and
// restores it on cleanup. Single tests that need failure shapes re-stub with
// their own closure (见 TestSaveTasklistTaskNonZeroExit / ProbeTasklistWriteAvailable).
func installTlPyStub(t *testing.T) *[][]string {
	t.Helper()
	calls := &[][]string{}
	orig := tlpyRun
	t.Cleanup(func() { tlpyRun = orig })
	tlpyRun = func(python string, argv []string, timeout time.Duration) (string, string, error) {
		*calls = append(*calls, argv)
		return "ok stdout\n", "", nil
	}
	return calls
}

// tempTlPyScript touches a real file for REASONIX_TL_PY (probe 的 stat 门槛)
// 并重置 python 发现缓存（包级缓存跨用例污染）.
func tempTlPyScript(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tl.py")
	if err := os.WriteFile(path, []byte("# fixture tl.py\n"), 0o600); err != nil {
		t.Fatalf("write fixture tl.py: %v", err)
	}
	t.Setenv("REASONIX_TL_PY", path)
	t.Cleanup(func() {
		tlpyMu.Lock()
		tlpyPythonCache = ""
		tlpyMu.Unlock()
	})
	return path
}

// ── ① 白名单对偶 ────────────────────────────────────────────────────

func TestSaveTasklistTaskWhitelistRejection(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	calls := installTlPyStub(t)
	app := &App{}

	detail, err := app.GetTasklistTaskDetail(path, 4)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	base := func() TasklistTaskSaveRequest {
		return TasklistTaskSaveRequest{
			Path: path, Num: 4, BaseHash: detail.Hash,
			Title: detail.Title, Body: detail.Body, Status: detail.Status,
			Priority: detail.Priority, Domain: detail.Domain,
		}
	}

	// 非法状态（8 态之外 / 注入串 / 大小写变体）。
	for _, bad := range []string{"done; rm -rf x", "DONE", "in-progress", ""} {
		req := base()
		req.Status = bad
		res := app.SaveTasklistTask(req)
		if res.Ok || res.Error == "" {
			t.Fatalf("bad status %q accepted: %+v", bad, res)
		}
	}
	// 非法优先级（P0-P3 之外）。
	for _, bad := range []string{"P9", "urgent", "P0 --dry-run"} {
		req := base()
		req.Priority = bad
		res := app.SaveTasklistTask(req)
		if res.Ok || res.Error == "" {
			t.Fatalf("bad priority %q accepted: %+v", bad, res)
		}
	}
	// 非法编号。
	req := base()
	req.Num = 0
	if res := app.SaveTasklistTask(req); res.Ok || res.Error == "" {
		t.Fatalf("bad num accepted: %+v", res)
	}
	// 空标题。
	req = base()
	req.Title = "   "
	if res := app.SaveTasklistTask(req); res.Ok || res.Error == "" {
		t.Fatalf("blank title accepted: %+v", res)
	}
	if len(*calls) != 0 {
		t.Fatalf("runner spawned on rejected requests: %v", *calls)
	}
}

// ── argv 形状白名单（edit/set/commit 三分支逐面）─────────────────────

func TestSaveTasklistTaskArgvWhitelist(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	calls := installTlPyStub(t)
	// body 临时文件在保存返回后已被清理（生产正确行为）——内容只能在 stub
	// 执行窗口内捕获：stub 看到 --body-file= 时立刻把文件内容抄下来。
	bodySeen := &[]string{}
	orig := tlpyRun
	t.Cleanup(func() { tlpyRun = orig })
	inner := tlpyRun
	tlpyRun = func(python string, argv []string, timeout time.Duration) (string, string, error) {
		for _, arg := range argv {
			if strings.HasPrefix(arg, "--body-file=") {
				raw, err := os.ReadFile(strings.TrimPrefix(arg, "--body-file="))
				if err != nil {
					return "", "", err
				}
				*bodySeen = append(*bodySeen, string(raw))
			}
		}
		return inner(python, argv, timeout)
	}
	app := &App{}

	detail, err := app.GetTasklistTaskDetail(path, 4)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	// title/body/status/priority 全变 + domain 清空（显式置 ""）。
	res := app.SaveTasklistTask(TasklistTaskSaveRequest{
		Path: path, Num: 4, BaseHash: detail.Hash,
		Title: "  改后标题（含引号\"与分号;）  ", Body: "# 新正文\n- 列表项", Status: "done",
		Priority: "P0", Domain: "",
	})
	if !res.Ok {
		t.Fatalf("save failed: %+v", res)
	}
	if len(*bodySeen) != 1 || (*bodySeen)[0] != "# 新正文\n- 列表项" {
		t.Fatalf("body temp file content drift: %q", *bodySeen)
	}
	// 过滤 python 发现期的 --help 探测调用（discoverTlPyPython 与业务调用
	// 共用 runner seam；白名单断言只看业务三步 edit/set/commit）。
	var steps [][]string
	for _, argv := range *calls {
		if len(argv) >= 2 && argv[len(argv)-1] == "--help" {
			continue
		}
		steps = append(steps, argv)
	}
	if len(steps) != 3 {
		t.Fatalf("want edit+set+commit, got %v", *calls)
	}

	allowedFlags := map[string]bool{
		"--title=": true, "--domain=": true, "--prio=": true, "--body-file=": true,
		"--message=": true,
	}
	allowedSubs := map[string]bool{"edit": true, "set": true, "commit": true}

	edit := steps[0]
	if edit[0] != "edit" || edit[1] != "4" {
		t.Fatalf("edit argv head: %v", edit)
	}
	sawTitle, sawBody := false, false
	for _, arg := range edit[2:] {
		eq := strings.Index(arg, "=")
		if eq <= 0 || !allowedFlags[arg[:eq+1]] {
			t.Fatalf("edit argv carries non-whitelisted element %q (full: %v)", arg, edit)
		}
		if strings.HasPrefix(arg, "--title=") {
			sawTitle = true
			// 值含引号/分号仍原样单元素传递（不拆不拼——shell 注入面不存在）。
			if arg != "--title=改后标题（含引号\"与分号;）" {
				t.Fatalf("title value mangled or un-trimmed: %q", arg)
			}
		}
		if strings.HasPrefix(arg, "--body-file=") {
			sawBody = true
			// 临时文件用后即删：保存已返回，此处必须读不到。
			bodyPath := strings.TrimPrefix(arg, "--body-file=")
			if _, err := os.Stat(bodyPath); !os.IsNotExist(err) {
				t.Fatalf("body temp file not removed after save: %v", err)
			}
		}
	}
	if !sawTitle || !sawBody {
		t.Fatalf("edit argv missing title/body-file: %v", edit)
	}
	// domain 显式清空 → --domain= 等号空值（与「未传旗标」区分）。
	if !containsExact(edit, "--domain=") {
		t.Fatalf("explicit domain clear missing: %v", edit)
	}
	if containsExact(edit, "--prio=P0") == false {
		t.Fatalf("priority change missing: %v", edit)
	}

	set := steps[1]
	if len(set) != 3 || set[0] != "set" || set[1] != "4" || set[2] != "done" {
		t.Fatalf("set argv: %v", set)
	}
	commit := steps[2]
	if commit[0] != "commit" {
		t.Fatalf("commit argv head: %v", commit)
	}
	for _, arg := range commit[1:] {
		eq := strings.Index(arg, "=")
		if eq <= 0 || !allowedFlags[arg[:eq+1]] {
			t.Fatalf("commit argv carries non-whitelisted element %q", arg)
		}
	}
	for _, argv := range steps {
		if !allowedSubs[argv[0]] {
			t.Fatalf("non-whitelisted subcommand %q", argv[0])
		}
	}
}

func containsExact(argv []string, want string) bool {
	for _, a := range argv {
		if a == want {
			return true
		}
	}
	return false
}

// 未变化字段零 spawn（diff 裁剪）。
func TestSaveTasklistTaskNoChange(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	calls := installTlPyStub(t)
	app := &App{}
	detail, err := app.GetTasklistTaskDetail(path, 4)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	res := app.SaveTasklistTask(TasklistTaskSaveRequest{
		Path: path, Num: 4, BaseHash: detail.Hash,
		Title: detail.Title, Body: detail.Body, Status: detail.Status,
		Priority: detail.Priority, Domain: detail.Domain,
	})
	if !res.Ok || res.Output == "" {
		t.Fatalf("no-change save: %+v", res)
	}
	if len(*calls) != 0 {
		t.Fatalf("no-change save spawned: %v", *calls)
	}
}

// ── ② 护栏2 对偶：外部修改 → 拒写 ──────────────────────────────────

func TestSaveTasklistTaskConflict(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	calls := installTlPyStub(t)
	app := &App{}
	detail, err := app.GetTasklistTaskDetail(path, 4)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	// 模拟弹窗打开期间外部（tl.py/其他面板）改库：换一个不匹配的哈希。
	res := app.SaveTasklistTask(TasklistTaskSaveRequest{
		Path: path, Num: 4, BaseHash: "deadbeef",
		Title: "外部覆盖标题", Body: detail.Body, Status: detail.Status,
		Priority: detail.Priority, Domain: detail.Domain,
	})
	if res.Ok || !res.Conflict {
		t.Fatalf("conflict not detected: %+v", res)
	}
	if !strings.Contains(res.Error, "已被外部修改") {
		t.Fatalf("conflict reason: %q", res.Error)
	}
	if len(*calls) != 0 {
		t.Fatalf("conflict save spawned: %v", *calls)
	}
}

// ── ③ 护栏3 对偶：非零退出 → stderr 原文展示 ────────────────────────

func TestSaveTasklistTaskNonZeroExit(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	orig := tlpyRun
	t.Cleanup(func() { tlpyRun = orig })
	tlpyRun = func(python string, argv []string, timeout time.Duration) (string, string, error) {
		// python 发现期的 --help 探测放行（否则保存卡在探测阶段，到不了
		// 业务调用——护栏3 断言的是业务调用的 stderr 回传）。
		if len(argv) >= 2 && argv[len(argv)-1] == "--help" {
			return "usage: tl.py", "", nil
		}
		return "", "错误：任务 4 不存在", errors.New("exit status 1")
	}
	app := &App{}
	detail, err := app.GetTasklistTaskDetail(path, 4)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	res := app.SaveTasklistTask(TasklistTaskSaveRequest{
		Path: path, Num: 4, BaseHash: detail.Hash,
		Title: "新标题", Body: detail.Body, Status: detail.Status,
		Priority: detail.Priority, Domain: detail.Domain,
	})
	if res.Ok {
		t.Fatalf("failed tl.py run reported ok: %+v", res)
	}
	if !strings.Contains(res.Error, "错误：任务 4 不存在") {
		t.Fatalf("stderr原文 not surfaced: %q", res.Error)
	}
}

// ── ④ 护栏1 对偶：tl.py 缺失 → 不可用带原因 ─────────────────────────

func TestProbeTasklistWriteUnavailable(t *testing.T) {
	t.Setenv("REASONIX_TL_PY", filepath.Join(t.TempDir(), "nope.py"))
	t.Cleanup(func() {
		tlpyMu.Lock()
		tlpyPythonCache = ""
		tlpyMu.Unlock()
	})
	app := &App{}
	probe := app.ProbeTasklistWrite()
	if probe.Available {
		t.Fatalf("probe available with missing tl.py: %+v", probe)
	}
	if probe.Reason == "" || !strings.Contains(probe.Reason, "不存在") {
		t.Fatalf("probe reason: %q", probe.Reason)
	}
	if probe.ScriptPath == "" {
		t.Fatal("probe must carry the script path")
	}
}

// ProbeTasklistWrite available：桩 runner 让 --help 探测成功。
func TestProbeTasklistWriteAvailable(t *testing.T) {
	tempTlPyScript(t)
	orig := tlpyRun
	t.Cleanup(func() { tlpyRun = orig })
	tlpyRun = func(python string, argv []string, timeout time.Duration) (string, string, error) {
		if len(argv) >= 2 && argv[len(argv)-1] == "--help" {
			return "usage: tl.py", "", nil
		}
		return "ok stdout\n", "", nil
	}
	app := &App{}
	probe := app.ProbeTasklistWrite()
	if !probe.Available || probe.Python == "" {
		t.Fatalf("probe should be available: %+v", probe)
	}
}

// ── 详情读：body/commit_ref/时间线/哈希 ─────────────────────────────

func TestGetTasklistTaskDetail(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	// changelog.tsv fixture：任务 4 两条 + 任务 5 一条 + 注释行 + 病行。
	dir := filepath.Dir(path)
	cl := "# header\n" +
		"2026-12-10 09:00:00\t4\tstatus\tpending\tin_progress\n" +
		"2026-12-10 09:30:00\t5\tedit\t\t改了 title\n" +
		"病行不该出现\n" +
		"2026-12-10 10:00:00\t4\tedit\t\t改了 body(120 字符)\n"
	if err := os.WriteFile(filepath.Join(dir, "changelog.tsv"), []byte(cl), 0o600); err != nil {
		t.Fatalf("write changelog fixture: %v", err)
	}
	app := &App{}
	d, err := app.GetTasklistTaskDetail(path, 4)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if d.Num != 4 || d.Title != "待办测试任务四" || d.Status != "pending" || d.Priority != "P1" || d.Domain != "记忆" {
		t.Fatalf("detail fields: %+v", d)
	}
	if d.Hash == "" || len(d.Hash) != 64 {
		t.Fatalf("detail hash: %q", d.Hash)
	}
	want := tasklistContentHash(d.Title, d.Status, d.Priority, d.Domain, d.Body)
	if d.Hash != want {
		t.Fatalf("hash drift: %q vs %q", d.Hash, want)
	}
	// 哈希敏感性：任一可编辑字段变化 → 哈希变化（护栏2 的比较基准必须动）。
	if tasklistContentHash(d.Title+"x", d.Status, d.Priority, d.Domain, d.Body) == d.Hash {
		t.Fatal("hash insensitive to title")
	}
	// 时间线只收本任务、按文件序（最近在末）、病行/他任务行被滤。
	if len(d.Timeline) != 2 {
		t.Fatalf("timeline: %+v", d.Timeline)
	}
	if d.Timeline[0].Field != "status" || d.Timeline[1].Field != "edit" {
		t.Fatalf("timeline order/fields: %+v", d.Timeline)
	}
	// 不存在任务 → 报错不 panic。
	if _, err := app.GetTasklistTaskDetail(path, 999); err == nil {
		t.Fatal("missing task must error")
	}
	// 长值截断（时间线 cell 可读）。
	long := strings.Repeat("长", 200)
	if got := truncateTimelineField(long, 64); len([]rune(got)) > 65 || !strings.HasSuffix(got, "…") {
		t.Fatalf("truncate: %d runes", len([]rune(got)))
	}
}

// ── ⑤ offset 续载 + Limited 逐页语义 ───────────────────────────────

func TestQueryTasksOffsetPagination(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	app := &App{}
	run := func(offset, limit int) *TasklistQueryResult {
		t.Helper()
		res, err := app.QueryTasks(path, TasklistQueryFilters{Offset: offset, Limit: limit})
		if err != nil {
			t.Fatalf("query(offset=%d): %v", offset, err)
		}
		return res
	}
	// 全量 7 行；num 倒序 = 7,6,5,4,3,2,1。
	p1 := run(0, 3)
	if len(p1.Rows) != 3 || p1.Rows[0].Num != 7 || !p1.Limited {
		t.Fatalf("page1: %+v", p1)
	}
	p2 := run(3, 3)
	if len(p2.Rows) != 3 || p2.Rows[0].Num != 4 || !p2.Limited {
		t.Fatalf("page2: %+v", p2)
	}
	p3 := run(6, 3)
	if len(p3.Rows) != 1 || p3.Rows[0].Num != 1 || p3.Limited {
		t.Fatalf("page3: %+v", p3)
	}
	// 越界页：空页且不报错（前端据此停止续载）。
	p4 := run(9, 3)
	if len(p4.Rows) != 0 || p4.Limited {
		t.Fatalf("page4 beyond end: %+v", p4)
	}
	// 负 offset 钳到 0。
	pn := run(-5, 3)
	if len(pn.Rows) != 3 || pn.Rows[0].Num != 7 {
		t.Fatalf("negative offset: %+v", pn)
	}
	// 首页语义与旧口径等价：limit=500 total=7 → Limited=false。
	full := run(0, 0)
	if full.Limited || len(full.Rows) != 7 {
		t.Fatalf("default page: limited=%v rows=%d", full.Limited, len(full.Rows))
	}
}

// ── ⑥ body 全文搜索（验收 5：标题不含词也能命中）────────────────────

func TestQueryTasksSearchBody(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	app := &App{}
	// row5 标题不含「quasipellicula」，正文含 → body 通道命中。
	res, err := app.QueryTasks(path, TasklistQueryFilters{Search: "quasipellicula"})
	if err != nil {
		t.Fatalf("body search: %v", err)
	}
	if res.Total != 1 || len(res.Rows) != 1 || res.Rows[0].Num != 5 {
		t.Fatalf("body search hit: %+v", res)
	}
	// 标题通道零回归（混合文本仍命中）。
	res, err = app.QueryTasks(path, TasklistQueryFilters{Search: "任务四"})
	if err != nil {
		t.Fatalf("title search: %v", err)
	}
	if res.Total != 1 || res.Rows[0].Num != 4 {
		t.Fatalf("title search: %+v", res)
	}
	// LIKE 转义在 body 通道同样生效（row5 body 含 % 字符的搜索）。
	res, err = app.QueryTasks(path, TasklistQueryFilters{Search: "QUASIPELLICULA"})
	if err != nil {
		t.Fatalf("case-insensitive body search: %v", err)
	}
	if res.Total != 1 || res.Rows[0].Num != 5 {
		t.Fatalf("case-insensitive body search: %+v", res)
	}
}

// ── tl2160 第12项：Note（commit_ref）透传——watching 观察期解析源 ──────

func TestQueryTasksNotePassthrough(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	app := &App{}
	res, err := app.QueryTasks(path, TasklistQueryFilters{Status: "watching"})
	if err != nil {
		t.Fatalf("watching query: %v", err)
	}
	if res.Total != 1 || len(res.Rows) != 1 || res.Rows[0].Num != 7 {
		t.Fatalf("watching rows: %+v", res)
	}
	if res.Rows[0].Note != "观察期 20261101→20261115" {
		t.Fatalf("note passthrough drift: %q", res.Rows[0].Note)
	}
	// 非 watching 行 note 为空串（COALESCE 保证非 null）。
	res, err = app.QueryTasks(path, TasklistQueryFilters{Status: "pending"})
	if err != nil {
		t.Fatalf("pending query: %v", err)
	}
	if len(res.Rows) != 1 || res.Rows[0].Note != "" {
		t.Fatalf("pending note should be empty: %+v", res.Rows)
	}
}

// ── tl2160 第10项：新建任务（tl.py add 通道）────────────────────────

// 破坏即红对偶（任务书验收 3）：add argv 必须是 `add` 子命令 + --domain=/--prio=
// 等号旗标 + 位置参数 title 收尾；正文走 edit --body-file；编号从回执解析。
// 拼装器改成别的子命令/丢旗标/把 title 拼进旗标值 → 本测试必红。
func TestAddTasklistTaskArgvWhitelist(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	calls := installTlPyStub(t)
	// stub 回执模拟 tl.py add stdout（编号解析基准）；body 临时文件内容在
	// stub 执行窗口内抄录（保存返回后临时文件已删，与 save 同款做法）。
	orig := tlpyRun
	t.Cleanup(func() { tlpyRun = orig })
	inner := tlpyRun
	bodySeen := &[]string{}
	tlpyRun = func(python string, argv []string, timeout time.Duration) (string, string, error) {
		if len(argv) > 0 && argv[0] == "add" {
			*calls = append(*calls, argv) // add 分支不走 inner（回执定 制），手动捕获
			return "created: 任务 8 [待做] 新建标题\n  => 提示：用 `tl export` 刷新 xlsx 视图\n", "", nil
		}
		for _, arg := range argv {
			if strings.HasPrefix(arg, "--body-file=") {
				raw, err := os.ReadFile(strings.TrimPrefix(arg, "--body-file="))
				if err != nil {
					return "", "", err
				}
				*bodySeen = append(*bodySeen, string(raw))
			}
		}
		return inner(python, argv, timeout)
	}
	app := &App{}
	res := app.AddTasklistTask(TasklistTaskAddRequest{
		Path: path,
		Title: "  新建标题（含引号\"分号;）  ",
		Body: "# 新任务正文\n- 第一条",
		Priority: "p1", // 小写容错 → 归一大写传递（tl.py _norm_prio 口径子集）
		Domain:   "UI与交互",
	})
	if !res.Ok {
		t.Fatalf("add failed: %+v", res)
	}
	if res.Num != 8 {
		t.Fatalf("assigned num from stdout: %d", res.Num)
	}
	var steps [][]string
	for _, argv := range *calls {
		if len(argv) >= 2 && argv[len(argv)-1] == "--help" {
			continue
		}
		steps = append(steps, argv)
	}
	if len(steps) != 3 {
		t.Fatalf("want add+edit+commit, got %v", *calls)
	}
	add := steps[0]
	if add[0] != "add" {
		t.Fatalf("add subcommand: %v", add)
	}
	if !containsExact(add, "--domain=UI与交互") || !containsExact(add, "--prio=P1") {
		t.Fatalf("add flags: %v", add)
	}
	if add[len(add)-1] != "新建标题（含引号\"分号;）" {
		t.Fatalf("positional title must be last (trimmed): %v", add)
	}
	edit := steps[1]
	if edit[0] != "edit" || edit[1] != "8" {
		t.Fatalf("edit argv head: %v", edit)
	}
	sawBody := false
	for _, arg := range edit[2:] {
		eq := strings.Index(arg, "=")
		if eq <= 0 || !strings.HasPrefix(arg, "--body-file=") {
			t.Fatalf("edit argv carries non-whitelisted element %q (full: %v)", arg, edit)
		}
		sawBody = true
	}
	if !sawBody {
		t.Fatalf("edit argv missing --body-file: %v", edit)
	}
	if len(*bodySeen) != 1 || (*bodySeen)[0] != "# 新任务正文\n- 第一条" {
		t.Fatalf("body temp file content drift: %q", *bodySeen)
	}
	commit := steps[2]
	if commit[0] != "commit" {
		t.Fatalf("commit argv head: %v", commit)
	}
	// 临时文件用后即删。
	for _, arg := range edit[2:] {
		if strings.HasPrefix(arg, "--body-file=") {
			if _, err := os.Stat(strings.TrimPrefix(arg, "--body-file=")); !os.IsNotExist(err) {
				t.Fatalf("body temp file not removed: %v", err)
			}
		}
	}
}

// tl2292：新建任务初始状态三钉面（面板三态 pending/in_progress/blocked）。
// ① 非默认态 → --status=in_progress 进 add argv（旗标值等号形式，安全面③）；
// ② 空态 → 无 --status 旗标（tl.py 落默认 pending，旧调用方 argv 零变化）；
// ③ 终态（done/verified）→ 校验拒绝且零 spawn（白名单=面板三态，
//    non-goals「不开放全部状态枚举入新建」的 Go 侧防线，拆除即红）。
func TestAddTasklistTaskStatus(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	calls := installTlPyStub(t)
	app := &App{}

	res := app.AddTasklistTask(TasklistTaskAddRequest{
		Path: path, Title: "状态件", Domain: "域", Priority: "P1", Status: "in_progress",
	})
	if !res.Ok {
		t.Fatalf("add with status failed: %+v", res)
	}
	var add [][]string
	for _, argv := range *calls {
		if len(argv) > 0 && argv[0] == "add" {
			add = append(add, argv)
		}
	}
	if len(add) != 1 || !containsExact(add[0], "--status=in_progress") {
		t.Fatalf("add argv must carry --status=in_progress, calls=%v", *calls)
	}

	*calls = nil
	res = app.AddTasklistTask(TasklistTaskAddRequest{
		Path: path, Title: "默认态件", Domain: "域", Priority: "P1", Status: "",
	})
	if !res.Ok {
		t.Fatalf("add with empty status failed: %+v", res)
	}
	for _, argv := range *calls {
		if len(argv) > 0 && argv[0] == "add" {
			for _, arg := range argv {
				if strings.HasPrefix(arg, "--status=") {
					t.Fatalf("empty status must not emit --status flag: %v", argv)
				}
			}
		}
	}

	for _, bad := range []string{"done", "verified", "cancelled", "watching", "partial"} {
		*calls = nil
		res := app.AddTasklistTask(TasklistTaskAddRequest{
			Path: path, Title: "终态拒绝件", Domain: "域", Priority: "P1", Status: bad,
		})
		if res.Ok {
			t.Fatalf("status %q must be rejected (终态不入新建)", bad)
		}
		if !strings.Contains(res.Error, "pending/in_progress/blocked") {
			t.Fatalf("rejection message names the allowed set: %q", res.Error)
		}
		if len(*calls) != 0 {
			t.Fatalf("status %q rejected but spawned tl.py (零 spawn 防线失效): %v", bad, *calls)
		}
	}
}

// 破坏即红对偶：必填校验缺失（空 title / 空 domain / 非法 prio）→ 拒绝且
// 业务零 spawn（过滤器拆除即红）。
func TestAddTasklistTaskValidationRejection(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	calls := installTlPyStub(t)
	app := &App{}
	for _, tc := range []struct {
		label string
		req   TasklistTaskAddRequest
		want  string
	}{
		{"empty title", TasklistTaskAddRequest{Path: path, Title: "   ", Domain: "域", Priority: "P1"}, "标题不能为空"},
		{"empty domain", TasklistTaskAddRequest{Path: path, Title: "标题", Domain: "  ", Priority: "P1"}, "领域必填"},
		{"bad prio", TasklistTaskAddRequest{Path: path, Title: "标题", Domain: "域", Priority: "P9"}, "优先级"},
		{"missing prio", TasklistTaskAddRequest{Path: path, Title: "标题", Domain: "域", Priority: ""}, "优先级"},
	} {
		res := app.AddTasklistTask(tc.req)
		if res.Ok {
			t.Fatalf("%s: should reject", tc.label)
		}
		if !strings.Contains(res.Error, tc.want) {
			t.Fatalf("%s: error %q want contains %q", tc.label, res.Error, tc.want)
		}
	}
	for _, argv := range *calls {
		if !(len(argv) >= 2 && argv[len(argv)-1] == "--help") {
			t.Fatalf("validation rejection must not spawn business steps: %v", argv)
		}
	}
}

// 护栏3 对偶（add 形态）：add 步非零退出 → stderr 原文进 Error，无后续步。
func TestAddTasklistTaskAddStepFailure(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	calls := &[][]string{}
	orig := tlpyRun
	t.Cleanup(func() { tlpyRun = orig })
	tlpyRun = func(python string, argv []string, timeout time.Duration) (string, string, error) {
		if len(argv) >= 2 && argv[len(argv)-1] == "--help" {
			return "usage: tl.py", "", nil
		}
		*calls = append(*calls, argv)
		if argv[0] == "add" {
			return "", "错误：任务 8 已存在", errors.New("exit status 1")
		}
		return "ok stdout\n", "", nil
	}
	app := &App{}
	res := app.AddTasklistTask(TasklistTaskAddRequest{
		Path: path, Title: "标题", Body: "有正文也不该写", Domain: "域", Priority: "P2",
	})
	if res.Ok || res.Num != 0 {
		t.Fatalf("add failure must not be Ok: %+v", res)
	}
	if !strings.Contains(res.Error, "任务 8 已存在") {
		t.Fatalf("stderr原文 must surface: %q", res.Error)
	}
	if len(*calls) != 1 {
		t.Fatalf("failed add must not run edit/commit: %v", *calls)
	}
}

// title 以 "-" 开头 → argv 插 "--" 分隔符（argparse 位置参数防误解析；实测
// tl.py 行为钉死：-- 之后全部按位置参数处理）。
func TestAddTasklistTaskTitleLeadingDash(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	calls := installTlPyStub(t)
	orig := tlpyRun
	t.Cleanup(func() { tlpyRun = orig })
	inner := tlpyRun
	tlpyRun = func(python string, argv []string, timeout time.Duration) (string, string, error) {
		if len(argv) > 0 && argv[0] == "add" {
			*calls = append(*calls, argv) // add 分支不走 inner（回执定制），手动捕获
			return "created: 任务 8 [待做] -斜杠开头标题\n", "", nil
		}
		return inner(python, argv, timeout)
	}
	app := &App{}
	res := app.AddTasklistTask(TasklistTaskAddRequest{
		Path: path, Title: "-斜杠开头标题", Domain: "域", Priority: "P3",
	})
	if !res.Ok || res.Num != 8 {
		t.Fatalf("leading-dash add: %+v", res)
	}
	var add []string
	for _, argv := range *calls {
		if len(argv) > 0 && argv[0] == "add" {
			add = argv
		}
	}
	if !containsExact(add, "--") || add[len(add)-1] != "-斜杠开头标题" {
		t.Fatalf("leading-dash title must ride after a -- separator: %v", add)
	}
}

// 回执解析失败的防御面：add 成功但 stdout 无编号 → Ok=true 附注提示补录
// 正文（edit 步没有编号可挂，不 spawn）。
func TestAddTasklistTaskNumParseFailure(t *testing.T) {
	path := seedTasklistDB(t)
	resetTasklistCaches(t)
	tempTlPyScript(t)
	calls := &[][]string{}
	orig := tlpyRun
	t.Cleanup(func() { tlpyRun = orig })
	tlpyRun = func(python string, argv []string, timeout time.Duration) (string, string, error) {
		if len(argv) >= 2 && argv[len(argv)-1] == "--help" {
			return "usage: tl.py", "", nil
		}
		*calls = append(*calls, argv)
		return "意外的回执格式", "", nil
	}
	app := &App{}
	res := app.AddTasklistTask(TasklistTaskAddRequest{
		Path: path, Title: "标题", Body: "正文", Domain: "域", Priority: "P2",
	})
	if !res.Ok || res.Num != 0 {
		t.Fatalf("unparseable receipt stays Ok with Num=0: %+v", res)
	}
	if !strings.Contains(res.Output, "正文未写入") {
		t.Fatalf("warning must surface in output: %q", res.Output)
	}
	for _, argv := range *calls {
		if argv[0] == "edit" {
			t.Fatalf("edit must not spawn without a parsed num: %v", calls)
		}
	}
}
