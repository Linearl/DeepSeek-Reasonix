package config

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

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

func TestTL2625WakeConfigRoundTrip(t *testing.T) {
	on, off := true, false
	for _, value := range []*bool{nil, &on, &off} {
		cfg := Default()
		cfg.Tools.BackgroundJobs.WakeIdleSession = value
		want := value == nil || *value
		for name, rendered := range map[string]string{"full": RenderTOML(cfg), "delta": RenderTOMLProjectDelta(cfg)} {
			var decoded Config
			if _, err := toml.Decode(rendered, &decoded); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got := decoded.BackgroundJobWakeIdleSession(); got != want {
				t.Fatalf("%s: wake after round trip = %v, want %v", name, got, want)
			}
			if written := strings.Contains(rendered, "wake_idle_session = "); written != (name == "full" || !want) {
				t.Fatalf("%s: unexpected wake_idle_session presence %v for effective value %v", name, written, want)
			}
		}
	}
}
