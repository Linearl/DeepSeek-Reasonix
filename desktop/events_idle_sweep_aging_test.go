package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/config"
)

// tl2059/tl2279 aging lane 验收测试。判据包纪律：全部走自造 fixture（t.TempDir
// 合成会话），零真实会话文件接触；「破坏即红」对偶=判据命中必须归档（转正态
// 不归档即红）+主门关态必须零行为（off/manual 仍零越权，task 333）。
//
// tl2279 转正：agingScan/agingArchive 两级开关已删——lane 随主 sweep tick 恒跑
// （挂 auto+cap 主门之下），命中判据即动作；原 mark-only 观察档与「开关关零
// 行为」用例随开关退役，主门关态零行为用例承接破坏即红对偶。

// agingKnobs builds the config for one knob-matrix case（转正后只剩主门判据：
// 模式+cap；aging 不再有独立键）。
func agingKnobs(mode string, capMB int64) *config.Config {
	return &config.Config{
		EventsAutoRotation:   mode,
		EventsRotationFactor: 3,
		EventsRotationCapMB:  capMB,
	}
}

// 验收④（配置纯函数·转正形态）：aging lane 无独立开关——挂 auto+cap 主门
// 之下随 tick 恒跑；off/manual/无 cap 全部零行为（主门不越权，task 333 纪律
// 不变）。config 上已无 aging 键可翻（struct 字段随 tl2279 删除）。
func TestEventsIdleSweepFromConfigAging(t *testing.T) {
	auto := eventsIdleSweepFromConfig(agingKnobs("auto", 50))
	if !auto.enabled || auto.capMB != 50 {
		t.Fatalf("auto+cap must enable the sweep the aging lane rides on: %+v", auto)
	}
	for name, knobs := range map[string]eventsIdleSweepConfig{
		"manual": eventsIdleSweepFromConfig(agingKnobs("manual", 50)),
		"off":    eventsIdleSweepFromConfig(agingKnobs("off", 50)),
		"no cap": eventsIdleSweepFromConfig(agingKnobs("auto", 0)),
		"nil":    eventsIdleSweepFromConfig(nil),
	} {
		if knobs.enabled {
			t.Fatalf("%s master gate must keep the whole sweep incl. aging off: %+v", name, knobs)
		}
	}
}

// 验收④（决策矩阵）：七道判定各守各的——超cap/让位主sweep/忙/压缩地板/park/
// archive。tl2279：scan/archive 两参随开关删除；判据命中即 "archive"（转正
// 破坏即红：命中却返回非动作=红）。
func TestEventsAgingDecision(t *testing.T) {
	const mb = int64(1) << 20
	activity := int64(1790600000000)
	parked := &eventsIdleSweepPark{attemptSize: 60 * mb, activityAt: activity}
	cases := []struct {
		name       string
		overCap    bool
		busy       bool
		floorOK    bool
		mainActed  bool
		size       int64
		park       *eventsIdleSweepPark
		lastAt     int64
		wantAction string
		wantWhy    string
	}{
		{"under cap skipped", false, false, true, false, 40 * mb, nil, activity, "", "aging: under cap"},
		{"main sweep acted this tick defers", true, false, true, true, 100 * mb, nil, activity, "", "aging: main sweep acted this tick"},
		{"busy skipped", true, true, true, false, 100 * mb, nil, activity, "", "aging: session busy"},
		{"below compress floor skipped", true, false, false, false, 5 * mb, nil, activity, "", "aging: below compress floor"},
		{"parked: no regrowth no new activity", true, false, true, false, 60 * mb, parked, activity, "", "parked: awaiting regrowth or new activity"},
		{"re-arm: regrowth past 10%", true, false, true, false, 70 * mb, parked, activity, "archive", "aging archive due"},
		{"re-arm: new activity stamp", true, false, true, false, 60 * mb, parked, activity + 1, "archive", "aging archive due"},
		{"promoted: criteria hit archives with no switch", true, false, true, false, 100 * mb, nil, activity, "archive", "aging archive due"},
	}
	for _, tc := range cases {
		action, why := eventsAgingDecision(tc.overCap, tc.busy, tc.floorOK, tc.mainActed, tc.size, tc.park, tc.lastAt)
		if action != tc.wantAction || why != tc.wantWhy {
			t.Fatalf("%s: got (%q, %q), want (%q, %q)", tc.name, action, why, tc.wantAction, tc.wantWhy)
		}
	}
}

// 验收④（转正破坏即红·V1）：零开关形态下——auto+cap 主门内，判据命中
// （超 cap）的候选必须走归档动作；未超 cap 的候选（年龄过滤在收集层，pass
// 层用未超 cap 形态代表「不该进」）不产生任何行。若未来有人把动作面改回
// 需手开开关（判据命中不归档），此测试红。
func TestEventsAgingLanePassAutoArchives(t *testing.T) {
	const mb = int64(1) << 20
	activity := int64(1790600000000)
	cands := []eventsIdleSweepCandidate{
		{Path: "old-a.jsonl", EventsBytes: 60 * mb, LiveBytes: 60 * mb, LastActivityAt: activity},
		{Path: "old-b.jsonl", EventsBytes: 55 * mb, LiveBytes: 55 * mb, LastActivityAt: activity},
		{Path: "under-cap.jsonl", EventsBytes: 40 * mb, LiveBytes: 40 * mb, LastActivityAt: activity},
	}
	// 转正形态的 knobs：无任何 aging 字段可设——存在即自动。
	knobs := eventsIdleSweepConfig{enabled: true, factor: 3, capMB: 50}
	park := map[string]eventsIdleSweepPark{}
	asked := []string{}
	compress := func(path string) (int64, int64, error) {
		asked = append(asked, path)
		return 60 * mb, 6 * mb, nil
	}
	results := runEventsAgingLanePass(cands, knobs, park, compress, nil)
	if len(asked) != eventsAgingMaxPerPass {
		t.Fatalf("promoted lane must archive criteria hits with no switch, asked %d: %v", len(asked), asked)
	}
	for _, res := range results {
		if res.Path == "under-cap.jsonl" {
			t.Fatalf("under-cap session must never be archived: %+v", res)
		}
	}
	archived := 0
	for _, res := range results {
		if !res.Skipped && res.Error == "" {
			archived++
		}
	}
	if archived != eventsAgingMaxPerPass {
		t.Fatalf("want %d archived rows, got %d: %+v", eventsAgingMaxPerPass, archived, results)
	}
	if _, ok := park["under-cap.jsonl"]; ok {
		t.Fatalf("under-cap.jsonl must not be parked: %+v", park)
	}
}

// 验收④（动作档 pass + 预算）：命中走注入压缩，每 tick 至多
// eventsAgingMaxPerPass 件；成功落 park（落地尺寸+活动戳）；预算外顺延下 tick。
// tl2279：MaxPerPass 限流是转正保留的核心护栏，原值不变。
func TestEventsAgingLanePassArchiveBudgetAndPark(t *testing.T) {
	const mb = int64(1) << 20
	activity := int64(1790600000000)
	cands := []eventsIdleSweepCandidate{
		{Path: "a.jsonl", EventsBytes: 100 * mb, LiveBytes: 100 * mb, LastActivityAt: activity},
		{Path: "b.jsonl", EventsBytes: 90 * mb, LiveBytes: 90 * mb, LastActivityAt: activity},
		{Path: "c.jsonl", EventsBytes: 80 * mb, LiveBytes: 80 * mb, LastActivityAt: activity},
	}
	knobs := eventsIdleSweepConfig{enabled: true, factor: 3, capMB: 50}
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

// 验收④（破坏即红对偶·主门关态零行为）：同一 fixture，主门关（off/manual/
// 零值 knobs——lane 挂 auto+cap 主门之下）——pass 零结果、零 park、压缩一次
// 不被调。若未来有人把 lane 接成无视主门，此测试红。
func TestEventsAgingLanePassMasterGateOffZeroBehavior(t *testing.T) {
	const mb = int64(1) << 20
	activity := int64(1790600000000)
	cands := []eventsIdleSweepCandidate{
		{Path: "old.jsonl", EventsBytes: 100 * mb, LiveBytes: 100 * mb, LastActivityAt: activity},
	}
	for name, knobs := range map[string]eventsIdleSweepConfig{
		"zero value": {},                                     // 主门全关（off/manual 归一后的零值形态）
		"no cap":     {enabled: false, factor: 3, capMB: 0},  // auto 无 cap：save 路径已管，sweep/lane 不存在
		"gate off":   {enabled: false, factor: 3, capMB: 50}, // 显式关（防御形态）
	} {
		park := map[string]eventsIdleSweepPark{}
		compress := func(path string) (int64, int64, error) {
			return 0, 0, errors.New("compress must not be called when the master gate is off")
		}
		results := runEventsAgingLanePass(cands, knobs, park, compress, nil)
		if len(results) != 0 {
			t.Fatalf("%s (%+v): gate off must produce zero rows, got %+v", name, knobs, results)
		}
		if len(park) != 0 {
			t.Fatalf("%s (%+v): gate off must not park: %+v", name, knobs, park)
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
	knobs := eventsIdleSweepConfig{enabled: true, factor: 3, capMB: 50}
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
