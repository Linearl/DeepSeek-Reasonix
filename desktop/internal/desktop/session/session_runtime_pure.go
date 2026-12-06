package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
)

// session_runtime_pure.go — 运行时注册表的纯函数面（tl2011 波5 R4 迁移自根
// session_runtime.go；分层归属=域服务）。19 个 Locked App 方法是 App 私有
// 注册表（runtimeByID/runtimeBySessionKey，未下沉 appstate）的编排=宿主面，
// 留 main（锁获取点留 main 铁律；注册表下沉候 G 批/拍板）；本件迁出其上的
// 纯函数（ID 生成/issue 克隆与错误映射/同进程租约判读/ready 通道关闭）。
// main 侧经根垫片零改动续用。

func NewSessionRuntimeID(prefix string) string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err == nil {
		return prefix + "_" + hex.EncodeToString(b[:])
	}
	return prefix + "_" + time.Now().UTC().Format("20060102150405.000000000")
}

func CloneSessionRuntimeIssue(issue *tabcore.SessionRuntimeIssue) *tabcore.SessionRuntimeIssue {
	if issue == nil {
		return nil
	}
	copy := *issue
	return &copy
}

func SessionRuntimeIssueForError(err error) *tabcore.SessionRuntimeIssue {
	if err == nil {
		return nil
	}
	issue := &tabcore.SessionRuntimeIssue{
		Code:      "startup_failed",
		Message:   callUserFacingSessionLeaseError(err),
		Retryable: false,
	}
	if !errors.Is(err, agent.ErrSessionLeaseHeld) {
		return issue
	}
	issue.Code = "session_lease_held"
	issue.Retryable = true
	var leaseErr *agent.SessionLeaseError
	if errors.As(err, &leaseErr) && leaseErr != nil && leaseErr.Info != nil {
		issue.HolderPID = leaseErr.Info.PID
		issue.HolderHost = strings.TrimSpace(leaseErr.Info.Hostname)
		if !leaseErr.Info.AcquiredAt.IsZero() {
			issue.AcquiredAt = leaseErr.Info.AcquiredAt.UTC().Format(time.RFC3339)
		}
	}
	return issue
}

func SameCurrentProcessLease(err error) bool {
	var leaseErr *agent.SessionLeaseError
	if !errors.As(err, &leaseErr) || leaseErr == nil || leaseErr.Info == nil {
		return false
	}
	if leaseErr.Info.PID != os.Getpid() || leaseErr.Info.WriterID != agent.SessionWriterID() {
		return false
	}
	host, _ := os.Hostname()
	return strings.TrimSpace(leaseErr.Info.Hostname) == strings.TrimSpace(host)
}

func CloseRuntimeReadyChannel(rt *tabcore.DesktopSessionRuntime) {
	if rt == nil || rt.ReadyCh == nil {
		return
	}
	close(rt.ReadyCh)
	rt.ReadyCh = nil
}

// ── 宿主侧 hook（main init 装配；nil=降级返回原始错误文本）──

// userFacingSessionLeaseErrorFn：app_lease.go 租约错误用户文案面（F1 批锚定）。
var userFacingSessionLeaseErrorFn func(setting string, err error) error

func callUserFacingSessionLeaseError(err error) string {
	if userFacingSessionLeaseErrorFn == nil {
		if err != nil {
			return err.Error()
		}
		return ""
	}
	return userFacingSessionLeaseErrorFn("", err).Error()
}

// SetUserFacingSessionLeaseErrorFn main init 装配入口。
func SetUserFacingSessionLeaseErrorFn(fn func(setting string, err error) error) {
	userFacingSessionLeaseErrorFn = fn
}
