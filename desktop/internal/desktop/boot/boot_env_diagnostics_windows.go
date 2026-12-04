//go:build windows

package boot

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// tl1977 steer① 的 Windows 探测器：全部只读、本地、毫秒级——
//   - 盘枚举：GetLogicalDrives + GetDriveTypeW（不触碰网络）；
//   - 映射盘 UNC：注册表 HKCU\Network\<letter>\RemotePath（持久映射表，
//     断连的盘照样读得到目标，不发起 SMB 连接）；
//   - 可达性：GetDiskFreeSpaceEx（死盘会阻塞——上界由收集器的共享窗口执行，
//     本函数自身不带超时，见 boot_env_diagnostics.go 编排纪律）；
//   - Defender：SCM 查 WinDefend 服务态 + 策略键 DisableAntiSpyware/DisableAntiVirus
//     （本机 20261203 实测 WinDefend=Stopped、RTP=False，第三方接管——服务态
//     是这里能拿到的最诚实的「实时保护状态」代理读数）；
//   - 内存/页面文件：GlobalMemoryStatusEx（任务管理器同源；TotalPageFile/
//     AvailPageFile 即 commit 上限与余量——20261203 的 OOM 正是 commit 撞顶）。

func bootEnvEnumerateDrivesRaw() []bootEnvDiagDrive {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []bootEnvDiagDrive
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		letter := string(rune('A'+i)) + ":"
		drive := bootEnvDiagDrive{
			Letter: letter,
			Kind:   bootEnvDriveKindName(windows.GetDriveType(windows.StringToUTF16Ptr(letter + `\`))),
		}
		if drive.Kind == "remote" {
			drive.RemotePath = bootEnvMappedRemotePath(letter)
		}
		out = append(out, drive)
	}
	return out
}

func bootEnvDriveKindName(t uint32) string {
	switch t {
	case windows.DRIVE_REMOVABLE:
		return "removable"
	case windows.DRIVE_FIXED:
		return "fixed"
	case windows.DRIVE_REMOTE:
		return "remote"
	case windows.DRIVE_CDROM:
		return "cdrom"
	case windows.DRIVE_RAMDISK:
		return "ramdisk"
	case windows.DRIVE_NO_ROOT_DIR:
		return "no_root_dir"
	default:
		return "unknown"
	}
}

// bootEnvMappedRemotePath reads the persistent mapping's UNC target from
// HKCU\Network — pure registry, works for a disconnected mapping, never
// touches the network itself.
func bootEnvMappedRemotePath(letter string) string {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Network\`+strings.TrimSuffix(letter, ":"), registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	path, _, err := key.GetStringValue("RemotePath")
	if err != nil {
		return ""
	}
	return path
}

// bootEnvDriveNeedsProbe reports which kinds get a reachability probe: remote
// mappings (the documented slow-boot suspect) and anything Windows could not
// classify. Fixed local drives cost the boot nothing and are listed unprobed.
func bootEnvDriveNeedsProbe(kind string) bool {
	return kind == "remote" || kind == "unknown" || kind == "no_root_dir"
}

func bootEnvDriveProbeRaw(letter string) error {
	root, err := windows.UTF16PtrFromString(letter + `\`)
	if err != nil {
		return err
	}
	var freeToCaller, totalBytes, totalFree uint64
	return windows.GetDiskFreeSpaceEx(root, &freeToCaller, &totalBytes, &totalFree)
}

// bootEnvDefenderProbeRaw answers the Defender real-time protection state
// from the service control manager (WinDefend RUNNING = the Defender engine
// is up) plus the disable-policy keys when present.
func bootEnvDefenderProbeRaw() string {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return "unknown(scm_open_failed)"
	}
	defer windows.CloseServiceHandle(scm)
	name, err := windows.UTF16PtrFromString("WinDefend")
	if err != nil {
		return "unknown"
	}
	svc, err := windows.OpenService(scm, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return "not_installed"
	}
	defer windows.CloseServiceHandle(svc)
	var status windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(svc, &status); err != nil {
		return "unknown(query_failed)"
	}
	state := "unknown"
	switch status.CurrentState {
	case windows.SERVICE_RUNNING:
		state = "running"
	case windows.SERVICE_STOPPED:
		state = "stopped"
	case windows.SERVICE_START_PENDING:
		state = "start_pending"
	case windows.SERVICE_STOP_PENDING:
		state = "stop_pending"
	}
	if bootEnvDefenderPolicyDisabled() {
		state += " policy_disable_key_present"
	}
	return state
}

// bootEnvDefenderPolicyDisabled checks the Defender disable-policy keys
// (best effort: absent keys = policy not forcing it off).
func bootEnvDefenderPolicyDisabled() bool {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Policies\Microsoft\Windows Defender`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	for _, name := range []string{"DisableAntiSpyware", "DisableAntiVirus"} {
		val, _, err := key.GetIntegerValue(name)
		if err == nil && val == 1 {
			return true
		}
	}
	return false
}

// bootEnv 私有 Win32 内存探针（MEMORYSTATUSEX + GlobalMemoryStatusEx）。
// 与 resource_snapshot_windows.go 的同名绑定是各自包内的私有副本——boot 域
// 只读内存负载一个字段，不值得为此引 resource 包依赖；后续两包若合并再归并。
type bootEnvMemoryStatusEx struct {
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

var bootEnvProcGlobalMemoryStatusEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

func bootEnvMemoryProbeRaw() bootEnvDiagMemory {
	var status bootEnvMemoryStatusEx
	status.DWLength = uint32(unsafe.Sizeof(status))
	if ok, _, _ := bootEnvProcGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&status))); ok == 0 {
		return bootEnvDiagMemory{}
	}
	return bootEnvDiagMemory{
		OK:             true,
		LoadPct:        status.DWMemoryLoad,
		PhysTotalBytes: status.ULLTotalPhys,
		PhysAvailBytes: status.ULLAvailPhys,
		PageTotalBytes: status.ULLTotalPageFile,
		PageAvailBytes: status.ULLAvailPageFile,
	}
}
