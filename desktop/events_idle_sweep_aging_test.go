package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/config"
)

// tl2059 aging lane 验收测试。判据包纪律：全部走自造 fixture（t.TempDir 合成
// 会话），零真实会话文件接触；「破坏即红」对偶=同一 fixture 开关开/关两态
// 对照（关态必须零行为）。

// agingKnobs builds the config for one knob-matrix case.
func agingKnobs(mode string, capMB int64, scan, archive bool) *config.Config {
	return &config.Config{
		EventsAutoRotation:             mode,
		EventsRotationFactor:           3,
		EventsRotationCapMB:            capMB,
		ExperimentalEventsAgingScan:    scan,
		ExperimentalEventsAgingArchive: archive,
	}
}

// 验收④（配置纯函数）：aging 两级开关只在 auto+cap 主门之下生效；scan 关时
// archive 即使配置为 true 也强制关（观察档先行，动作档不得单独启用）。
func TestEventsIdleSweepFromConfigAging(t *testing.T) {
	if got := eventsIdleSweepFromConfig(agingKnobs("auto", 50, false, false)); got.agingScan || got.agingArchive {
		t.Fatalf("default config must keep both aging switches off: %+v", got)
	}
	if got := eventsIdleSweepFromConfig(agingKnobs("auto", 50, true, false)); !got.agingScan || got.agingArchive {
		t.Fatalf("scan-only config: agingScan=true agingArchive=false expected: %+v", got)
	}
	if got := eventsIdleSweepFromConfig(agingKnobs("auto", 50, true, true)); !got.agingScan || !got.agingArchive {
		t.Fatalf("scan+archive config: both on expected: %+v", got)
	}
	if got := eventsIdleSweepFromConfig(agingKnobs("auto", 50, false, true)); got.agingScan || got.agingArchive {
		t.Fatalf("archive without scan must coerce archive off (observation first): %+v", got)
	}
	if got := eventsIdleSweepFromConfig(agingKnobs("manual", 50, true, true)); got.enabled || got.agingScan || got.agingArchive {
		t.Fatalf("manual master gate must keep the whole sweep incl. aging off: %+v", got)
	}
	if got := eventsIdleSweepFromConfig(nil); got.enabled || got.agingScan || got.agingArchive {
		t.Fatalf("nil config reads all off: %+v", got)
	}
}

// 验收④（决策矩阵）：八道判定各守各的——总门/超cap/让位主sweep/忙/压缩地板/
// park/mark/archive。
func TestEventsAgingDecision(t *testing.T) {
	const mb = int64(1) << 20
	activity := int64(1790600000000)
	parked := &eventsIdleSweepPark{attemptSize: 60 * mb, activityAt: activity}
	cases := []struct {
		name          string
		scan, archive bool
		overCap       bool
		busy          bool
		floorOK       bool
		mainActed     bool
		size          int64
		park          *eventsIdleSweepPark
		lastAt        int64
		wantAction    string
		wantWhy       string
	}{
		{"switch off is zero behaviour", false, false, true, false, true, false, 100 * mb, nil, activity, "", "aging scan off"},
		{"under cap skipped", true, true, false, false, true, false, 40 * mb, nil, activity, "", "aging: under cap"},
		{"main sweep acted this tick defers", true, true, true, false, true, true, 100 * mb, nil, activity, "", "aging: main sweep acted this tick"},
		{"busy skipped", true, true, true, true, true, false, 100 * mb, nil, activity, "", "aging: session busy"},
		{"below compress floor skipped", true, true, true, false, false, false, 5 * mb, nil, activity, "", "aging: below compress floor"},
		{"parked: no regrowth no new activity", true, true, true, false, true, false, 60 * mb, parked, activity, "", "parked: awaiting regrowth or new activity"},
		{"re-arm: regrowth past 10%", true, true, true, false, true, false, 70 * mb, parked, activity, "archive", "aging archive due"},
		{"re-arm: new activity stamp", true, true, true, false, true, false, 60 * mb, parked, activity + 1, "archive", "aging archive due"},
		{"scan on archive off = mark", true, false, true, false, true, false, 100 * mb, nil, activity, "mark", "aging candidate (mark only)"},
		{"both on = archive", true, true, true, false, true, false, 100 * mb, nil, activity, "archive", "aging archive due"},
	}
	for _, tc := range cases {
		action, why := eventsAgingDecision(tc.scan, tc.archive, tc.overCap, tc.busy, tc.floorOK, tc.mainActed, tc.size, tc.park, tc.lastAt)
		if action != tc.wantAction || why != tc.wantWhy {
			t.Fatalf("%s: got (%q, %q), want (%q, %q)", tc.name, action, why, tc.wantAction, tc.wantWhy)
		}
	}
}

// 验收④（观察档 pass）：scan 开、archive 关——命中只打点标记（结果行 + park
// 落账），注入的压缩动作一次都不许被调（越权即红）；未超 cap 的候选（年龄
// 过滤在收集层，pass 层用未超 cap 形态代表「不该进」）不产生任何行。
func TestEventsAgingLanePassMarkOnly(t *testing.T) {
	const mb = int64(1) << 20
	activity := int64(1790600000000)
	cands := []eventsIdleSweepCandidate{
		{Path: "old-a.jsonl", EventsBytes: 60 * mb, LiveBytes: 60 * mb, LastActivityAt: activity},
		{Path: "old-b.jsonl", EventsBytes: 55 * mb, LiveBytes: 55 * mb, LastActivityAt: activity},
		{Path: "under-cap.jsonl", EventsBytes: 40 * mb, LiveBytes: 40 * mb, LastActivityAt: activity},
	}
	knobs := eventsIdleSweepConfig{enabled: true, factor: 3, capMB: 50, agingScan: true}
	park := map[string]eventsIdleSweepPark{}
	compress := func(path string) (int64, int64, error) {
		t.Fatalf("archive action must never run in mark-only mode, asked for %s", path)
		return 0, 0, nil
	}
	results := runEventsAgingLanePass(cands, knobs, park, compress, nil)
	if len(results) != 2 {
		t.Fatalf("mark-only pass must produce exactly the 2 over-cap marks, got %d rows: %+v", len(results), results)
	}
	for _, res := range results {
		if res.Error != "aging candidate (mark only)" || !res.Skipped {
			t.Fatalf("mark row shape wrong: %+v", res)
		}
	}
	if len(park) != 2 {
		t.Fatalf("marks must park to avoid 30-min log spam: %+v", park)
	}
	if _, ok := park["under-cap.jsonl"]; ok {
		t.Fatalf("under-cap.jsonl must not be marked or parked: %+v", park)
	}
}

// 验收④（动作档 pass + 预算）：双开——命中走注入压缩，每 tick 至多
// eventsAgingMaxPerPass 件；成功落 park（落地尺寸+活动戳）；预算外顺延下 tick。
func TestEventsAgingLanePassArchiveBudgetAndPark(t *testing.T) {
	const mb = int64(1) << 20
	activity := int64(1790600000000)
	cands := []eventsIdleSweepCandidate{
		{Path: "a.jsonl", EventsBytes: 100 * mb, LiveBytes: 100 * mb, LastActivityAt: activity},
		{Path: "b.jsonl", EventsBytes: 90 * mb, LiveBytes: 90 * mb, LastActivityAt: activity},
		{Path: "c.jsonl", EventsBytes: 80 * mb, LiveBytes: 80 * mb, LastActivityAt: activity},
	}
	knobs := eventsIdleSweepConfig{enabled: true, factor: 3, capMB: 50, agingScan: true, agingArchive: true}
	park := map[string]eventsIdleSweepPark{}
	asked := []string{}
	compress := func(path string) (int64, int64, error) {
		asked = append(asked, path)
		return 100 * mb, 6 * mb, nil
	}
	results := runEventsAgingLanePass(cands, knobs, park, compress, nil)
	if len(asked) != eventsAgingMaxPerPass {
		t.Fatalf("archive budget is %d per pass, asked %d: %v", eventsAgingMaxPerPass, len(asked), asked)
	}
	archived := 0
	for _, res := range results {
		if !res.Skipped && res.Error == "" {
			archived++
			if res.Freed != 94*mb {
				t.Fatalf("archive row freed = %d, want 94MB: %+v", res.Freed, res)
			}
		}
	}
	if archived != eventsAgingMaxPerPass {
		t.Fatalf("want %d archived rows, got %d: %+v", eventsAgingMaxPerPass, archived, results)
	}
	for _, path := range asked {
		p, ok := park[path]
		if !ok || p.attemptSize != 6*mb || p.activityAt != activity {
			t.Fatalf("park must record landed size + activity for %s: %+v", path, p)
		}
	}
	// 预算外第三件：顺延桶，不落 park（下 tick 重判）。
	deferred := 0
	for _, res := range results {
		if res.Error == "aging archive budget (next tick)" {
			deferred++
			if _, ok := park[res.Path]; ok {
				t.Fatalf("budget-deferred session must not park: %+v", park)
			}
		}
	}
	if deferred != 1 {
		t.Fatalf("third candidate must defer to next tick, got %d deferred rows: %+v", deferred, results)
	}
}

// 验收④（破坏即红对偶·关态零行为）：同一 fixture，agingScan 关——pass 零
// 结果、零 park、压缩一次不被调。若未来有人把 lane 接成无视开关，此测试红。
func TestEventsAgingLanePassSwitchOffZeroBehavior(t *testing.T) {
	const mb = int64(1) << 20
	activity := int64(1790600000000)
	cands := []eventsIdleSweepCandidate{
		{Path: "old.jsonl", EventsBytes: 100 * mb, LiveBytes: 100 * mb, LastActivityAt: activity},
	}
	for _, knobs := range []eventsIdleSweepConfig{
		{enabled: true, factor: 3, capMB: 50},                     // aging 全关（默认态）
		{enabled: true, factor: 3, capMB: 50, agingArchive: true}, // 仅 archive 键（被 scan 门压住）
	} {
		park := map[string]eventsIdleSweepPark{}
		compress := func(path string) (int64, int64, error) {
			return 0, 0, errors.New("compress must not be called when the lane is off")
		}
		results := runEventsAgingLanePass(cands, knobs, park, compress, nil)
		if len(results) != 0 {
			t.Fatalf("knobs %+v: lane off must produce zero rows, got %+v", knobs, results)
		}
		if len(park) != 0 {
			t.Fatalf("knobs %+v: lane off must not park: %+v", knobs, park)
		}
	}
}

// 验收④（主 sweep 让位）：mainActed 命中的会话本 tick 让位，不叠动作。
func TestEventsAgingLanePassDefersToMainSweep(t *testing.T) {
	const mb = int64(1) << 20
	activity := int64(1790600000000)
	cands := []eventsIdleSweepCandidate{
		{Path: "just-compacted.jsonl", EventsBytes: 100 * mb, LiveBytes: 100 * mb, LastActivityAt: activity},
	}
	knobs := eventsIdleSweepConfig{enabled: true, factor: 3, capMB: 50, agingScan: true, agingArchive: true}
	park := map[string]eventsIdleSweepPark{}
	compress := func(path string) (int64, int64, error) {
		t.Fatalf("lane must defer to the main sweep's fresh action, asked for %s", path)
		return 0, 0, nil
	}
	results := runEventsAgingLanePass(cands, knobs, park, compress, map[string]bool{"just-compacted.jsonl": true})
	if len(results) != 1 || results[0].Error != "aging: main sweep acted this tick" {
		t.Fatalf("main-acted session must defer one tick: %+v", results)
	}
	if len(park) != 0 {
		t.Fatalf("deferred session must not park: %+v", park)
	}
}

// 验收④（子目录盲区修复）：fixture 树——顶层老会话 + 子目录老会话 + 年轻
// 会话。收集器必须收两个老的（含子目录=盲区形态），排除年轻的；busy 注入
// 生效。
func TestEventsAgingCollectDirIncludesSubdirs(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-31 * 24 * time.Hour)
	mkSession := func(rel string, modTime time.Time) {
		base := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
			t.Fatal(err)
		}
		transcript := base + ".jsonl"
		if err := os.WriteFile(transcript, []byte("{\"turn\":1}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		events := base + ".events.jsonl"
		if err := os.WriteFile(events, []byte("{\"event\":1}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{transcript, events} {
			if err := os.Chtimes(p, modTime, modTime); err != nil {
				t.Fatal(err)
			}
		}
	}
	mkSession("old-top", old)
	mkSession("sub/old-nested", old)
	mkSession("young", now)

	var got []eventsIdleSweepCandidate
	eventsAgingCollectDir(dir, eventsAgingMaxWalkDepth, now, nil, &got)
	paths := map[string]int64{}
	for _, c := range got {
		paths[c.Path] = c.EventsBytes
	}
	if len(got) != 2 {
		t.Fatalf("want exactly the two stale candidates (top + subdir), got %+v", got)
	}
	for _, want := range []string{filepath.Join(dir, "old-top.jsonl"), filepath.Join(dir, "sub", "old-nested.jsonl")} {
		if _, ok := paths[want]; !ok {
			t.Fatalf("missing candidate %s in %+v", want, paths)
		}
		if paths[want] <= 0 {
			t.Fatalf("events size must be read for %s", want)
		}
	}

	// busy 注入生效：busyFor 恒真 ⇒ 两个候选都标 busy。
	var gotBusy []eventsIdleSweepCandidate
	eventsAgingCollectDir(dir, eventsAgingMaxWalkDepth, now, func(string, time.Time) bool { return true }, &gotBusy)
	for _, c := range gotBusy {
		if !c.Busy {
			t.Fatalf("injected busy mark lost for %s", c.Path)
		}
	}

	// 深度防线：depth=0 不进子目录。
	var gotShallow []eventsIdleSweepCandidate
	eventsAgingCollectDir(dir, 0, now, nil, &gotShallow)
	if len(gotShallow) != 1 {
		t.Fatalf("depth 0 must skip the subdir, got %+v", gotShallow)
	}
}
