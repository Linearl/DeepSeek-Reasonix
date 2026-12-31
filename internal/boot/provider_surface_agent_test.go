package boot

import (
	"testing"
)

// tl2623 验收 A1：provider request 直接可见 agent schema（一等委派入口），
// 且隐藏的 task/read_only_task 面保持原状（第 7 条兼容——不因新入口变宽）。
func TestBootRequestCarriesFirstClassAgentTool(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)
	writeFile(t, dir, "reasonix.toml", `
default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`)
	req := firstTokenProfileRequest(t, "economy")
	if !requestHasTool(req, "agent") {
		t.Fatalf("first request must carry the first-class agent tool; tools=%v", toolSchemaNames(req.Tools))
	}
	if requestHasTool(req, "task") {
		t.Fatalf("hidden task tool must stay off the provider surface (compat face unchanged); tools=%v", toolSchemaNames(req.Tools))
	}
	if requestHasTool(req, "read_only_task") {
		t.Fatalf("hidden read_only_task must stay off the provider surface (compat face unchanged); tools=%v", toolSchemaNames(req.Tools))
	}
	if !requestHasTool(req, "use_capability") {
		t.Fatalf("sanity: use_capability must stay on the unified surface; tools=%v", toolSchemaNames(req.Tools))
	}
	if !requestToolSchemaContains(req, "agent", "agent_type") {
		t.Fatal("agent schema must carry the agent_type parameter")
	}
	if !requestToolSchemaContains(req, "agent", "run_in_background") {
		t.Fatal("agent schema must carry the run_in_background parameter")
	}
}
