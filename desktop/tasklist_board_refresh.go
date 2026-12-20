package main

// tl2363 —— 看板兜底刷新通道：面板「浏览器打开」打开前先保证看板新鲜。
// 安全面同 tasklist_write.go 顶部说明（不经 shell、argv 全字面量、env 仅服务端算出的 TL_DIR）。
// 纯优化层：刷新失败绝不拦截打开——看板还在就照样开并把原因带回前端。

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// tlpyBoardExportArgv assembles the board export: boardOnly=true 走
// `export --no-xlsx`（只重绘 html，大库 0.07s vs 全量 5.6~7.2s），false 是
// tl.py 旧版不认 --no-xlsx 时的全量退路（每个元素都是字面量/脚本路径）.
func tlpyBoardExportArgv(script string, boardOnly bool) []string {
	if boardOnly {
		return []string{script, "export", "--no-xlsx"}
	}
	return []string{script, "export"}
}

// tasklistBoardRefreshMu serializes board exports（连点两次只跑一个导出——
// TryLock 拿不到=已有刷新在飞，第二击直接用现有板打开，不排队）.
var tasklistBoardRefreshMu sync.Mutex

// tlpyBoardRefreshOutcome is one refresh attempt's verdict（返回结构
// refreshed/refreshMs/refreshError 三字段的数据源）.
type tlpyBoardRefreshOutcome struct {
	refreshed bool
	elapsedMs int64
	err       string
}

// boardExportUnrecognized reports the tl.py-too-old shape: argparse rejects an
// unknown flag with exit code 2 and "unrecognized" on stderr.
func boardExportUnrecognized(err error, stderr string) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	return exitErr.ExitCode() == 2 && strings.Contains(stderr, "unrecognized")
}

// boardExportFailure maps a failed export to a user-facing reason（stderr 原文
// 优先，兜底错误串）.
func boardExportFailure(stderr string, err error) string {
	reason := strings.TrimSpace(stderr)
	if reason == "" {
		reason = err.Error()
	}
	return fmt.Sprintf("tl.py export 执行失败：%s", reason)
}

// refreshTasklistBoard runs tl.py export via the subprocess channel: 先
// --no-xlsx，旧版 tl.py 不认该旗标（exit2+unrecognized）时退回全量 export.
// 收货裁决（主会话）：子进程注入 env TL_DIR=库所在目录（tlpyRunEnv，服务端
// 注入非外部输入）——tl.py 的 HTML_PATH 锚定 TL_DIR，从此 --db 换库场景产物
// 也落在面板打开的库同目录，与 OpenTasklistBoard 的 board 路径预期一致.
// 成功=refreshed+耗时；失败=err 带用户可读原因（调用方决定是否拦截打开）.
func refreshTasklistBoard(resolved string) tlpyBoardRefreshOutcome {
	out := tlpyBoardRefreshOutcome{}
	script := tlPyScriptPath()
	if script == "" {
		out.err = "无法确定 tl.py 路径（APPDATA 未设置）"
		return out
	}
	if _, err := os.Stat(script); err != nil {
		out.err = fmt.Sprintf("tl.py 不存在：%s（可用环境变量 REASONIX_TL_PY 指定）", script)
		return out
	}
	python, reason := discoverTlPyPython(script, false)
	if python == "" {
		out.err = reason
		return out
	}
	boardEnv := []string{"TL_DIR=" + filepath.Dir(resolved)}
	start := time.Now()
	_, stderr, err := tlpyRunEnv(python, tlpyBoardExportArgv(script, true), boardEnv, tlpyBoardExportTimeout)
	if err != nil {
		if !boardExportUnrecognized(err, stderr) {
			out.err = boardExportFailure(stderr, err)
			return out
		}
		_, stderr, err = tlpyRunEnv(python, tlpyBoardExportArgv(script, false), boardEnv, tlpyBoardExportTimeout)
		if err != nil {
			out.err = boardExportFailure(stderr, err)
			return out
		}
	}
	out.refreshed = true
	out.elapsedMs = time.Since(start).Milliseconds()
	return out
}
