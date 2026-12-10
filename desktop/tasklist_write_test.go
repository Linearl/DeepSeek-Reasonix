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
