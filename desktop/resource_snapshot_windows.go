//go:build windows

package main

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// tl1456 / tl1900 资源管理器的 Windows 数据源：系统内存（GlobalMemoryStatusEx，
// 任务管理器同源）+ 本进程后代进程树枚举（Toolhelp32Snapshot 按父子 PID 关系
// 广度优先收集，默认到孙进程 depth=2，对齐 WebView2 的 宿主→browser→renderer/
// gpu/utility 进程模型；只认我们自己派生的进程树，不做全系统枚举，也不按进程名
// 硬编码过滤）。
//
// 权限姿态：子/孙进程内存读数走 OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)
// + GetProcessMemoryInfo，与 perf_monitor_windows.go 读自身用的同一组 Win32
// 调用；打不开（权限/已退出/杀软拦截）的进程保留行但 Measured=false——
// 行在、读数诚实，绝不静默丢行。

// resourceDefaultChildMaxDepth bounds the default Windows descendant walk:
// depth=1 captures direct children (e.g. WebView2 browser, shells) and depth=2
// captures grandchildren (WebView2 renderer, gpu-process, utility, crashpad).
const resourceDefaultChildMaxDepth = 2

// MEMORYSTATUSEX mirrors the Win32 structure for GlobalMemoryStatusEx.
type memoryStatusEx struct {
	DWLength                uint32
	DWMemoryLoad            uint32
	ULLTotalPhys            uint64
	ULLAvailPhys            uint64
	ULLTotalPageFile        uint64
	ULLAvailPageFile        uint64
	ULLTotalVirtual         uint64
	ULLAvailVirtual         uint64
	ULLAvailExtendedVirtual uint64
}

var procGlobalMemoryStatusEx = modkernel32.NewProc("GlobalMemoryStatusEx")

// readSystemMemory reports machine-level physical memory (total + available)
// through the same kernel32 call Task Manager's performance tab uses.
func readSystemMemory() ResourceSystemMemory {
	var status memoryStatusEx
	status.DWLength = uint32(unsafe.Sizeof(status))
	if ok, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&status))); ok == 0 {
		return ResourceSystemMemory{}
	}
	return ResourceSystemMemory{
		TotalBytes:     status.ULLTotalPhys,
		AvailableBytes: status.ULLAvailPhys,
		Available:      true,
	}
}

// resourceChildSnapshot is the injectable seam the tests replace: it returns
// the (name, pid, parentPid) triple list the child filter runs on. Production
// takes one Toolhelp process snapshot.
var resourceChildSnapshot = defaultResourceChildSnapshot

type resourceChildEntry struct {
	name      string
	pid       int
	parentPID int
}

func defaultResourceChildSnapshot() []resourceChildEntry {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return nil
	}
	out := make([]resourceChildEntry, 0, 16)
	for {
		name := windows.UTF16ToString(entry.ExeFile[:])
		out = append(out, resourceChildEntry{name: name, pid: int(entry.ProcessID), parentPID: int(entry.ParentProcessID)})
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			break
		}
	}
	return out
}

// resourceChildProbe is the injectable seam for per-pid (memory, create
// time) reads. Production opens each pid with limited query rights.
var resourceChildProbe = defaultResourceChildProbe

type resourceChildProbeResult struct {
	memoryBytes   uint64
	createTimeUTC int64 // unix seconds; 0 = unknown
	measured      bool
}

func defaultResourceChildProbe(pid int) resourceChildProbeResult {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return resourceChildProbeResult{}
	}
	defer windows.CloseHandle(handle)

	var out resourceChildProbeResult
	var memory processMemoryCounters
	memory.Cb = uint32(unsafe.Sizeof(memory))
	if ok, _, _ := procGetProcessMemoryInfo.Call(uintptr(handle), uintptr(unsafe.Pointer(&memory)), uintptr(memory.Cb)); ok != 0 {
		out.memoryBytes = uint64(memory.WorkingSetSize)
		out.measured = true
	}
	var creation, exit, kernel, user windows.Filetime
	if ok, _, _ := procGetProcessTimes.Call(uintptr(handle),
		uintptr(unsafe.Pointer(&creation)), uintptr(unsafe.Pointer(&exit)),
		uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user))); ok != 0 && creation.Nanoseconds() > 0 {
		out.createTimeUTC = creation.Nanoseconds() / 1e9
	}
	return out
}

// resourceCurrentPID is the injectable seam for the root PID of the descendant
// walk. Production reads windows.GetCurrentProcessId().
var resourceCurrentPID = func() int {
	return int(windows.GetCurrentProcessId())
}

type resourceDescendantEntry struct {
	entry resourceChildEntry
	depth int
}

// resourceProcessKindForDepth labels descendant rows so grandchildren are never
// misread as directly spawned children of the host process.
func resourceProcessKindForDepth(depth int) string {
	switch {
	case depth <= 1:
		return "child"
	case depth == 2:
		return "grandchild"
	default:
		return "descendant"
	}
}

// collectResourceDescendants walks a single Toolhelp process snapshot
// breadth-first from rootPID up to maxDepth hops. Cycles (e.g. from PID reuse
// or PID-0 self links) and duplicate PIDs are guarded by visited.
func collectResourceDescendants(entries []resourceChildEntry, rootPID int, maxDepth int) []resourceDescendantEntry {
	if len(entries) == 0 || rootPID <= 0 || maxDepth <= 0 {
		return nil
	}
	byParent := make(map[int][]resourceChildEntry, len(entries))
	for _, entry := range entries {
		if entry.pid <= 0 || entry.pid == rootPID || entry.parentPID <= 0 || entry.parentPID == entry.pid {
			continue
		}
		byParent[entry.parentPID] = append(byParent[entry.parentPID], entry)
	}
	visited := make(map[int]struct{}, 16)
	visited[rootPID] = struct{}{}
	frontier := []int{rootPID}
	out := make([]resourceDescendantEntry, 0, 16)
	for depth := 1; depth <= maxDepth && len(frontier) > 0; depth++ {
		var nextFrontier []int
		for _, parentPID := range frontier {
			for _, entry := range byParent[parentPID] {
				if _, seen := visited[entry.pid]; seen {
					continue
				}
				visited[entry.pid] = struct{}{}
				out = append(out, resourceDescendantEntry{entry: entry, depth: depth})
				if depth < maxDepth {
					nextFrontier = append(nextFrontier, entry.pid)
				}
			}
		}
		frontier = nextFrontier
	}
	return out
}

// listChildProcesses returns descendant process rows up to
// resourceDefaultChildMaxDepth (direct children + grandchildren), which
// sortResourceChildren later orders heaviest-first and caps.
// A process that vanished between the snapshot and the detail read keeps its
// row with Measured=false: the next tick converges, and a flaky read must
// never look like the process disappeared.
func listChildProcesses() []ResourceProcessRow {
	return listChildProcessesWithMaxDepth(resourceDefaultChildMaxDepth)
}

// listChildProcessesWithMaxDepth collects descendants up to maxDepth hops from
// the current process using a single Toolhelp snapshot.
func listChildProcessesWithMaxDepth(maxDepth int) []ResourceProcessRow {
	if maxDepth <= 0 {
		return nil
	}
	entries := resourceChildSnapshot()
	if len(entries) == 0 {
		return nil
	}
	descendants := collectResourceDescendants(entries, resourceCurrentPID(), maxDepth)
	if len(descendants) == 0 {
		return nil
	}
	now := time.Now().Unix()
	children := make([]ResourceProcessRow, 0, len(descendants))
	for _, item := range descendants {
		details := resourceChildProbe(item.entry.pid)
		row := ResourceProcessRow{
			Name:     item.entry.name,
			PID:      item.entry.pid,
			Kind:     resourceProcessKindForDepth(item.depth),
			Measured: details.measured,
		}
		if details.measured {
			row.MemoryBytes = details.memoryBytes
		}
		if details.createTimeUTC > 0 && now > details.createTimeUTC {
			row.UptimeSeconds = float64(now - details.createTimeUTC)
		}
		children = append(children, row)
	}
	return children
}

// processMemoryMetric identifies the Win32 counter read by this platform.
func processMemoryMetric() string {
	return "ws"
}
