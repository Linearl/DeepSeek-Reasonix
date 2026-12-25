package main

// tl2159 批1 —— 任务面板写通道：面板编辑保存 → tl.py 子进程（20261210 拍板
// 架构 A2'）。写语义（8 态、prio_mark 归一、done_at 重写、changelog）由
// ll-tasklist-management 技能捆绑的 tl.py 单点承载——本文件不写库、不重复
// 实现 Go 写逻辑，只负责安全地拼装 argv 并运行子进程。
//
// 只读红线分工（tl2152 摘要同族——展示面与写通道文件级分离）：读仍全走
// tasklist_panel.go（mode=ro）；本文件对 sqlite 零访问，唯一的落库通道是
// tl.py 子进程（db=权威源，changelog+backup 随行）。
//
// ── 安全面（任务书硬约束：写通道只能改任务字段，禁任意命令注入）────
//
// ① 子进程永远不经 shell：proc.Command（exec.Command + Windows 隐藏窗口），
//    name/args 是独立 argv 元素，Go 负责转义引号——值里任何引号/分号/管道
//    符号都只是数据，不可能拼接出新命令。
// ② 子命令白名单："edit" / "set" / "commit" / "add" / "export" 五个字面量分支（tl.py argparse 定义；export 形态见 tasklist_board_refresh.go）。tl2401 起业务 argv 以脚本路径先行（此前 argv[0] 是子命令、子进程实为 `python edit …` 必失败），并经 tlpyRunEnv 注 env TL_DIR=面板当前库目录（tasklistWriteEnv 单点构造）——写落面板打开的库而非 tl.py 默认解析位置。
// ③ 旗标白名单 + 等号值形式：可变值一律以 --flag=<value> 单 argv 元素传递
//    （argparse 把等号后的内容恒当旗标值解析，值以 "-" 开头也无法伪装成
//    旗标）；flag 名本身是编译期字面量，不接受任何外部字符串拼旗标。
// ④ 枚举校验先于 spawn：status 必须 ∈ 8 态字面量表、priority 必须
//    ^[Pp][0-3]$（tl.py _norm_prio 合法口径的子集，规范化后传递）、num 必须
//    正整数——不合法直接拒绝并报错，绝不带病起子进程。
// ⑤ body 走临时文件（tl.py edit --body-file 官方推荐通道）：规避 Windows
//    argv 长度上限与转义歧义，临时文件用完即删。
// ⑥ LookPath 只找 python/python3/py；脚本只取 REASONIX_TL_PY 或用户技能安装位，前端不可控。
//
// ── 三护栏（任务书验收 7）───────────────────────────────────────────
// 护栏1 ProbeTasklistWrite 在面板加载时探测 python+tl.py，不可用时置灰编辑按钮。
// 护栏2 防双写者覆盖：弹窗打开时前端拿到字段内容哈希（detail.Hash），保存
//   请求带回 BaseHash；保存前重读比对，不一致拒绝写并提示「已被外部修改」
//   （tl2153 body 覆盖事故同形态前车之鉴）。
// 护栏3 失败不丢稿：tl.py 非零退出时把 stderr 原文放进结果返回，前端展示
//   并保留编辑器内容可重试。

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/proc"
	"reasonix/internal/skill"
)

// tlpySaveTimeout bounds one tl.py invocation (edit/set/commit；commit 附带
// 滚动备份，大库上留足余量).
const tlpySaveTimeout = 90 * time.Second

// tlpyBoardExportTimeout bounds one board export（tl2363）: --no-xlsx 亚秒级
// （真实库 2334 件实测 0.07s）、旧版全量退路秒级~十秒级，120s 含慢盘余量.
const tlpyBoardExportTimeout = 120 * time.Second

// tlpyProbeTimeout bounds the --help availability probe.
const tlpyProbeTimeout = 10 * time.Second

// tlpyStatuses is the 8-态白名单（与 tl.py STATUSES 同源字面量；写通道只收
// 枚举内值——这是安全面④，也是 tl2159 破坏即红对偶「非 set 子命令/非法枚举
// → 拒绝」的钉面）。
var tlpyStatuses = map[string]bool{
	"pending": true, "in_progress": true, "partial": true, "watching": true,
	"blocked": true, "done": true, "verified": true, "cancelled": true,
}

// tlpyPrioPattern is the priority whitelist（tl.py _norm_prio 合法口径 P0-P3；
// 大小写容错后归一传大写）。
var tlpyPrioPattern = regexp.MustCompile(`^[Pp][0-3]$`)

// tlpyTargetValuePattern is the 目标版本值形态白名单（tl2420）：包号正整数或
// "clear"（清空未排期）。上限 9 位数字防溢出噪声；存在性/released 拒改在 tl.py。
var tlpyTargetValuePattern = regexp.MustCompile(`^(clear|[1-9][0-9]{0,8})$`)

// tasklistTargetDiff computes the tl2420 target diff against the current row
// value and validates the wire value（安全面④：负值/形态非法先于 spawn 拒绝）.
// Returns the --target flag payload ("clear" | decimal pack string) and whether
// the field actually changed（同值零变化不 spawn）.
func tasklistTargetDiff(current, req int) (string, bool, error) {
	if req < 0 {
		return "", false, fmt.Errorf("目标版本值非法（须为包号正整数或 clear）：%d", req)
	}
	if req == current {
		return "", false, nil
	}
	value := "clear"
	if req != 0 {
		value = strconv.Itoa(req)
	}
	if err := validateTlPyFieldChange("target", value); err != nil {
		return "", false, err
	}
	return value, true, nil
}

// TasklistWriteProbe is the 护栏1 payload：面板据此置灰/启用编辑入口。
type TasklistWriteProbe struct {
	Available  bool   `json:"available"`  // true = python+tl.py 均可用
	Reason     string `json:"reason"`     // 不可用原因（编辑按钮 tooltip 直接展示）
	Python     string `json:"python"`     // 选中的 python 可执行文件
	ScriptPath string `json:"scriptPath"` // tl.py 权威路径（env 覆盖或安装位）
}

// TasklistTimelineEntry is one changelog.tsv line scoped to a task.
type TasklistTimelineEntry struct {
	At    string `json:"at"`    // 时间戳（changelog.tsv 第 1 列）
	Field string `json:"field"` // 变更字段（status/edit/note…）
	From  string `json:"from"`  // 旧值（截断展示）
	To    string `json:"to"`    // 新值（截断展示）
}

// TasklistTaskDetail is the 详情弹窗 payload：body + 完整元数据 + notes 时间线
// （changelog.tsv 按编号过滤）+ 字段内容哈希（护栏2 的比对基准）。
type TasklistTaskDetail struct {
	Num         int    `json:"num"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Priority    string `json:"priority"` // = prio_mark（面板同口径列）
	Domain      string `json:"domain"`
	CreatedAt   string `json:"createdAt"`
	DoneAt      string `json:"doneAt"`
	Leftover    string `json:"leftover"`
	BlockReason string `json:"blockReason"`
	CommitRef   string `json:"commitRef"`
	Body        string `json:"body"`
	GroupTag    string `json:"groupTag"`
	// TargetPack（tl2420）：排期目标包号；0 = 未排期。旧库无列 → 恒 0
	// （读侧探测降级，nil 形态不崩）。
	TargetPack int                     `json:"targetPack"`
	Hash       string                  `json:"hash"`
	Timeline   []TasklistTimelineEntry `json:"timeline"`
}

// TasklistTaskSaveRequest is one 面板编辑保存（六字段全量送编辑器态；Go 侧
// diff 后只把真正变化的字段传给 tl.py，零变化不 spawn）。
type TasklistTaskSaveRequest struct {
	Path       string `json:"path"`
	Num        int    `json:"num"`
	BaseHash   string `json:"baseHash"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	Status     string `json:"status"`
	Priority   string `json:"priority"` // 编辑器值 = prio_mark
	Domain     string `json:"domain"`
	TargetPack int    `json:"targetPack"` // tl2420：0=未排期；变化走 tl.py set --target（released 拒改在 tl.py 兜底）
}

// TasklistTaskSaveResult is the 保存结果（Ok=false 时 Error 给前端直接展示；
// Conflict=true 时前端保持编辑器内容并提示外部修改——护栏2/3 的 UI 契约）。
type TasklistTaskSaveResult struct {
	Ok       bool   `json:"ok"`
	Conflict bool   `json:"conflict"`
	Error    string `json:"error"`
	Output   string `json:"output"` // tl.py stdout 原文（成功回执可见化）
	Num      int    `json:"num"`
}

// tasklistContentHash computes the 护栏2 baseline over the editable fields.
// \x00 分隔防拼接歧义（"ab"+"c" vs "a"+"bc"）。tl2420：targetPack 纳入基线
// （排期改动同样触发冲突检测；前后端同版本发布，无需兼容旧 hash 值）。
func tasklistContentHash(title, status, prio, domain, body string, targetPack int) string {
	h := sha256.Sum256([]byte(title + "\x00" + status + "\x00" + prio + "\x00" + domain + "\x00" + body +
		"\x00" + strconv.Itoa(targetPack)))
	return hex.EncodeToString(h[:])
}

// 与桌面安装根一致。LegacyUserConfigPath 在隔离的 REASONIX_HOME 下返回空。
func tlPyScriptPath() string {
	if p := strings.TrimSpace(os.Getenv("REASONIX_TL_PY")); p != "" {
		return p
	}
	home := config.ReasonixHomeDir()
	if !filepath.IsAbs(home) {
		return ""
	}
	rel := filepath.Join(skill.SkillsDirname, "ll-tasklist-management", "tl.py")
	script, legacy := filepath.Join(home, rel), config.LegacyUserConfigPath()
	if _, err := os.Stat(script); filepath.IsAbs(legacy) && os.IsNotExist(err) {
		old := filepath.Join(filepath.Dir(legacy), rel)
		if info, err := os.Stat(old); err == nil && info.Mode().IsRegular() {
			return old
		}
	}
	return script
}

// tlpyPythonCandidates are the only python launchers ever attempted（安全面⑥）.
var tlpyPythonCandidates = []string{"python", "python3", "py"}

// tlpyMu guards the python discovery cache below.
var tlpyMu sync.Mutex

// tlpyPythonCache remembers the last python launcher that successfully ran
// tl.py --help ("" = not yet probed). A failed save via the cached launcher
// re-probes once (lookup paths can change mid-session).
var tlpyPythonCache = ""

// tlpyRunEnv is the subprocess seam with an env-carrying variant（tl2363 收货
// 裁决：看板兜底刷新用 TL_DIR 把 export 产物锚到面板打开的库所在目录——
// tl.py 官方支持 TL_DIR 优先于目录向上探测；tlpyRun 保持原签名转发到此，
// 既有调用方与测试桩零变化）. extraEnv 以 K=V 元素追加在 os.Environ() 之后.
var tlpyRunEnv = func(python string, argv []string, extraEnv []string, timeout time.Duration) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := proc.CommandContext(ctx, python, argv...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return out.String(), errBuf.String(), err
}

// tlpyRun is the subprocess seam: tests replace it to capture argv without
// spawning python. Production runs python hidden (proc.CommandContext) with
// separate stdout/stderr capture and a hard timeout. 现役调用方仅剩 probe
// 探测（写步骤自 tl2401 起经 runTlPyStep 直连 tlpyRunEnv 携带 TL_DIR）.
var tlpyRun = func(python string, argv []string, timeout time.Duration) (string, string, error) {
	return tlpyRunEnv(python, argv, nil, timeout)
}

// tasklistWriteEnv builds the write-channel subprocess env（tl2401）: TL_DIR
// 锚到面板当前库所在目录（任务书口径，与 tl2363 看板刷新同源——旧版 tl.py
// 的目录级兜底）；TL_DB 精确到库文件（tl.py DB_PATH 推导 TL_DB 优先于
// TLDIR/tasklist.db——覆盖自定义库文件名非 tasklist.db 的形态；旧版不认
// 环境变量会静默忽略、自然降级到 TL_DIR，不会像未知旗标那样报错）. 编辑
// 保存/新建因此写落面板打开的库，与读侧 resolveTasklistDBPath 完全对齐.
// 两值同源于服务端算出的 resolved，非外部输入；单一构造点即破坏即红对偶
// 的单一拆除面：摘掉本注入，自定义路径用例必红.
func tasklistWriteEnv(resolved string) []string {
	return []string{"TL_DIR=" + filepath.Dir(resolved), "TL_DB=" + resolved}
}

// probeTlPyWith validates one python launcher against the script with a
// cheap `--help` (no db access, no writes anywhere).
func probeTlPyWith(python, script string) error {
	if _, err := exeLookPath(python); err != nil {
		return fmt.Errorf("PATH 中找不到 %s", python)
	}
	_, stderr, err := tlpyRun(python, []string{script, "--help"}, tlpyProbeTimeout)
	if err != nil {
		reason := strings.TrimSpace(stderr)
		if reason == "" {
			reason = err.Error()
		}
		return fmt.Errorf("%s 运行 tl.py 失败：%s", python, reason)
	}
	return nil
}

// discoverTlPyPython returns a python launcher able to run the script,
// probing candidates in order and caching the winner. forceReprobe retries
// every candidate (used when a cached launcher stops working).
func discoverTlPyPython(script string, forceReprobe bool) (string, string) {
	tlpyMu.Lock()
	cached := tlpyPythonCache
	tlpyMu.Unlock()
	if cached != "" && !forceReprobe {
		if err := probeTlPyWith(cached, script); err == nil {
			return cached, ""
		}
	}
	for _, candidate := range tlpyPythonCandidates {
		if candidate == cached && !forceReprobe {
			continue
		}
		if err := probeTlPyWith(candidate, script); err == nil {
			tlpyMu.Lock()
			tlpyPythonCache = candidate
			tlpyMu.Unlock()
			return candidate, ""
		}
	}
	return "", fmt.Sprintf("找不到可用的 Python（候选：%s）。任务编辑需要 python 运行 tl.py——安装 Python 后重试，或用环境变量 REASONIX_TL_PY 指定 tl.py 路径", strings.Join(tlpyPythonCandidates, "/"))
}

// ProbeTasklistWrite is 护栏1: the panel calls this on load; an unavailable
// channel must grey out every editing affordance (read-only fallback) instead
// of failing mid-edit.
func (a *App) ProbeTasklistWrite() TasklistWriteProbe {
	script := tlPyScriptPath()
	res := TasklistWriteProbe{ScriptPath: script}
	if script == "" {
		res.Reason = "无法确定 tl.py 路径（APPDATA 未设置）——编辑通道不可用"
		return res
	}
	if _, err := os.Stat(script); err != nil {
		res.Reason = fmt.Sprintf("tl.py 不存在：%s（可用环境变量 REASONIX_TL_PY 指定）", script)
		return res
	}
	python, reason := discoverTlPyPython(script, false)
	res.Python = python
	res.Reason = reason
	res.Available = python != ""
	return res
}

// exeLookPath is a seam over exec.LookPath so probe tests can run without
// python installed on the host.
var exeLookPath = exec.LookPath

// TasklistTaskSaveRequest validation entry: returns a user-facing reason when
// the request carries anything outside the write whitelist（安全面④；破坏即
// 红对偶「非白名单值 → 拒绝且不 spawn」钉在这里）. num 恒校验；status/
// priority 只在相对当前值变化时校验（不变的遗留值不阻塞其他字段保存）.
func validateTlPySaveRequest(req TasklistTaskSaveRequest) error {
	if req.Num <= 0 || req.Num > 1<<31-1 {
		return fmt.Errorf("任务编号非法：%d", req.Num)
	}
	return nil
}

// validateTlPyFieldChange validates one changed field against its whitelist.
func validateTlPyFieldChange(field, value string) error {
	switch field {
	case "status":
		if !tlpyStatuses[value] {
			return fmt.Errorf("状态值超出白名单（8 态之外）：%q", value)
		}
	case "priority":
		if value != "" && !tlpyPrioPattern.MatchString(value) {
			return fmt.Errorf("优先级超出白名单（须为 P0/P1/P2/P3）：%q", value)
		}
	case "target":
		// tl2420：目标版本值形态白名单——"clear"（清空未排期）或包号正整数；
		// 存在性/released 拒改校验是 tl.py 权威（tl2401 安全面④同款：Go 层
		// 只挡形态，语义拒绝由 tl.py stderr 透传前端）。
		if !tlpyTargetValuePattern.MatchString(value) {
			return fmt.Errorf("目标版本值非法（须为包号正整数或 clear）：%q", value)
		}
	}
	return nil
}

// tlpyEditFlag is one changed field for tlpyEditArgv: the caller diffs and
// only passes真正变化的字段（含显式清空——"--domain=" 空值元素把 domain 置
// 空串，argparse 语义与「未传旗标」不同，正好区分）。
type tlpyEditFlag struct {
	flag  string // 旗标名（必须 ∈ tlpyEditFlags 白名单）
	value string
}

// tlpyEditFlags is the architectural whitelist for edit 旗标名：builder 只会
// 发射这里登记过的旗标——调用方想拼别的旗标编译不过语义门（安全面③中心化）.
var tlpyEditFlags = map[string]bool{
	"--title": true, "--domain": true, "--prio": true, "--body-file": true,
}

// tlpyEditArgv assembles the `edit` invocation. Complete-argv form（tl2401）:
// script path first（与 probe --help / tl2363 board export 同形——此前 argv[0]
// 是子命令字面量、子进程实为 `python edit …` 必失败，本件连同 TL_DIR 一起
// 统一写通道调用形态）. Every changed field rides in a single
// --flag=<value> argv element（安全面③）.
func tlpyEditArgv(script string, num int, changes []tlpyEditFlag) []string {
	argv := []string{script, "edit", strconv.Itoa(num)}
	for _, c := range changes {
		if !tlpyEditFlags[c.flag] {
			continue // 纵深防御：未登记旗标静默丢弃（调用方不该传）
		}
		argv = append(argv, c.flag+"="+c.value)
	}
	return argv
}

// tlpySetArgv assembles the `set` invocation for a status transition.
func tlpySetArgv(script string, num int, status string) []string {
	return []string{script, "set", strconv.Itoa(num), status}
}

// tlpyTargetArgv assembles the `set --target` invocation（tl2420 排期通道）：
// target-only 形态——不动 status/commit_ref，只改 target_pack + changelog。
// released 拒改（双向锁）由 tl.py 权威兜底，stderr 透传前端（护栏3）。
// 值必须先过 validateTlPyFieldChange("target", …)（形态白名单，安全面④）。
func tlpyTargetArgv(script string, num int, target string) []string {
	return []string{script, "set", strconv.Itoa(num), "--target=" + target}
}

// tlpyCommitArgv assembles the 留痕 invocation（tl.py 既有 commit 机制；
// 数据目录脱离 git 时 tl.py 自行降级为滚动备份，exit 0）. message 由调用方
// 给字面量（Save=编辑保存 / Add=新建任务，历史文案保持不变）.
func tlpyCommitArgv(script, message string) []string {
	return []string{script, "commit", "--message=" + message}
}

// tl2363 看板兜底刷新通道在 tasklist_board_refresh.go（同包；安全面同本文件
// 顶部说明，子命令白名单含 "export"）。

// ── tl2160 第10项：新建任务（tl.py add 通道，编号自增语义单点在 tl.py）──
//
// 安全面与 SaveTasklistTask 同一套：不经 shell、子命令白名单（此处新增字面量
// "add"）、等号值形式、枚举校验先于 spawn、body 走临时文件（tl.py add 的
// --body 是 argv 值旗标，无 --body-file——长正文规避 Windows argv 上限的
// 通道是「add 后 edit --body-file」两步，edit 步复用既有白名单构造器）。
// 编号不在 Go 侧计算（tl1400 撞号事故同形态：claims 台账是 tl.py 私有状态，
// Go 自算 max+1 即双真相源必腐化）——由 tl.py 分配，回执文本解析出编号仅
// 供前端回显。

// TasklistTaskAddRequest is one 面板内新建（title/domain/prio 必填——tl.py
// add 的 20261205 令：漏传产生空字段件 tl2045 判例；body 可选）。
// Status（tl2292）：初始状态，空串=tl.py 默认 pending；白名单仅面板三态
// pending/in_progress/blocked（done/verified 等终态不入新建——tl2292 non-goals）。
type TasklistTaskAddRequest struct {
	Path     string `json:"path"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Priority string `json:"priority"` // P0-P3（tl.py _norm_prio 口径）
	Domain   string `json:"domain"`
	Status   string `json:"status"`
}

// TasklistTaskAddResult: Num=tl.py 分配的新编号（回执解析失败时 0，不阻塞
// Ok——任务已真实创建）；Output 携带各步 stdout 原文。
type TasklistTaskAddResult struct {
	Ok     bool   `json:"ok"`
	Error  string `json:"error"`
	Output string `json:"output"`
	Num    int    `json:"num"`
}

// tlpyCreatedNumRe extracts the assigned number from tl.py add stdout
// ("created: 任务 1921 [待做] 标题").
var tlpyCreatedNumRe = regexp.MustCompile(`created: 任务 (\d+)`)

// tlpyAddArgv assembles the `add` invocation: script path first（tl2401 完整
// argv 形态，同 tlpyEditArgv）, flags next, positional title last. Title 以
// "-" 开头时插入 "--" 分隔符（argparse：-- 之后全部按位置参数解析，旗标值
// 不受影响——实测钉死的行为）.
func tlpyAddArgv(script, title, domain, prio, status string) []string {
	argv := []string{script, "add", "--domain=" + domain, "--prio=" + prio}
	// tl2292：初始状态旗标。空串不传（tl.py 落默认 pending——旧调用方零变化）；
	// 非空必经 validateTlPyAddRequest 白名单（旗标值始终等号形式，安全面③）。
	if status != "" {
		argv = append(argv, "--status="+status)
	}
	if strings.HasPrefix(title, "-") {
		argv = append(argv, "--")
	}
	return append(argv, title)
}

// validateTlPyAddRequest enforces the add-side whitelist before spawn
// （安全面④：add 形态的必填校验+枚举校验，与 edit/set 分开钉面）.
// status（tl2292）：小写归一后白名单=面板三态 pending/in_progress/blocked，
// 空串=默认 pending（不传旗标）；其余枚举（终态/部分态）拒绝——新建不开放
// done/verified 等态（tl2292 non-goals），改态走任务列表内联下拉（tl2160 14）。
func validateTlPyAddRequest(req TasklistTaskAddRequest) (title, domain, prio, status string, err error) {
	title = strings.TrimSpace(req.Title)
	domain = strings.TrimSpace(req.Domain)
	prio = strings.ToUpper(strings.TrimSpace(req.Priority))
	status = strings.ToLower(strings.TrimSpace(req.Status))
	if title == "" {
		return "", "", "", "", fmt.Errorf("标题不能为空")
	}
	if domain == "" {
		return "", "", "", "", fmt.Errorf("领域必填（tl.py add 自 20261205 起拒绝空领域）")
	}
	if !tlpyPrioPattern.MatchString(prio) {
		return "", "", "", "", fmt.Errorf("优先级必填且须为 P0/P1/P2/P3：%q", req.Priority)
	}
	switch status {
	case "", "pending", "in_progress", "blocked":
	default:
		return "", "", "", "", fmt.Errorf("状态仅允许 pending/in_progress/blocked（done/verified 等终态不入新建，改态用任务列表下拉）：%q", req.Status)
	}
	return title, domain, prio, status, nil
}

// AddTasklistTask is the 第10项写通道入口：校验 → tl.py add（编号由 tl.py
// 自增分配）→ 正文非空时 edit --body-file 补写 → commit 留痕。任何一步失败
// 返回 Ok=false（已成功的前步不回滚——与 SaveTasklistTask 同语义：tl.py 是
// 唯一写者，无事务面）。
func (a *App) AddTasklistTask(req TasklistTaskAddRequest) TasklistTaskAddResult {
	res := TasklistTaskAddResult{}
	resolved := resolveTasklistDBPath(req.Path)
	if err := statTasklistDB(resolved); err != nil {
		res.Error = err.Error()
		return res
	}
	title, domain, prio, status, err := validateTlPyAddRequest(req)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	script := tlPyScriptPath()
	python, reason := discoverTlPyPython(script, false)
	if python == "" {
		res.Error = reason
		return res
	}
	var outputs []string
	tlEnv := tasklistWriteEnv(resolved)
	runStep := func(argv []string) bool {
		stdout, err := runTlPyStep(python, tlEnv, argv)
		if err != nil {
			res.Error = err.Error()
			return false
		}
		outputs = append(outputs, strings.TrimRight(stdout, "\n"))
		return true
	}
	if !runStep(tlpyAddArgv(script, title, domain, prio, status)) {
		return res
	}
	for _, out := range outputs {
		if m := tlpyCreatedNumRe.FindStringSubmatch(out); m != nil {
			if n, perr := strconv.Atoi(m[1]); perr == nil {
				res.Num = n
				break
			}
		}
	}
	if strings.TrimSpace(req.Body) != "" {
		if res.Num <= 0 {
			// 回执解析失败（防御面，tl.py 格式稳定时不可达）：任务已创建，
			// 但 edit 步没有编号可挂——不失败、附注提示补录正文。
			res.Ok = true
			res.Output = strings.Join(outputs, "\n") + "\n新建成功但回执未解析出编号，正文未写入——请用编辑补录"
			return res
		}
		bodyPath, err := writeBodyTempFile(req.Body)
		if err != nil {
			res.Error = fmt.Sprintf("正文临时文件写入失败：%v", err)
			return res
		}
		defer os.Remove(bodyPath)
		if !runStep(tlpyEditArgv(script, res.Num, []tlpyEditFlag{{flag: "--body-file", value: bodyPath}})) {
			return res
		}
	}
	// 留痕：commit 失败不回滚已落库字段，Output 附注可见（Save 同款语义）。
	//（tl2401：内联 commit argv 收编进构造器——完整 argv 形态单点成型。）
	if stdout, err := runTlPyStep(python, tlEnv, tlpyCommitArgv(script, fmt.Sprintf("tl面板: 新建任务 %d", res.Num))); err != nil {
		res.Ok = true
		res.Output = strings.Join(outputs, "\n") + "\n留痕失败：" + err.Error()
		return res
	} else {
		outputs = append(outputs, strings.TrimRight(stdout, "\n"))
	}
	res.Ok = true
	res.Output = strings.Join(outputs, "\n")
	return res
}

// writeBodyTempFile persists the editor body for tl.py --body-file (UTF-8)
// and returns its path. The caller removes it after the run.
func writeBodyTempFile(body string) (string, error) {
	f, err := os.CreateTemp("", "reasonix-tl-body-*.md")
	if err != nil {
		return "", err
	}
	path := f.Name()
	if _, err := f.WriteString(body); err != nil {
		f.Close()
		os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// runTlPyStep runs one whitelisted invocation with the caller-supplied
// write-channel env（tl2401：TL_DIR 经 tasklistWriteEnv 注入）, mapping a
// non-zero exit to a user-facing error that carries the stderr原文（护栏3：
// 失败不丢稿——前端据此展示 stderr 并保留编辑器内容）.
func runTlPyStep(python string, extraEnv []string, argv []string) (string, error) {
	stdout, stderr, err := tlpyRunEnv(python, argv, extraEnv, tlpySaveTimeout)
	if err != nil {
		reason := strings.TrimSpace(stderr)
		if reason == "" {
			reason = strings.TrimSpace(stdout)
		}
		if reason == "" {
			reason = err.Error()
		}
		return stdout, fmt.Errorf("tl.py 执行失败：%s", reason)
	}
	return stdout, nil
}

// SaveTasklistTask is the写通道唯一入口：护栏2 冲突检测 → 白名单校验 →
// diff → tl.py edit/set → commit 留痕。任何一步失败都返回 Ok=false（前端
// 保留编辑器内容），只有全程成功才 Ok=true。
func (a *App) SaveTasklistTask(req TasklistTaskSaveRequest) TasklistTaskSaveResult {
	res := TasklistTaskSaveResult{Num: req.Num}
	resolved := resolveTasklistDBPath(req.Path)
	if err := statTasklistDB(resolved); err != nil {
		res.Error = err.Error()
		return res
	}
	if err := validateTlPySaveRequest(req); err != nil {
		res.Error = err.Error()
		return res
	}
	// 护栏2：重读当前行比对哈希（tl2153 覆盖事故同形态的闸门）。
	current, err := readTasklistEditableFields(resolved, req.Num)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	currentHash := tasklistContentHash(current.title, current.status, current.prio, current.domain, current.body, current.targetPack)
	if currentHash != req.BaseHash {
		res.Conflict = true
		res.Error = "任务已被外部修改（tl.py / 其他面板），保存被拒绝——请刷新详情后重试，以免覆盖他人改动"
		return res
	}
	newTitle := strings.TrimSpace(req.Title)
	if newTitle == "" {
		res.Error = "标题不能为空"
		return res
	}
	newPrio := strings.TrimSpace(req.Priority)
	newStatus := strings.TrimSpace(req.Status)

	// tl2420：target diff+校验独立函数（负值不归一——形态白名单拒绝，R4 钉面）。
	targetValue, changedTarget, err := tasklistTargetDiff(current.targetPack, req.TargetPack)
	if err != nil {
		res.Error = err.Error()
		return res
	}

	// diff：只把真正变化的字段交给 tl.py；变化值先过白名单校验（安全面④）。
	changedTitle := newTitle != current.title
	changedDomain := req.Domain != current.domain
	changedPrio := newPrio != current.prio
	changedBody := req.Body != current.body
	changedStatus := newStatus != current.status
	if changedStatus {
		if err := validateTlPyFieldChange("status", newStatus); err != nil {
			res.Error = err.Error()
			return res
		}
	}
	if changedPrio {
		if err := validateTlPyFieldChange("priority", newPrio); err != nil {
			res.Error = err.Error()
			return res
		}
	}
	changedEdit := changedTitle || changedDomain || changedPrio || changedBody
	if !changedEdit && !changedStatus && !changedTarget {
		res.Ok = true
		res.Output = "无变更"
		return res
	}
	script := tlPyScriptPath()
	python, reason := discoverTlPyPython(script, false)
	if python == "" {
		res.Error = reason
		return res
	}

	var outputs []string
	tlEnv := tasklistWriteEnv(resolved)
	runStep := func(argv []string) bool {
		stdout, err := runTlPyStep(python, tlEnv, argv)
		if err != nil {
			res.Error = err.Error()
			return false
		}
		outputs = append(outputs, strings.TrimRight(stdout, "\n"))
		return true
	}

	if changedEdit {
		var bodyPath string
		if changedBody {
			var err error
			bodyPath, err = writeBodyTempFile(req.Body)
			if err != nil {
				res.Error = fmt.Sprintf("正文临时文件写入失败：%v", err)
				return res
			}
			defer os.Remove(bodyPath)
		}
		changes := make([]tlpyEditFlag, 0, 4)
		if changedTitle {
			changes = append(changes, tlpyEditFlag{flag: "--title", value: newTitle})
		}
		if changedDomain {
			changes = append(changes, tlpyEditFlag{flag: "--domain", value: req.Domain}) // 显式清空 → "--domain="
		}
		if changedPrio {
			changes = append(changes, tlpyEditFlag{flag: "--prio", value: newPrio})
		}
		if bodyPath != "" {
			changes = append(changes, tlpyEditFlag{flag: "--body-file", value: bodyPath})
		}
		if !runStep(tlpyEditArgv(script, req.Num, changes)) {
			return res
		}
	}
	if changedStatus {
		if !runStep(tlpySetArgv(script, req.Num, newStatus)) {
			return res
		}
	}
	if changedTarget {
		// tl2420：排期步（target-only set；与 status 步并列独立——两步 set
		// 各自带锁与 changelog，互不耦合）。
		if !runStep(tlpyTargetArgv(script, req.Num, targetValue)) {
			return res
		}
	}
	// 留痕：tl.py 既有 commit 机制（脱管目录自动降级滚动备份）。失败不回滚
	// 已落库字段，但要在结果里可见（Output 附注）。
	if stdout, err := runTlPyStep(python, tlEnv, tlpyCommitArgv(script, fmt.Sprintf("tl面板: 任务 %d 编辑保存", req.Num))); err != nil {
		res.Ok = true
		res.Output = strings.Join(outputs, "\n") + "\n留痕失败：" + err.Error()
		return res
	} else {
		outputs = append(outputs, strings.TrimRight(stdout, "\n"))
	}
	res.Ok = true
	res.Output = strings.Join(outputs, "\n")
	return res
}

// tasklistEditableFields is the 护栏2 read shape.
type tasklistEditableFields struct {
	title      string
	status     string
	prio       string
	domain     string
	body       string
	targetPack int // tl2420：0=未排期；旧库无列恒 0
}

// readTasklistEditableFields reads the six editable fields via the pooled
// mode=ro handle（写通道自身的读同样走只读 DSN——本文件依旧零写 SQL）.
// tl2420：target_pack 列按库探测，无列取字面 0（旧库 nil 形态不崩）.
func readTasklistEditableFields(path string, num int) (tasklistEditableFields, error) {
	db, err := openTasklistReadOnly(path)
	if err != nil {
		return tasklistEditableFields{}, fmt.Errorf("任务数据库无法打开（只读模式）：%w", err)
	}
	tpCol := "0"
	if tasklistTasksHasTargetPack(db) {
		tpCol = "COALESCE(target_pack,0)"
	}
	var f tasklistEditableFields
	err = db.QueryRow(`SELECT title, status, COALESCE(prio_mark,''), COALESCE(domain,''), COALESCE(body,''), `+tpCol+` FROM tasks WHERE num = ?`, num).
		Scan(&f.title, &f.status, &f.prio, &f.domain, &f.body, &f.targetPack)
	if err != nil {
		return tasklistEditableFields{}, fmt.Errorf("任务 %d 不存在或读取失败：%w", num, err)
	}
	return f, nil
}

// GetTasklistTaskDetail reads one task's body + full metadata + changelog
// timeline (changelog.tsv beside the db, filtered by num) + the editable
// fields hash（护栏2 基准）. Read-only: same pooled mode=ro handles.
func (a *App) GetTasklistTaskDetail(path string, num int) (*TasklistTaskDetail, error) {
	resolved := resolveTasklistDBPath(path)
	if err := statTasklistDB(resolved); err != nil {
		return nil, err
	}
	db, err := openTasklistReadOnly(resolved)
	if err != nil {
		return nil, fmt.Errorf("任务数据库无法打开（只读模式）：%w", err)
	}
	d := &TasklistTaskDetail{Num: num, Timeline: []TasklistTimelineEntry{}}
	tpCol := "0"
	if tasklistTasksHasTargetPack(db) {
		tpCol = "COALESCE(target_pack,0)"
	}
	err = db.QueryRow(
		`SELECT title, status, COALESCE(prio_mark,''), COALESCE(domain,''), COALESCE(created_at,''), COALESCE(done_at,''),
		        COALESCE(leftover,''), COALESCE(block_reason,''), COALESCE(commit_ref,''), COALESCE(body,''), COALESCE(group_tag,''), `+tpCol+`
		 FROM tasks WHERE num = ?`, num,
	).Scan(&d.Title, &d.Status, &d.Priority, &d.Domain, &d.CreatedAt, &d.DoneAt,
		&d.Leftover, &d.BlockReason, &d.CommitRef, &d.Body, &d.GroupTag, &d.TargetPack)
	if err != nil {
		return nil, fmt.Errorf("任务 %d 不存在或读取失败：%w", num, err)
	}
	d.Hash = tasklistContentHash(d.Title, d.Status, d.Priority, d.Domain, d.Body, d.TargetPack)
	d.Timeline = readTasklistTimeline(resolved, num)
	return d, nil
}

// readTasklistTimeline parses changelog.tsv (same dir as the db) for one
// task's note/变更 timeline. Format: ts \t num \t field \t from \t to…; lines
// starting with '#' are comments; malformed lines are skipped silently (the
// timeline is display-only). Missing file → empty timeline, no error.
func readTasklistTimeline(resolved string, num int) []TasklistTimelineEntry {
	changelog := filepath.Join(filepath.Dir(resolved), "changelog.tsv")
	raw, err := os.ReadFile(changelog)
	if err != nil {
		return []TasklistTimelineEntry{}
	}
	entries := []TasklistTimelineEntry{}
	want := strconv.Itoa(num)
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 5 || parts[1] != want {
			continue
		}
		entries = append(entries, TasklistTimelineEntry{
			At:    parts[0],
			Field: parts[2],
			From:  truncateTimelineField(parts[3], 64),
			To:    truncateTimelineField(parts[4], 96),
		})
	}
	return entries
}

// truncateTimelineField keeps timeline cells readable（changelog 的新旧值可能
// 是整段正文——弹窗时间线只留头部）.
func truncateTimelineField(s string, max int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
