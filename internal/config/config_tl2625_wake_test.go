package config

import "testing"

// tl2625 ③：后台子代理完成/失败要唤醒主对话。唤醒开关缺省翻为开启
// （显式 wake_idle_session = false 仍是关闭回退），实现前实测红。
func TestTL2625WakeIdleSessionDefaultsOn(t *testing.T) {
	var cfg Config
	if !cfg.BackgroundJobWakeIdleSession() {
		t.Fatalf("wake_idle_session unset must default to true (tl2625), got false")
	}
	off := false
	cfg.Tools.BackgroundJobs.WakeIdleSession = &off
	if cfg.BackgroundJobWakeIdleSession() {
		t.Fatalf("explicit wake_idle_session=false must stay off")
	}
	on := true
	cfg.Tools.BackgroundJobs.WakeIdleSession = &on
	if !cfg.BackgroundJobWakeIdleSession() {
		t.Fatalf("explicit wake_idle_session=true must stay on")
	}
}
