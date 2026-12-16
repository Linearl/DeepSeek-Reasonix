//go:build windows

package proc

import (
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// defaultTreePollInterval is a var so tests can lengthen it and prove the kill
// path works without polling backup. tl2258 measured a full per-PID snapshot at
// ~260ms on a loaded 500-process system: at the old 100ms cadence the tracker
// ran back-to-back (~85% of one core per tracked command). The interval only
// bounds how fresh the cached tree view is — cancellation re-enumerates at
// kill time (see Kill), so a slower tick never delays termination.
var defaultTreePollInterval = 500 * time.Millisecond

// TreeTracker records a process tree while a command is running. Windows Job
// Objects should own normal children, but Git Bash/MSYS launch chains can briefly
// expose grandchildren before or outside taskkill's live tree walk. Recording
// descendants gives cancellation a second chance to terminate those escapees.
//
// Polling is a light Toolhelp-only enumeration (no per-PID OpenProcess /
// GetProcessTimes — measured 12x cheaper on a loaded 500-process system, and
// GetProcessTimes is only needed for kill-time identity checks). Cancellation
// never depends on the polling cadence: Kill re-enumerates the whole system
// itself at kill moment.
type TreeTracker struct {
	root uint32
	done chan struct{}
	once sync.Once

	mu      sync.Mutex
	stopped bool
	records map[uint32]processRecord
}

type processRecord struct {
	pid      uint32
	parent   uint32
	exe      string
	created  windows.Filetime
	hasTimes bool
}

func TrackTree(cmd *exec.Cmd) *TreeTracker {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	t := &TreeTracker{
		root:    uint32(cmd.Process.Pid),
		done:    make(chan struct{}),
		records: map[uint32]processRecord{},
	}
	t.pollRecord()
	go t.loop()
	return t
}

// Stop halts the polling loop and drops the recorded tree so a finished command
// does not keep stale process records alive. A Kill issued after Stop still
// works: it re-enumerates and repopulates records itself.
func (t *TreeTracker) Stop() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.stopped = true
	t.records = map[uint32]processRecord{}
	t.mu.Unlock()
	t.once.Do(func() { close(t.done) })
}

func (t *TreeTracker) Kill() int {
	if t == nil {
		return 0
	}
	// Fresh full enumeration at the kill moment: cancellation must not depend
	// on the polling cadence. This is what catches descendants spawned between
	// polls (and even after Stop, via the retry-kill path). This is the only
	// place GetProcessTimes is fetched for the whole tree — once per command.
	t.record()
	records := t.snapshot()
	killed := 0
	for _, rec := range records {
		if rec.pid != t.root {
			killed += terminateRecord(rec)
		}
	}
	for _, rec := range records {
		if rec.pid == t.root {
			killed += terminateRecord(rec)
			break
		}
	}
	return killed
}

func (t *TreeTracker) loop() {
	ticker := time.NewTicker(defaultTreePollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			t.pollRecord()
		case <-t.done:
			return
		}
	}
}

// pollRecord is the periodic light pass: Toolhelp enumeration only. It is a
// no-op after Stop so Stop's cleared records stay empty.
func (t *TreeTracker) pollRecord() {
	t.recordWith(false, true)
}

// record is the kill-time pass: full enumeration with creation times so
// identity checks at termination are PID-reuse safe. Runs even after Stop.
func (t *TreeTracker) record() {
	t.recordWith(true, false)
}

func (t *TreeTracker) recordWith(withTimes, isPoll bool) {
	if t == nil || t.root == 0 {
		return
	}
	records := processSnapshot(withTimes)
	if records == nil {
		// Snapshot failed; keep the previous records rather than wiping them.
		return
	}
	t.mu.Lock()
	if isPoll && t.stopped {
		t.mu.Unlock()
		return
	}
	live := make(map[uint32]struct{}, len(records))
	live[t.root] = struct{}{}
	if root, ok := records[t.root]; ok {
		t.records[t.root] = root
	}
	for _, rec := range descendantRecords(t.root, records) {
		t.records[rec.pid] = rec
		live[rec.pid] = struct{}{}
	}
	// Bound the map: drop processes that left the tree so a long-running
	// command cannot accumulate every historical descendant PID. The root
	// keeps its last-known record even after it exits.
	for pid := range t.records {
		if pid == t.root {
			continue
		}
		if _, ok := live[pid]; !ok {
			delete(t.records, pid)
		}
	}
	t.mu.Unlock()
}

func (t *TreeTracker) snapshot() []processRecord {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]processRecord, 0, len(t.records))
	for _, rec := range t.records {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].pid < out[j].pid })
	return out
}

func descendantRecords(root uint32, records map[uint32]processRecord) []processRecord {
	if root == 0 {
		return nil
	}
	children := map[uint32][]uint32{}
	for _, rec := range records {
		children[rec.parent] = append(children[rec.parent], rec.pid)
	}

	var out []processRecord
	seen := map[uint32]bool{root: true}
	var walk func(uint32)
	walk = func(pid uint32) {
		for _, child := range children[pid] {
			if child == 0 || seen[child] {
				continue
			}
			seen[child] = true
			if rec, ok := records[child]; ok {
				out = append(out, rec)
			}
			walk(child)
		}
	}
	walk(root)
	return out
}

// processSnapshot walks the system process table. withTimes also opens each
// PID for its creation time — the expensive part (measured ~260ms vs ~21ms on
// a loaded 500-process system), so polling stays light and kill fetches times.
func processSnapshot(withTimes bool) map[uint32]processRecord {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = windows.CloseHandle(snap) }()

	records := map[uint32]processRecord{}
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	for err := windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		rec := processRecord{
			pid:    pe.ProcessID,
			parent: pe.ParentProcessID,
			exe:    strings.ToLower(windows.UTF16ToString(pe.ExeFile[:])),
		}
		if withTimes {
			rec.created, rec.hasTimes = processCreationTime(pe.ProcessID)
		}
		records[rec.pid] = rec
	}
	return records
}

func processCreationTime(pid uint32) (windows.Filetime, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return windows.Filetime{}, false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return windows.Filetime{}, false
	}
	return created, true
}

func terminateRecord(rec processRecord) int {
	if rec.pid == 0 {
		return 0
	}
	current, ok := processSnapshot(true)[rec.pid]
	if !ok || !sameProcessIdentity(rec, current) {
		return 0
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, rec.pid)
	if err != nil {
		return 0
	}
	defer func() { _ = windows.CloseHandle(h) }()
	_ = windows.TerminateProcess(h, 1)
	return 1
}

func sameProcessIdentity(recorded, current processRecord) bool {
	if recorded.pid != current.pid {
		return false
	}
	if recorded.hasTimes && current.hasTimes {
		return recorded.created == current.created
	}
	if recorded.exe != "" && current.exe != "" {
		return strings.EqualFold(recorded.exe, current.exe)
	}
	return true
}
