package main

import (
	"testing"
	"time"
)

// tl2502 settings 双跑收敛（三台次冷启取证 3.0-5.7s 成对完成）：并发单飞合流。
// 破坏即红 = 无合流时在飞窗口内第二次 beginSettingsFlight 必然领新飞；
// 修复语义 = 必须合流同一 flight，完成后开新 flight（无陈旧缓存窗口）。

// 在飞窗口内的并发调用必须合流同一 flight，且只能读取 lead 发布的视图。
func TestSettingsFlightConcurrentCallersJoinOneBuild(t *testing.T) {
	a := &App{}
	lead, led := a.beginSettingsFlight()
	if !led {
		t.Fatal("first caller must lead the flight")
	}
	registered := make(chan *settingsBuildFlight, 4)
	results := make(chan SettingsView, 4)
	for i := 0; i < 4; i++ {
		go func() {
			f, led := a.beginSettingsFlight()
			if led {
				registered <- nil // 破坏即红形态：在飞窗口内领了新飞=无合流
				return
			}
			registered <- f
			<-f.done
			results <- f.view
		}()
	}
	for i := 0; i < 4; i++ {
		select {
		case f := <-registered:
			if f == nil {
				t.Fatal("a concurrent caller led its own build; want it to join the in-flight one")
			}
			if f != lead {
				t.Fatal("joiner got a different flight than the lead")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("joiner never registered")
		}
	}
	// 全部合流方已注册并阻塞在 done 上——发布 lead 视图。
	a.completeSettingsFlight(lead, SettingsView{DefaultModel: "m1"})
	for i := 0; i < 4; i++ {
		select {
		case v := <-results:
			if v.DefaultModel != "m1" {
				t.Fatalf("joiner view = %q, want the lead's published view", v.DefaultModel)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("joiner never received the published view")
		}
	}
}

// 完成后的调用必须领新 flight（零缓存、零陈旧窗口），新构建自己发布结果。
func TestSettingsFlightFreshBuildAfterCompletion(t *testing.T) {
	a := &App{}
	lead, led := a.beginSettingsFlight()
	if !led {
		t.Fatal("first caller must lead")
	}
	a.completeSettingsFlight(lead, SettingsView{DefaultModel: "m1"})
	next, led := a.beginSettingsFlight()
	if !led {
		t.Fatal("post-completion caller must lead a fresh flight; a cached join would serve stale state")
	}
	if next == lead {
		t.Fatal("fresh flight must be a new flight, not the completed one")
	}
	a.completeSettingsFlight(next, SettingsView{DefaultModel: "m2"})
	if next.view.DefaultModel != "m2" {
		t.Fatalf("fresh flight view = %q, want m2", next.view.DefaultModel)
	}
}

// 构建方 panic 形态：complete 以零值收口（named return 语义），合流方拿到
// 零值视图而不是永久挂起。
func TestSettingsFlightPanicPublishesZeroView(t *testing.T) {
	a := &App{}
	f, led := a.beginSettingsFlight()
	if !led {
		t.Fatal("first caller must lead")
	}
	a.completeSettingsFlight(f, SettingsView{})
	select {
	case <-f.done:
	case <-time.After(time.Second):
		t.Fatal("flight done never closed; joiners would hang")
	}
}
