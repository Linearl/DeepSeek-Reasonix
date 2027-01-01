package main

// tl1775/tl2363 tests ——「浏览器打开」看板兜底刷新。钉面：新鲜零导出/过期走
// --no-xlsx+argv 带脚本路径+env TL_DIR=库目录（收货裁决）/旧版退全量/无 Python
// 仍开/缺失先导出/缺失+失败报错/WAL 判定/连点单导出。未覆盖：板缺失+并发第二击瞬态。

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// stubTasklistBoardOpener replaces the openTasklistBoardFile injection seam
// for the duration of one test（绝不真开浏览器）.
func stubTasklistBoardOpener(t *testing.T, fn func(string) error) {
	t.Helper()
	prev := openTasklistBoardFile
	openTasklistBoardFile = fn
	t.Cleanup(func() { openTasklistBoardFile = prev })
}

// exitCodeErr produces a real *exec.ExitError carrying the given exit code
// （boardExportUnrecognized 用 errors.As 识别 *exec.ExitError——桩需要真形态
// 才能走旧版退路分支；cmd /c exit N 在 Windows 测试宿主上恒可用）.
func exitCodeErr(code int) error {
	return exec.Command("cmd", "/c", "exit", strconv.Itoa(code)).Run()
}

// boardExportStub is the tlpyRunEnv capture stub scoped to board tests: --help
// 探测放行（tlpyRun 转发 tlpyRunEnv，替换一个 seam 即拦住 probe+export 两路），
// export 调用记录 argv+extraEnv 并交给 onExport——三元组直接透传（失败形态由
// 用例自选：旧版=exit2+unrecognized+ExitError；普通失败=非零退出+stderr）.
type boardExportCall struct {
	argv []string
	env  []string
}

func installBoardExportStub(t *testing.T, onExport func(argv []string) (string, string, error)) *[]boardExportCall {
	t.Helper()
	tempTlPyScript(t) // REASONIX_TL_PY fixture + python 发现缓存清理
	calls := &[]boardExportCall{}
	orig := tlpyRunEnv
	t.Cleanup(func() { tlpyRunEnv = orig })
	tlpyRunEnv = func(python string, argv []string, extraEnv []string, timeout time.Duration) (string, string, error) {
		if len(argv) >= 2 && argv[len(argv)-1] == "--help" {
			return "usage: tl", "", nil
		}
		*calls = append(*calls, boardExportCall{argv: argv, env: extraEnv})
		if onExport != nil {
			return onExport(argv)
		}
		return "[html] board ok\n", "", nil
	}
	return calls
}

// exportCalls filters recorded calls down to the export 子命令（剔除 --help 探测）.
func exportCalls(calls *[]boardExportCall) []boardExportCall {
	var out []boardExportCall
	for _, c := range *calls {
		if len(c.argv) >= 2 && c.argv[len(c.argv)-1] == "--help" {
			continue
		}
		out = append(out, c)
	}
	return out
}

// writeBoardAt touches the board file with the given content and mtime
// （夹具构造失败必须 t.Fatal——禁静默 skip）.
func writeBoardAt(t *testing.T, board, content string, at time.Time) {
	t.Helper()
	if err := os.WriteFile(board, []byte(content), 0o644); err != nil {
		t.Fatalf("write board fixture: %v", err)
	}
	if err := os.Chtimes(board, at, at); err != nil {
		t.Fatalf("chtimes board fixture: %v", err)
	}
}

func TestOpenTasklistBoardOpensFreshExport(t *testing.T) {
	dbPath := seedTasklistDB(t)
	board := filepath.Join(filepath.Dir(dbPath), tasklistBoardFileName)
	writeBoardAt(t, board, "<!DOCTYPE html><html><body>board</body></html>", time.Now())
	calls := installBoardExportStub(t, nil)
	var got string
	stubTasklistBoardOpener(t, func(p string) error { got = p; return nil })
	res := (&App{}).OpenTasklistBoard(dbPath)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	if !res.Opened {
		t.Fatal("Opened must be true after a successful hand-off")
	}
	if res.Stale {
		t.Fatal("fresh export (board mtime >= db mtime) must not be stale")
	}
	if res.Refreshed {
		t.Fatal("fresh board must not trigger a refresh")
	}
	if res.RefreshError != "" {
		t.Fatalf("no refresh attempted, so RefreshError must be empty, got %q", res.RefreshError)
	}
	if len(exportCalls(calls)) != 0 {
		t.Fatalf("fresh board must not spawn export, got %v", exportCalls(calls))
	}
	if res.Path != board || got != board {
		t.Fatalf("board path/opener = %q/%q, want %q", res.Path, got, board)
	}
}

func TestOpenTasklistBoardStaleTriggersBoardOnlyExport(t *testing.T) {
	dbPath := seedTasklistDB(t)
	board := filepath.Join(filepath.Dir(dbPath), tasklistBoardFileName)
	// 看板 mtime 拨早 1h（db 刚写 = now）：html 早于 db → 过期 → 触发刷新。
	writeBoardAt(t, board, "<html>stale</html>", time.Now().Add(-time.Hour))
	// 桩模拟 tl.py 真实行为：export 跑完写出新板（mtime=now）→ 刷新后新鲜。
	calls := installBoardExportStub(t, func(argv []string) (string, string, error) {
		if err := os.WriteFile(board, []byte("<html>fresh</html>"), 0o644); err != nil {
			return "", "", err
		}
		return "[html] board ok\n", "", nil
	})
	var got string
	stubTasklistBoardOpener(t, func(p string) error { got = p; return nil })
	res := (&App{}).OpenTasklistBoard(dbPath)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	steps := exportCalls(calls)
	if len(steps) != 1 {
		t.Fatalf("want exactly one export call, got %v", steps)
	}
	if len(steps[0].argv) != 3 || steps[0].argv[1] != "export" || steps[0].argv[2] != "--no-xlsx" {
		t.Fatalf("refresh must use `export --no-xlsx` argv, got %v", steps[0].argv)
	}
	if steps[0].argv[0] == "" || steps[0].argv[0] != os.Getenv("REASONIX_TL_PY") {
		t.Fatalf("export argv must carry the script path first, got %v", steps[0].argv)
	}
	if !res.Opened || got != board {
		t.Fatalf("refreshed board must open (opened=%v got=%q)", res.Opened, got)
	}
	if !res.Refreshed || res.RefreshMs < 0 {
		t.Fatalf("Refreshed=true with elapsed expected, got %+v", res)
	}
	if res.Stale {
		t.Fatal("board refreshed in-process must not be stale")
	}
	if res.RefreshError != "" {
		t.Fatalf("successful refresh must not carry RefreshError, got %q", res.RefreshError)
	}
}

func TestOpenTasklistBoardLegacyTlPyFallsBackToFullExport(t *testing.T) {
	dbPath := seedTasklistDB(t)
	board := filepath.Join(filepath.Dir(dbPath), tasklistBoardFileName)
	writeBoardAt(t, board, "<html>stale</html>", time.Now().Add(-time.Hour))
	// 桩模拟旧版 tl.py：--no-xlsx 不认（exit2+unrecognized）→ 全量 export 成功。
	calls := installBoardExportStub(t, func(argv []string) (string, string, error) {
		for _, arg := range argv {
			if arg == "--no-xlsx" {
				return "", "usage: tl export [--out] [--html]\ntl export: error: unrecognized arguments: --no-xlsx", exitCodeErr(2)
			}
		}
		if err := os.WriteFile(board, []byte("<html>full-export</html>"), 0o644); err != nil {
			return "", "", err
		}
		return "[html] board ok\n", "", nil
	})
	stubTasklistBoardOpener(t, func(p string) error { return nil })
	res := (&App{}).OpenTasklistBoard(dbPath)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	steps := exportCalls(calls)
	if len(steps) != 2 {
		t.Fatalf("want board-only + full-export fallback, got %v", steps)
	}
	if steps[0].argv[2] != "--no-xlsx" {
		t.Fatalf("first attempt must be --no-xlsx, got %v", steps[0].argv)
	}
	if len(steps[1].argv) != 2 || steps[1].argv[1] != "export" {
		t.Fatalf("fallback must be bare `export`, got %v", steps[1].argv)
	}
	if !res.Opened || !res.Refreshed || res.RefreshError != "" {
		t.Fatalf("fallback refresh must succeed and open, got %+v", res)
	}
}

func TestOpenTasklistBoardMissingPythonStillOpens(t *testing.T) {
	dbPath := seedTasklistDB(t)
	board := filepath.Join(filepath.Dir(dbPath), tasklistBoardFileName)
	writeBoardAt(t, board, "<html>stale</html>", time.Now().Add(-time.Hour))
	// 无 Python：exeLookPath 恒败 → discoverTlPyPython 失败 → 刷新失败，但板在。
	prevLook := exeLookPath
	t.Cleanup(func() { exeLookPath = prevLook })
	exeLookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	calls := installBoardExportStub(t, nil)
	var got string
	stubTasklistBoardOpener(t, func(p string) error { got = p; return nil })
	res := (&App{}).OpenTasklistBoard(dbPath)
	if res.Error != "" {
		t.Fatalf("existing board must still open on refresh failure, got %q", res.Error)
	}
	if !res.Opened || got != board {
		t.Fatalf("stale board must open even without python (opened=%v got=%q)", res.Opened, got)
	}
	if res.Refreshed || res.RefreshError == "" {
		t.Fatalf("failed refresh must set RefreshError without Refreshed, got %+v", res)
	}
	if !res.Stale {
		t.Fatal("board remains stale when the refresh failed")
	}
	if len(exportCalls(calls)) != 0 {
		t.Fatal("python discovery failure must not spawn any export")
	}
}

func TestOpenTasklistBoardMissingDB(t *testing.T) {
	calls := installBoardExportStub(t, nil)
	stubbed := false
	stubTasklistBoardOpener(t, func(p string) error { stubbed = true; return nil })
	res := (&App{}).OpenTasklistBoard(filepath.Join(t.TempDir(), "nope.db"))
	if res.Error == "" || !strings.Contains(res.Error, "任务数据库不存在") {
		t.Fatalf("missing db must surface the friendly error, got %q", res.Error)
	}
	if res.Opened || stubbed {
		t.Fatal("must not open anything when the db is missing")
	}
	if len(exportCalls(calls)) != 0 {
		t.Fatal("missing db must not spawn any export")
	}
}

func TestOpenTasklistBoardMissingBoardExportsThenOpens(t *testing.T) {
	dbPath := seedTasklistDB(t)
	board := filepath.Join(filepath.Dir(dbPath), tasklistBoardFileName)
	// 板缺失：兜底导出（桩写板）→ 打开。
	calls := installBoardExportStub(t, func(argv []string) (string, string, error) {
		if err := os.WriteFile(board, []byte("<html>fresh</html>"), 0o644); err != nil {
			return "", "", err
		}
		return "[html] board ok\n", "", nil
	})
	var got string
	stubTasklistBoardOpener(t, func(p string) error { got = p; return nil })
	res := (&App{}).OpenTasklistBoard(dbPath)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	steps := exportCalls(calls)
	if len(steps) != 1 || steps[0].argv[2] != "--no-xlsx" {
		t.Fatalf("missing board must trigger board-only export, got %v", steps)
	}
	if !res.Opened || !res.Refreshed || got != board {
		t.Fatalf("exported board must open, got %+v got=%q", res, got)
	}
}

func TestOpenTasklistBoardMissingBoardAndRefreshFails(t *testing.T) {
	dbPath := seedTasklistDB(t)
	// 板缺失 + 刷新失败（export 非零退出、非 unrecognized 形态）：报错且不打开。
	calls := installBoardExportStub(t, func(argv []string) (string, string, error) {
		return "", "错误：数据库无法打开", exitCodeErr(1)
	})
	stubTasklistBoardOpener(t, func(p string) error { return nil })
	res := (&App{}).OpenTasklistBoard(dbPath)
	if res.Error == "" {
		t.Fatal("missing board + failed refresh must surface an error")
	}
	if !strings.Contains(res.Error, "看板不存在且自动导出失败") || !strings.Contains(res.Error, "tl.py export 执行失败") {
		t.Fatalf("error must carry both the verdict and the cause, got %q", res.Error)
	}
	if res.Opened || res.Refreshed {
		t.Fatalf("nothing opened and nothing refreshed, got %+v", res)
	}
	if len(exportCalls(calls)) != 1 {
		t.Fatalf("exactly one export attempt expected, got %v", exportCalls(calls))
	}
}

func TestOpenTasklistBoardStaleJudgedViaWal(t *testing.T) {
	dbPath := seedTasklistDB(t)
	board := filepath.Join(filepath.Dir(dbPath), tasklistBoardFileName)
	// WAL 场景夹具：开 WAL 写一笔（wal 落盘、主库 mtime 不动）；主库拨 2h 前、
	// 看板拨 1h 前（主库<板<wal）——旧判定判新鲜、新判定判过期。断言刷新被
	// 触发 = 判定用了 wal。
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open wal fixture db: %v", err)
	}
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		t.Fatalf("enable wal: %v", err)
	}
	if _, err := db.Exec("INSERT INTO tasks (num,title,status,domain) VALUES (99,'wal 件','pending','x')"); err != nil {
		t.Fatalf("wal insert: %v", err)
	}
	walPath := dbPath + "-wal"
	if _, err := os.Stat(walPath); err != nil {
		t.Fatalf("wal file fixture missing after WAL write: %v", err)
	}
	// 连接保持打开（defer 在断言后 close）防止 checkpoint 收走 wal。
	defer db.Close()

	dbOld := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(dbPath, dbOld, dbOld); err != nil {
		t.Fatalf("chtimes db fixture: %v", err)
	}
	writeBoardAt(t, board, "<html>newer-than-main-db</html>", time.Now().Add(-time.Hour))
	// 佐证夹具形态：主库 mtime < 看板 mtime < wal mtime（真实写入时刻）。
	dbMt := func() time.Time { fi, _ := os.Stat(dbPath); return fi.ModTime() }
	boardMt := func() time.Time { fi, _ := os.Stat(board); return fi.ModTime() }
	walMt := func() time.Time { fi, _ := os.Stat(walPath); return fi.ModTime() }
	if !(dbMt().Before(boardMt()) && boardMt().Before(walMt())) {
		t.Fatalf("fixture ordering broken: db=%v board=%v wal=%v", dbMt(), boardMt(), walMt())
	}
	if tasklistDataModTime(dbPath).Before(boardMt()) {
		t.Fatal("tasklistDataModTime must prefer the wal mtime over the main db mtime")
	}
	calls := installBoardExportStub(t, func(argv []string) (string, string, error) {
		if err := os.WriteFile(board, []byte("<html>refreshed</html>"), 0o644); err != nil {
			return "", "", err
		}
		return "[html] board ok\n", "", nil
	})
	stubTasklistBoardOpener(t, func(p string) error { return nil })
	res := (&App{}).OpenTasklistBoard(dbPath)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	if len(exportCalls(calls)) != 1 {
		t.Fatalf("wal-newer-than-board must be judged stale and refresh, got %v", exportCalls(calls))
	}
	if !res.Refreshed || !res.Opened {
		t.Fatalf("refresh+open expected, got %+v", res)
	}
}

func TestOpenTasklistBoardExportCarriesTlDirEnv(t *testing.T) {
	// 收货裁决钉面：自定义库路径（临时子目录作 resolved）下，export 子进程必须
	// 带 env TL_DIR=该库所在目录——tl.py 的 HTML_PATH 锚 TL_DIR，产物因此落在
	// 面板打开的库同目录（而非 tl.py 默认向上解析位置）。
	customDir := filepath.Join(t.TempDir(), "custom", "project")
	if err := os.MkdirAll(customDir, 0o755); err != nil {
		t.Fatalf("mkdir custom dir fixture: %v", err)
	}
	dbPath := filepath.Join(customDir, "tasklist.db")
	if err := os.WriteFile(dbPath, []byte("fixture"), 0o644); err != nil {
		t.Fatalf("write fixture db: %v", err)
	}
	board := filepath.Join(customDir, tasklistBoardFileName)
	calls := installBoardExportStub(t, func(argv []string) (string, string, error) {
		if err := os.WriteFile(board, []byte("<html>fresh</html>"), 0o644); err != nil {
			return "", "", err
		}
		return "[html] board ok\n", "", nil
	})
	var got string
	stubTasklistBoardOpener(t, func(p string) error { got = p; return nil })
	res := (&App{}).OpenTasklistBoard(dbPath)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	steps := exportCalls(calls)
	if len(steps) != 1 || steps[0].argv[2] != "--no-xlsx" {
		t.Fatalf("missing board must trigger board-only export, got %v", steps)
	}
	if len(steps[0].env) != 1 || steps[0].env[0] != "TL_DIR="+customDir {
		t.Fatalf("export must carry TL_DIR=<db dir>, got env=%v", steps[0].env)
	}
	if !res.Opened || !res.Refreshed || got != board {
		t.Fatalf("exported board must open, got %+v got=%q", res, got)
	}
}

func TestOpenTasklistBoardConcurrentClicksSingleExport(t *testing.T) {
	dbPath := seedTasklistDB(t)
	board := filepath.Join(filepath.Dir(dbPath), tasklistBoardFileName)
	writeBoardAt(t, board, "<html>stale</html>", time.Now().Add(-time.Hour))
	// 桩在首次 export 时阻塞，让第二击在第一击仍持锁时进入。
	block := make(chan struct{})
	release := make(chan struct{})
	calls := installBoardExportStub(t, func(argv []string) (string, string, error) {
		if len(argv) >= 3 && argv[2] == "--no-xlsx" {
			block <- struct{}{} // 通知主测：第一击已进桩
			<-release           // 等第二击完成再放行
		}
		if err := os.WriteFile(board, []byte("<html>fresh</html>"), 0o644); err != nil {
			return "", "", err
		}
		return "[html] board ok\n", "", nil
	})
	stubTasklistBoardOpener(t, func(p string) error { return nil })

	var g1, g2 TasklistBoardOpenResult
	done := make(chan struct{}, 2)
	go func() { g1 = (&App{}).OpenTasklistBoard(dbPath); done <- struct{}{} }()
	<-block // 第一击已在桩内持锁
	go func() { g2 = (&App{}).OpenTasklistBoard(dbPath); done <- struct{}{} }()

	// 轮询等第二击返回（TryLock 立即失败，很快）；超时 5s 防挂死。
	deadline := time.Now().Add(5 * time.Second)
	for len(done) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	close(release)
	<-done
	<-done

	if len(exportCalls(calls)) != 1 {
		t.Fatalf("concurrent clicks must run exactly one export, got %v", exportCalls(calls))
	}
	if !g1.Opened || !g2.Opened {
		t.Fatalf("both clicks must open the board, got %+v / %+v", g1, g2)
	}
	if !g1.Refreshed {
		t.Fatalf("first click (lock holder) must refresh, got %+v", g1)
	}
	if g2.Refreshed {
		t.Fatalf("second click must merge into the in-flight refresh, got %+v", g2)
	}
}
