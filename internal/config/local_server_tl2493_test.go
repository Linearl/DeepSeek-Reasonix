package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// tl2493：「本地服务」入口常显——入口可见性开关 experimental_local_server
// 整键消亡的退役钉（宪法 D13 判据一）：键消亡 + deprecated 承接 + 三表清账，
// 任一面回潮即红。本键只管入口可见性，网关/ACP/CDP 各有真实开关。

// TestLocalServerKeyExtinct pins 键消亡：Config 树上不再存在
// experimental_local_server 定义，渲染面也不再输出该键。
func TestLocalServerKeyExtinct(t *testing.T) {
	if _, ok := reflect.TypeFor[DesktopConfig]().FieldByName("ExperimentalLocalServer"); ok {
		t.Fatal("ExperimentalLocalServer must be gone from the desktop prefs struct (tl2493 入口常显退役)")
	}
	if out := RenderTOML(Default()); strings.Contains(out, "experimental_local_server") {
		t.Fatalf("render face must not emit the retired key:\n%s", indexOfLine(out, "experimental_local_server"))
	}
}

// TestLocalServerLegacyKeyWarned pins deprecated 承接：存量手写键
// desktop.experimental_local_server 必须落在 deprecatedConfigKeys 清单。
func TestLocalServerLegacyKeyWarned(t *testing.T) {
	reason, ok := deprecatedConfigKeys["desktop.experimental_local_server"]
	if !ok {
		t.Fatal("desktop.experimental_local_server must carry a config_key_warn entry (存量手写键承接)")
	}
	if !strings.Contains(reason, "tl2493") {
		t.Fatalf("warn reason must name the retirement task: %s", reason)
	}
}

// TestLocalServerLegacyValueNeverWritesRealSwitches pins「旧值不得写入任何
// 真实开关」：带旧键的 config 正常加载，网关/ACP/CDP 真实开关读数与缺省一致。
func TestLocalServerLegacyValueNeverWritesRealSwitches(t *testing.T) {
	for _, flag := range []string{"true", "false"} {
		var got Config
		body := "[desktop]\nexperimental_local_server = " + flag + "\n"
		if _, err := toml.Decode(body, &got); err != nil {
			t.Fatalf("手写 %s 残留的 config 必须正常加载（deprecated 承接，WARN 可见不阻断）: %v", flag, err)
		}
		def := Default()
		if got.Desktop.ExperimentalACPListen != def.Desktop.ExperimentalACPListen {
			t.Fatalf("legacy experimental_local_server=%s must not touch experimental_acp_listen", flag)
		}
		if got.Desktop.ExperimentalCDPDebugPort != def.Desktop.ExperimentalCDPDebugPort {
			t.Fatalf("legacy experimental_local_server=%s must not touch experimental_cdp_debug_port", flag)
		}
		if got.Desktop.ACPListenPort != def.Desktop.ACPListenPort || got.Desktop.CDPDebugPort != def.Desktop.CDPDebugPort {
			t.Fatalf("legacy experimental_local_server=%s must not touch the port family keys", flag)
		}
	}
}

// TestLocalServerLedgersCleared pins 三表对账：表A 不再收 localServer 条目、
// 批量 setter 注册表不再有 localServer 面（键消亡清账）。
func TestLocalServerLedgersCleared(t *testing.T) {
	for i := range labFeatureTiers {
		for _, k := range labFeatureTiers[i].renderKeys {
			if k == "experimental_local_server" {
				t.Fatal("labFeatureTiers must drop the localServer entry (键消亡清账)")
			}
		}
		if labFeatureTiers[i].id == "localServer" {
			t.Fatal("labFeatureTiers must drop the localServer id (键消亡清账)")
		}
	}
	if _, bulkable := labBulkSetters["localServer"]; bulkable {
		t.Fatal("labBulkSetters must drop the localServer entry (入口不是可批量开关)")
	}
}
