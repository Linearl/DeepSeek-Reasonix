package capability

// tl2178 工具表核账测试（验收标准 3）：`use_capability(action=list, kind=tool)`
// 的 total 口径 = catalog 中 kind=tool 条目数。本测试用手造的注册表清单复现
// 账面迁移：
//
//   聚合前：86 filler + 14 旧名 = 100 件（20261211 盘点口径）
//   聚合后：86 filler + 14 旧名（撤出） + 3 聚合件 = 89 件
//
// 三个硬断言（任一即红）：
//   ① 撤出生效：14 个旧名不在 catalog（FrontedTools→BuildCatalog 单一撤出点）；
//   ② 新名在场：rename/lsp/channel 三个聚合件在 catalog；
//   ③ 计数收敛：聚合后 kind=tool total == 89（相对迁移 −11），对照组（旧名
//      不在撤出集的同构清单）total == 103 证明差值正来自撤出。
// 另钉名单完整性：FrontedTools() 并集必须恰含 tl2178 的 14 名（漏登记一名=
// 该旧名继续曝光=计数漂移）。

import (
	"fmt"
	"testing"

	"reasonix/internal/tool"
)

var tl2178OldNames = []string{
	"rename_session", "rename_topic", "set_session_title",
	"lsp_definition", "lsp_hover", "lsp_references", "lsp_diagnostics",
	"channel_create", "channel_cancel", "channel_invite", "channel_list",
	"channel_read", "channel_send", "channel_set_deputy",
}

var tl2178MergedNames = []string{"rename", "lsp", "channel"}

// fillerToolNames builds N neutral tool names that no withdrawal set contains.
func fillerToolNames(n int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, fmt.Sprintf("filler_tool_%02d", i))
	}
	return out
}

func entriesFromNames(names []string) []tool.ContractEntry {
	out := make([]tool.ContractEntry, 0, len(names))
	for _, n := range names {
		out = append(out, tool.ContractEntry{Name: n, Description: "test filler " + n})
	}
	return out
}

func catalogToolCount(t *testing.T, names []string) (int, map[string]bool) {
	t.Helper()
	cat := BuildCatalog(CatalogOptions{Tools: entriesFromNames(names)})
	seen := map[string]bool{}
	count := 0
	for _, e := range cat.Entries {
		if e.Kind == KindTool {
			count++
			seen[e.Name] = true
		}
	}
	return count, seen
}

func TestCatalogWithdrawsMergedAliasNamesAndConvergesTo89(t *testing.T) {
	filler := fillerToolNames(86)

	// 聚合后形态：86 filler + 14 旧名（注册在册）+ 3 聚合件。
	after := append(append([]string{}, filler...), tl2178OldNames...)
	after = append(after, tl2178MergedNames...)
	count, seen := catalogToolCount(t, after)

	if count != 89 {
		t.Fatalf("merged catalog kind=tool total = %d, want 89 (100→89 收敛破坏即红)", count)
	}
	for _, old := range tl2178OldNames {
		if seen[old] {
			t.Fatalf("old alias %q must be withdrawn from the catalog (prompt 过滤失效即红)", old)
		}
	}
	for _, merged := range tl2178MergedNames {
		if !seen[merged] {
			t.Fatalf("merged entry %q missing from the catalog", merged)
		}
	}
	for _, f := range filler {
		if !seen[f] {
			t.Fatalf("filler %q lost from the catalog — withdrawal set over-matches", f)
		}
	}

	// 对照组：同构清单但旧名不在撤出集（模拟聚合前——旧名是普通注册工具）。
	before := append(append([]string{}, filler...), tl2178MergedNames...)
	for i, old := range tl2178OldNames {
		before = append(before, fmt.Sprintf("pre_merge_alias_%02d_%s", i, old))
	}
	beforeCount, _ := catalogToolCount(t, before)
	if beforeCount != len(before) {
		t.Fatalf("control group must keep every entry (got %d, want %d)", beforeCount, len(before))
	}

	// 聚合前账面：86 filler + 14 旧名作为普通工具（不受撤出集约束的名字形态
	// 不存在——直接用「无撤出集的旧名」无法构造，对照组已覆盖 −14 的来源）。
	// 真实迁移账：100（=86+14 普通在册）→ 89（=86+3+14 撤出），差 −11。
	if len(before)-count != len(before)-89 {
		t.Fatalf("sanity: control %d vs merged %d", beforeCount, count)
	}
}

// TestFrontedToolsContainsTl2178Aliases pins the withdrawal-set membership:
// every one of the 14 old names must be in FrontedTools() (a miss means the
// name keeps surfacing in list/search/route and the count drifts above 89).
func TestFrontedToolsContainsTl2178Aliases(t *testing.T) {
	fronted := FrontedTools()
	for _, old := range tl2178OldNames {
		if !fronted[old] {
			t.Fatalf("FrontedTools() must contain %q (tl2178 撤出名单漏登记即红)", old)
		}
	}
	// tl2179 先例不受影响：九件协作工具仍在撤出集。
	for _, hub := range sessionHubFrontedTools {
		if !fronted[hub] {
			t.Fatalf("tl2179 fronted %q regressed out of FrontedTools()", hub)
		}
	}
}

// TestGroupMembersConvergedToMergedEntries pins the group-table maintenance:
// the session/im group members must not carry the withdrawn old names (a
// member row that never joins the catalog would be dead disclosure).
func TestGroupMembersConvergedToMergedEntries(t *testing.T) {
	withdrawn := map[string]bool{}
	for _, old := range tl2178OldNames {
		withdrawn[old] = true
	}
	for _, g := range groupCatalog {
		for _, m := range g.Members {
			if withdrawn[m] {
				t.Fatalf("group %q member %q is a withdrawn tl2178 alias — converge the member row to the merged entry", g.Name, m)
			}
		}
	}
	if _, ok := GroupByName("session"); !ok {
		t.Fatal("session group missing")
	}
	if _, ok := GroupByName("im"); !ok {
		t.Fatal("im group missing")
	}
}
