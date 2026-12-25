package serve

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"reasonix/internal/injectionvisibility"
)

// tl2508：注入可见性 SSOT 下发端点。GC 与桌面读同一份 rules.json——本文件钉
// 「端点输出 == SSOT 权威值」与「三类代表注入 action 一致」这一双端契约面；
// 桌面行为一致性由 agent 包锚点钉测试与 desktop history 门测试钉死。

func TestInjectionVisibilityEndpointMirrorsCanonical(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/injection-visibility", nil)
	s.injectionVisibility(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /injection-visibility = %d, want 200", rec.Code)
	}
	var got injectionVisibilityResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Protocol != serveProtocolVersion {
		t.Fatalf("protocol = %d, want %d", got.Protocol, serveProtocolVersion)
	}
	if got.Checksum != injectionvisibility.CanonicalChecksum() {
		t.Fatalf("checksum = %q, want canonical %q", got.Checksum, injectionvisibility.CanonicalChecksum())
	}
	want := injectionvisibility.Default().Injections
	if len(got.Injections) != len(want) {
		t.Fatalf("injections count = %d, want %d", len(got.Injections), len(want))
	}
	for i := range want {
		if got.Injections[i].ID != want[i].ID || got.Injections[i].Action != want[i].Action ||
			!slices.Equal(got.Injections[i].Leads, want[i].Leads) ||
			!slices.Equal(got.Injections[i].Tags, want[i].Tags) ||
			!slices.Equal(got.Injections[i].Codes, want[i].Codes) {
			t.Fatalf("injection %d drifted from canonical: %+v vs %+v", i, got.Injections[i], want[i])
		}
	}
}

// 双端一致性用例（验收③）：GC 从端点读到的三类代表注入 action，与桌面
// 消费的同一规则取值完全一致（同源=端点直接回 Default()，本测试防止将来
// 有人让端点改读第二来源）。
func TestInjectionVisibilityEndpointThreeClassContract(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/injection-visibility", nil)
	s.injectionVisibility(rec, req)

	var got injectionVisibilityResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	actions := map[string]injectionvisibility.Action{}
	for _, inj := range got.Injections {
		actions[inj.ID] = inj.Action
	}
	if actions[injectionvisibility.IDCompactionBriefing] != injectionvisibility.ActionHidden {
		t.Fatalf("GC-visible compaction_briefing = %q, want hidden", actions[injectionvisibility.IDCompactionBriefing])
	}
	if actions[injectionvisibility.IDHostGuidance] != injectionvisibility.ActionFolded {
		t.Fatalf("GC-visible host_guidance = %q, want folded", actions[injectionvisibility.IDHostGuidance])
	}
	if actions[injectionvisibility.IDSteer] != injectionvisibility.ActionVisible {
		t.Fatalf("GC-visible steer = %q, want visible", actions[injectionvisibility.IDSteer])
	}
}
