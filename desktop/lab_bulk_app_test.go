package main

import (
	"slices"
	"testing"

	"reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/config"
)

// 任务 1006 桌面绑定层验收：
// ② 重启语义 —— 计划与执行回执都 NeedsRestart=true（配置已写入、下次启动
//    生效；task 987「需重启明示」由该字段驱动前端弹窗文案）；
// ③ 护栏投影 —— StableInScope / SkippedStable 原样透传（当前占位下均为空，
//    1005 合入后无需改本层）；
// ④ 非法 scope 拒绝（不静默落空集）。

func TestLabBulkPlanViewProjection(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := &App{registry: desktopremote.NewRegistry()}

	v, err := app.LabBulkPlan("optional", true)
	if err != nil {
		t.Fatalf("LabBulkPlan(optional): %v", err)
	}
	if v.Scope != "optional" || !v.On {
		t.Fatalf("view must echo scope/on, got %+v", v)
	}
	if !v.NeedsRestart {
		t.Fatalf("plan view must carry NeedsRestart=true (987 需重启明示)")
	}
	if v.Applied != nil {
		t.Fatalf("preview must not carry applied list, got %v", v.Applied)
	}
	if len(v.Targets) == 0 {
		t.Fatalf("optional scope should have bulkable targets under placeholder registry")
	}
	// 空集字段序列化为 [] 而非 null（前端免判空）。
	if v.StableInScope == nil || v.SkippedStable == nil || v.Skipped == nil {
		t.Fatalf("empty slices must project as [], got %+v", v)
	}

	if _, err := app.LabBulkPlan("all", true); err == nil {
		t.Fatalf("scope 'all' must be rejected at the binding layer")
	}
	if _, err := app.LabBulkApply("unstable", false); err == nil {
		t.Fatalf("scope 'unstable' must be rejected at the binding layer")
	}
}

func TestLabBulkApplyWritesUserConfig(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := &App{registry: desktopremote.NewRegistry()}

	v, err := app.LabBulkApply("recommended", true)
	if err != nil {
		t.Fatalf("LabBulkApply(recommended/on): %v", err)
	}
	if len(v.Applied) == 0 || len(v.Applied) != len(v.Targets) {
		t.Fatalf("applied must cover every target, got applied=%v targets=%v", v.Applied, v.Targets)
	}
	if !v.NeedsRestart {
		t.Fatalf("apply receipt must carry NeedsRestart=true (稍后重启=下次启动生效)")
	}

	// 落盘核验：配置文件真的写了（不是只在内存态）。
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	// tl2053 B3：session_wall 落盘断言随撤开关退役（图墙恒开）——落盘证人改
	// todoSidebar（同为推荐档批量写键）。
	if !cfg.Desktop.ExperimentalTodoSidebar {
		t.Fatalf("recommended/on must persist todo_sidebar, got %v", cfg.Desktop.ExperimentalTodoSidebar)
	}
	// tl1741：session_collab/collab_hub 落盘断言随撤开关退役（键不存在）。

	// 反向关。
	vOff, err := app.LabBulkApply("recommended", false)
	if err != nil {
		t.Fatalf("LabBulkApply(recommended/off): %v", err)
	}
	cfg, err = config.Load()
	if err != nil {
		t.Fatalf("reload config after off: %v", err)
	}
	if cfg.Desktop.ExperimentalTodoSidebar {
		t.Fatal("recommended/off must persist todo_sidebar=false")
	}
	if len(vOff.SkippedStable) != 0 {
		t.Fatalf("recommended/off must have no skippedStable after tl1741, got %v", vOff.SkippedStable)
	}
	// tl2448：sessionCollab 仅登记两个子键，主开关已退役，批量开关均须明示跳过原因。
	for _, receipt := range []LabBulkPlanView{v, vOff} {
		for _, id := range []string{"sessionCollab", "collabHub"} {
			if slices.Contains(receipt.Targets, id) || slices.Contains(receipt.Applied, id) ||
				slices.Contains(receipt.StableInScope, id) || slices.Contains(receipt.SkippedStable, id) {
				t.Fatalf("recommended on=%v: %s must not participate in bulk writes, got %+v", receipt.On, id, receipt)
			}
		}
		count := 0
		for _, s := range receipt.Skipped {
			switch s.ID {
			case "collabHub":
				t.Fatalf("recommended on=%v: retired collabHub must not appear in skipped", receipt.On)
			case "sessionCollab":
				count++
				if s.Reason != config.LabBulkSkipNoSetter {
					t.Fatalf("recommended on=%v: sessionCollab skip reason = %q, want %q", receipt.On, s.Reason, config.LabBulkSkipNoSetter)
				}
			}
		}
		if count != 1 {
			t.Fatalf("recommended on=%v: sessionCollab skip count = %d, want 1", receipt.On, count)
		}
	}
}
