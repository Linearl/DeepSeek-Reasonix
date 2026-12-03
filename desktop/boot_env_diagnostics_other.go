//go:build !windows

package main

// tl1977 steer① 的非 Windows 桩：桌面诊断行的真实数据源只在 Windows 上有
// （映射盘/Defender/GlobalMemoryStatusEx 都是 Win32 面）。非 Windows 平台
// 收集器照常工作，只是三路探测器如实报 unavailable——行在、读数诚实，
// 绝不静默丢行（resource_snapshot_windows.go 的权限姿态同款）。

func bootEnvEnumerateDrivesRaw() []bootEnvDiagDrive {
	return nil
}

func bootEnvDriveNeedsProbe(kind string) bool {
	return false
}

func bootEnvDriveProbeRaw(letter string) error {
	return nil
}

func bootEnvDefenderProbeRaw() string {
	return "unavailable(platform)"
}

func bootEnvMemoryProbeRaw() bootEnvDiagMemory {
	return bootEnvDiagMemory{}
}
