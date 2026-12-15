//go:build windows

package servepool

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

const processStillActiveExitCode = 259 // STILL_ACTIVE

// windowsProcessAlive is the real Windows liveness probe (tl2240): open the
// pid with query-limited rights and require STILL_ACTIVE plus at least one
// live thread. The pre-tl2240 Windows path of defaultProcessAlive was a bare
// `return true` — os.FindProcess on Windows never checks existence, so every
// dead serve read as alive and the spawn fail-fast never fired (the red
// evidence: TestSpawnFailsFastWhenServeDies rode out the full budget).
//
// The shape mirrors internal/agent/process_alive_windows.go (desktop lease
// probing), including the tl1258 husk guard: a process object can outlive its
// own death as a kernel husk (Threads=0) that OpenProcess still opens with
// STILL_ACTIVE — a live process always owns at least one thread, so an empty
// thread list is a definitive death verdict. A failed snapshot is
// inconclusive and answers alive (the safe direction here too: the spawn
// wait just falls through to the budget timeout instead of killing a healthy
// slow-starting serve).
func windowsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if windows.GetExitCodeProcess(handle, &code) != nil || code != processStillActiveExitCode {
		return false
	}
	return windowsProcessHasLiveThread(uint32(pid))
}

// windowsProcessHasLiveThread reports whether the system thread snapshot
// lists at least one thread owned by pid (the tl1258 husk discriminator).
func windowsProcessHasLiveThread(pid uint32) bool {
	if pid == 0 {
		return false
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return true // inconclusive: answer alive
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	if err := windows.Thread32First(snapshot, &entry); err != nil {
		// Empty snapshot: no threads exist anywhere, so pid owns none.
		return false
	}
	for {
		if entry.OwnerProcessID == pid {
			return true
		}
		if err := windows.Thread32Next(snapshot, &entry); err != nil {
			return false
		}
	}
}
