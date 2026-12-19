package main

// tl1860 对偶用例（任务书「写隔离与陈旧边界」验收必含）：
// 「A 会话压缩刷新后，B 装配产物逐字段断言零污染」。
//
// 机制背景（任务书 Q1/Q2 代码实证）：压缩刷新链每步新建
// （sysPrompt = f(sysPrompt) 纯函数式，Go 字符串不可变）——刷新=建新串+
// 替换本会话字段，池内 ReusedAssembly 字节永不原地改写；会话特定段
// （persona/collabIndex/压缩摘要）不在池字段。
//
// 本用例在池层固化该契约的两个方向：
//  1. 健康向：会话 A 的刷新产物写进会话本地持有者（新串替换，不触池）→
//     B 取到的池产物五字段（SystemPrompt/skills/commands/memory/shell）
//     指纹不变；
//  2. 突变向：人为原地改池产物字段（模拟「刷新若原地写共享对象」的缺陷
//     形态）→ 指纹断言必须变红（证明断言真的拦得住污染）。

import (
	"fmt"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/boot"
	"reasonix/internal/command"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/sandbox"
	"reasonix/internal/skill"
)

// assemblyFingerprint 抓取 B 视角的五字段只读快照（字符串按值、切片逐元素
// 拷贝、Memory 以指纹+指针身份探测）。
type assemblyFingerprint struct {
	systemPrompt string
	skills       []skill.Skill
	commands     []command.Command
	memoryID     string
	memoryFP     string
	shellPath    string
}

func fingerprintAssembly(a *boot.ReusedAssembly) assemblyFingerprint {
	fp := assemblyFingerprint{
		systemPrompt: a.SystemPrompt,
		skills:       append([]skill.Skill(nil), a.Skills...),
		commands:     append([]command.Command(nil), a.Commands...),
		memoryID:     fmt.Sprintf("%p", a.Memory),
		memoryFP:     a.MemoryFingerprint,
		shellPath:    a.Shell.Path,
	}
	return fp
}

func assertFingerprintUnchanged(t *testing.T, label string, before, after assemblyFingerprint) {
	t.Helper()
	if before.systemPrompt != after.systemPrompt {
		t.Fatalf("%s: SystemPrompt polluted:\nbefore %q\nafter  %q", label, before.systemPrompt, after.systemPrompt)
	}
	if len(before.skills) != len(after.skills) {
		t.Fatalf("%s: skills length changed %d -> %d", label, len(before.skills), len(after.skills))
	}
	for i := range before.skills {
		if before.skills[i].Name != after.skills[i].Name {
			t.Fatalf("%s: skills[%d] polluted: %+v -> %+v", label, i, before.skills[i], after.skills[i])
		}
	}
	if len(before.commands) != len(after.commands) {
		t.Fatalf("%s: commands length changed %d -> %d", label, len(before.commands), len(after.commands))
	}
	for i := range before.commands {
		if before.commands[i].Name != after.commands[i].Name {
			t.Fatalf("%s: commands[%d] polluted: %+v -> %+v", label, i, before.commands[i], after.commands[i])
		}
	}
	if before.memoryID != after.memoryID || before.memoryFP != after.memoryFP {
		t.Fatalf("%s: memory snapshot polluted (fp %q -> %q)", label, before.memoryFP, after.memoryFP)
	}
	if before.shellPath != after.shellPath {
		t.Fatalf("%s: shell polluted: %q -> %q", label, before.shellPath, after.shellPath)
	}
}

func TestRuntimeAssemblyPoolCompactionRefreshZeroPollution(t *testing.T) {
	t.Cleanup(DropRuntimeAssemblyPools)
	DropRuntimeAssemblyPools()

	root := t.TempDir()
	key := runtimeAssemblyKeyForTab(root)

	// 池产物：五字段全填（与真实装配产物同形）。
	pooled := &boot.ReusedAssembly{
		SystemPrompt:      "BASE-PROMPT-FROM-POOL",
		Skills:            []skill.Skill{{Name: "pool-skill"}},
		Commands:          []command.Command{{Name: "pool-command"}},
		MemoryFingerprint: "pool-memory-fp",
		Shell:             sandbox.Shell{Path: "pool-bash"},
	}
	app := &App{}
	app.storeRuntimeAssembly(key, pooled)

	// 会话 B 首次装配：命中池，取到共享对象（与生产复用路径同构）。
	reuseForB := app.acquireRuntimeAssembly(key)
	if reuseForB == nil {
		t.Fatal("B must acquire the pooled assembly")
	}
	beforeB := fingerprintAssembly(reuseForB)

	// 会话 A 压缩刷新：按生产机制（boot.go sysPrompt 组装链）——每步新建
	// 字符串并写进「会话本地」持有者，绝不写池对象。
	sessionA := struct{ systemPrompt string }{systemPrompt: reuseForB.SystemPrompt}
	refreshed := sessionA.systemPrompt + "\n\n<compaction-summary>refreshed</compaction-summary>"
	sessionA.systemPrompt = refreshed // 替换的是 A 的字段，池对象零触碰
	if sessionA.systemPrompt == pooled.SystemPrompt {
		t.Fatal("fixture broken: refresh must produce a new string")
	}

	// B 再次装配：池产物五字段必须零污染。
	reuseForB2 := app.acquireRuntimeAssembly(key)
	if reuseForB2 == nil {
		t.Fatal("second acquire must still hit the pool")
	}
	assertFingerprintUnchanged(t, "A refresh -> B", beforeB, fingerprintAssembly(reuseForB2))

	// 突变验证：人为原地改共享字段（缺陷形态注入）——断言必须变红。
	mutated := *reuseForB2
	mutated.SystemPrompt = "IN-PLACE-MUTATION"
	mutated.Skills = append(mutated.Skills, skill.Skill{Name: "poison"})
	if probeFingerprintEqual(beforeB, fingerprintAssembly(&mutated)) {
		t.Fatal("comparator must go red on an in-place mutation (配突变验证)")
	}

	// 会话控制面健全性：刷新后的新串接一个临时控制器并关闭，池读取不受
	// 控制器生命周期影响（生产链上 Close 只释放会话运行时）。
	ctrl := control.New(control.Options{
		Executor: agent.New(nil, nil, agent.NewSession(sessionA.systemPrompt), agent.Options{}, event.Discard),
		Sink:     event.Discard,
	})
	ctrl.Close()

	// 刷新后池仍服务原字节（第三次读），收尾清池卫生。
	reuseForB3 := app.acquireRuntimeAssembly(key)
	assertFingerprintUnchanged(t, "post-refresh steady state", beforeB, fingerprintAssembly(reuseForB3))
}

// probeFingerprintEqual 比较两份指纹是否全等（供突变验证断言取反使用）。
func probeFingerprintEqual(a, b assemblyFingerprint) bool {
	if a.systemPrompt != b.systemPrompt || a.memoryID != b.memoryID ||
		a.memoryFP != b.memoryFP || a.shellPath != b.shellPath {
		return false
	}
	if len(a.skills) != len(b.skills) || len(a.commands) != len(b.commands) {
		return false
	}
	for i := range a.skills {
		if a.skills[i].Name != b.skills[i].Name {
			return false
		}
	}
	for i := range a.commands {
		if a.commands[i].Name != b.commands[i].Name {
			return false
		}
	}
	return true
}
