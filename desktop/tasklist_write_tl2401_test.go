package main

// tl2401 tests —— 写通道调用形态统一（tl2363 裁决遗留缺口随本件修）：①完整
// argv 脚本路径先行（此前 `python edit …` 必失败）②env TL_DIR=库目录（自定义
// 路径写落自定义库）；形态枚举×桩级钉面 + 真子进程端到端全链，摘注入必红。

import (
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"reasonix/internal/tasklist"
)

// TestTl2401SaveAndAddCarryTlDirEnv 表驱动枚举写通道调用方实参形态：
// save/add × 显式自定义路径 / 空串回落默认；每形态断言业务步骤 env 的
// TL_DIR 锚到该形态解析后的库目录。路径缺失形态单独断言拒绝且零 spawn
// （env 构造不得改变缺失路径的既有拒绝行为）.
func TestTl2401SaveAndAddCarryTlDirEnv(t *testing.T) {
	customPath := seedTasklistDB(t) // 临时目录库 = 显式自定义路径形态
	resetTasklistCaches(t)
	tempTlPyScript(t)
	scriptPath := os.Getenv("REASONIX_TL_PY")
	app := &App{}

	defaultDir := filepath.Dir(resolveTasklistDBPath(""))
	customDir := filepath.Dir(customPath)

	// 默认路径形态准备：测试进程的 AppData 被 TestMain 重定向到临时目录，
	// 内置默认库不存在——在（临时的）默认位置建库（不触真实 %APPDATA%）；
	// save(default) 预置任务 4 行（护栏2 详情读取依赖）。
	defaultPath := resolveTasklistDBPath("")
	if _, err := tasklist.Create(defaultPath); err != nil {
		t.Fatalf("create default-path fixture db: %v", err)
	}
	func() {
		db, err := sql.Open("sqlite", defaultPath)
		if err != nil {
			t.Fatalf("open default fixture db: %v", err)
		}
		defer db.Close()
		if _, err := db.Exec(`INSERT INTO tasks (num, title, status, domain, prio_mark) VALUES (4, '默认路径件', 'pending', '记忆', 'P1')`); err != nil {
			t.Fatalf("seed default fixture row: %v", err)
		}
	}()

	// ── save：自定义路径形态 ──────────────────────────────────────────
	func() {
		calls := installTlPyWriteStub(t)
		detail, err := app.GetTasklistTaskDetail(customPath, 4)
		if err != nil {
			t.Fatalf("detail(custom): %v", err)
		}
		res := app.SaveTasklistTask(TasklistTaskSaveRequest{
			Path: customPath, Num: 4, BaseHash: detail.Hash,
			Title: "tl2401自定义路径改标题", Body: detail.Body, Status: detail.Status,
			Priority: detail.Priority, Domain: detail.Domain,
		})
		if !res.Ok {
			t.Fatalf("save(custom) failed: %+v", res)
		}
		steps := writeSteps(calls)
		if len(steps) < 1 {
			t.Fatalf("save(custom) spawned nothing: %v", *calls)
		}
		for _, step := range steps {
			assertTlDirEnv(t, "save(custom)", step, customDir, customPath, scriptPath)
		}
	}()

	// ── save：空串回落默认形态（回归：默认库目录锚定，行为零变化）──────
	func() {
		calls := installTlPyWriteStub(t)
		detail, err := app.GetTasklistTaskDetail(defaultPath, 4)
		if err != nil {
			t.Fatalf("detail(default): %v", err)
		}
		res := app.SaveTasklistTask(TasklistTaskSaveRequest{
			Path: "", Num: 4, BaseHash: detail.Hash,
			Title: "tl2401默认路径改标题", Body: detail.Body, Status: detail.Status,
			Priority: detail.Priority, Domain: detail.Domain,
		})
		if !res.Ok {
			t.Fatalf("save(default) failed: %+v", res)
		}
		steps := writeSteps(calls)
		if len(steps) < 1 {
			t.Fatalf("save(default) spawned nothing: %v", *calls)
		}
		for _, step := range steps {
			assertTlDirEnv(t, "save(default)", step, defaultDir, resolveTasklistDBPath(""), scriptPath)
		}
	}()

	// ── add：自定义路径形态（新建任务写落自定义库目录）────────────────
	func() {
		calls := installTlPyWriteStub(t)
		res := app.AddTasklistTask(TasklistTaskAddRequest{
			Path: customPath, Title: "tl2401自定义路径新建", Domain: "UI与交互", Priority: "P2",
		})
		if !res.Ok {
			t.Fatalf("add(custom) failed: %+v", res)
		}
		steps := writeSteps(calls)
		if len(steps) < 1 {
			t.Fatalf("add(custom) spawned nothing: %v", *calls)
		}
		for _, step := range steps {
			assertTlDirEnv(t, "add(custom)", step, customDir, customPath, scriptPath)
		}
	}()

	// ── add：空串回落默认形态 ────────────────────────────────────────
	func() {
		calls := installTlPyWriteStub(t)
		res := app.AddTasklistTask(TasklistTaskAddRequest{
			Path: "", Title: "tl2401默认路径新建", Domain: "UI与交互", Priority: "P2",
		})
		if !res.Ok {
			t.Fatalf("add(default) failed: %+v", res)
		}
		steps := writeSteps(calls)
		if len(steps) < 1 {
			t.Fatalf("add(default) spawned nothing: %v", *calls)
		}
		for _, step := range steps {
			assertTlDirEnv(t, "add(default)", step, defaultDir, resolveTasklistDBPath(""), scriptPath)
		}
	}()

	// ── 路径缺失形态：save/add 均拒绝且零 spawn（stat 门在 env 之前）────
	func() {
		calls := installTlPyWriteStub(t)
		missing := filepath.Join(t.TempDir(), "missing", "tasklist.db")
		if res := app.SaveTasklistTask(TasklistTaskSaveRequest{Path: missing, Num: 4}); res.Ok || res.Error == "" {
			t.Fatalf("save(missing) must be rejected: %+v", res)
		}
		if res := app.AddTasklistTask(TasklistTaskAddRequest{Path: missing, Title: "标题", Domain: "域", Priority: "P1"}); res.Ok || res.Error == "" {
			t.Fatalf("add(missing) must be rejected: %+v", res)
		}
		if got := writeSteps(calls); len(got) != 0 {
			t.Fatalf("missing path must spawn nothing, got %v", got)
		}
	}()
}

// TestTl2401WriteChannelEndToEnd is the验收1 全链钉面（真 python + 真 tl.py +
// 临时自定义库）：新建任务写落自定义库（库内行 + changelog.tsv 都在自定义
// 目录）→ 编辑保存字段真实变化。tl.py 用仓内技能捆绑副本（REASONIX_TL_PY
// 优先级注入——TestMain 把 AppData 重定向到临时目录，安装位在测试进程内
// 不可达；副本与安装位同源，TL_DB/TL_DIR 机制一致）。默认位置库零写入不触
// 真库——写落自定义库由「自定义库内出现该行」钉住（若通道写偏，本库无行必
// 红），默认路径形态由 TestTl2401SaveAndAddCarryTlDirEnv 桩级断言钉住。
// 环境前提（python）不满足时 Fatal——写通道在本件口径下依赖该环境（面板
// probe 同前提），禁静默 skip.
func TestTl2401WriteChannelEndToEnd(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("..", "internal", "skill", "builtincontent", "ll-tasklist-management", "tl.py"))
	if err != nil {
		t.Fatalf("resolve bundled tl.py: %v", err)
	}
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("端到端环境前提缺失：仓内技能捆绑 tl.py 不存在：%v", err)
	}
	// python 发现缓存用后重置（跨用例污染防线，tempTlPyScript 同款）；
	// REASONIX_TL_PY 指向仓内副本（tlPyScriptPath 的 env 优先级）。
	t.Cleanup(func() {
		tlpyMu.Lock()
		tlpyPythonCache = ""
		tlpyMu.Unlock()
	})
	t.Setenv("REASONIX_TL_PY", script)
	// python 发现走真探测（discoverTlPyPython 内部 probe `python tl.py --help`）。
	python, reason := discoverTlPyPython(script, false)
	if python == "" {
		t.Fatalf("端到端环境前提缺失：%s", reason)
	}

	// 自定义库：临时子目录 + tasklist.Create 建空库（面板「创建任务库」同通道）。
	customDir := filepath.Join(t.TempDir(), "custom", "project")
	db, err := tasklist.Create(filepath.Join(customDir, "tasklist.db"))
	if err != nil {
		t.Fatalf("create fixture custom db: %v", err)
	}
	resetTasklistCaches(t)
	t.Cleanup(func() { clearTasklistCaches() })

	app := &App{}
	// ① 新建任务：写落自定义库，编号由 tl.py 分配。
	addRes := app.AddTasklistTask(TasklistTaskAddRequest{
		Path: db, Title: "tl2401端到端新建件", Domain: "UI与交互", Priority: "P2",
	})
	if !addRes.Ok || addRes.Num <= 0 {
		t.Fatalf("e2e add failed: %+v", addRes)
	}
	// 自定义库内出现该行（写落自定义库的硬证据）。
	rowDb, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatalf("open custom db: %v", err)
	}
	defer rowDb.Close()
	var title, domain, prio string
	if err := rowDb.QueryRow(`SELECT title, domain, COALESCE(prio_mark,'') FROM tasks WHERE num = ?`, addRes.Num).
		Scan(&title, &domain, &prio); err != nil {
		t.Fatalf("自定义库内查不到新建行（写通道未落自定义库）: %v", err)
	}
	if title != "tl2401端到端新建件" || domain != "UI与交互" || prio != "P2" {
		t.Fatalf("e2e add row fields: title=%q domain=%q prio=%q", title, domain, prio)
	}
	// changelog.tsv 留痕在自定义目录，且含本任务编号行（第 2 列=num）。
	clRaw, err := os.ReadFile(filepath.Join(customDir, "changelog.tsv"))
	if err != nil {
		t.Fatalf("自定义目录无 changelog.tsv（tl.py 留痕未落自定义库）: %v", err)
	}
	wantNum := strconv.Itoa(addRes.Num)
	hasRow := false
	for _, line := range strings.Split(string(clRaw), "\n") {
		parts := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(parts) >= 3 && parts[1] == wantNum {
			hasRow = true
			break
		}
	}
	if !hasRow {
		t.Fatalf("changelog 缺任务 %s 留痕行: %q", wantNum, truncateTimelineField(string(clRaw), 400))
	}
	// ② 编辑保存：护栏2 哈希 → 改标题 → 字段真实变化。
	detail, err := app.GetTasklistTaskDetail(db, addRes.Num)
	if err != nil {
		t.Fatalf("e2e detail: %v", err)
	}
	saveRes := app.SaveTasklistTask(TasklistTaskSaveRequest{
		Path: db, Num: addRes.Num, BaseHash: detail.Hash,
		Title: "tl2401端到端改后标题", Body: detail.Body, Status: detail.Status,
		Priority: detail.Priority, Domain: detail.Domain,
	})
	if !saveRes.Ok {
		t.Fatalf("e2e save failed: %+v", saveRes)
	}
	var savedTitle string
	if err := rowDb.QueryRow(`SELECT title FROM tasks WHERE num = ?`, addRes.Num).Scan(&savedTitle); err != nil {
		t.Fatalf("e2e re-read: %v", err)
	}
	if savedTitle != "tl2401端到端改后标题" {
		t.Fatalf("e2e save did not persist: title=%q", savedTitle)
	}
	// ③ 全库行数仍为 1（写全程未跑偏到别处再写回来）。
	var n int
	if err := rowDb.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&n); err != nil {
		t.Fatalf("e2e count: %v", err)
	}
	if n != 1 {
		t.Fatalf("e2e custom db must hold exactly 1 task, got %d", n)
	}
}
