package instances

import (
	"strings"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/options"
)

// tl2065 续段 A（scca）域钉：RemoteWindowSingleInstanceLock /
// RemoteWindowInstanceID 自 root remote_window.go 迁入（轻宿主注入形态）。
// 钉锁构造面：UniqueId 必须来自两参哈希（host|owner 排除面）、回调必须直通
// 注入方法值、且无 REASONIX_DEV 旁路（子窗口锁与主进程锁语义不同，必须始终
// 持有——root 侧端到端 = TestRemoteWindowHostKeyDistinguishesHosts）。
func TestRemoteWindowSingleInstanceLockWiring(t *testing.T) {
	t.Setenv("REASONIX_DEV", "1") // 子窗口锁不受 dev 旁路影响，仍必须返回锁
	invoked := 0
	lock := RemoteWindowSingleInstanceLock("host-key-a", "owner-1", func(options.SecondInstanceData) { invoked++ })
	if lock == nil {
		t.Fatal("remote window lock must never be nil (no REASONIX_DEV bypass on the child lock)")
	}
	if !strings.HasPrefix(lock.UniqueId, RemoteWindowInstanceIDPrefix) {
		t.Fatalf("UniqueId = %q, want prefix %q", lock.UniqueId, RemoteWindowInstanceIDPrefix)
	}
	if lock.UniqueId != RemoteWindowInstanceID("host-key-a", "owner-1") {
		t.Fatal("UniqueId must be the deterministic host|owner digest")
	}
	if lock.OnSecondInstanceLaunch == nil {
		t.Fatal("OnSecondInstanceLaunch must carry the injected callback")
	}
	lock.OnSecondInstanceLaunch(options.SecondInstanceData{})
	if invoked != 1 {
		t.Fatalf("callback invocations = %d, want 1 (direct pass-through)", invoked)
	}
	if RemoteWindowInstanceID("host-a", "owner") == RemoteWindowInstanceID("host-b", "owner") {
		t.Fatal("instance IDs collide across hosts")
	}
	if RemoteWindowInstanceID("host-a", "owner-1") == RemoteWindowInstanceID("host-a", "owner-2") {
		t.Fatal("a restarted Desktop must not adopt the previous owner's child window")
	}
}
