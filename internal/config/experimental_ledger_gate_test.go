package config

import (
	"reflect"
	"sort"
	"strings"
	"testing"
)

// tl1598 — 宪法 IV「开关三终局」落账门禁（违宪审查 20261115 违宪-1 整改）。
//
// 审查发现源码 experimental_* 定义全集 108 键中 11 个未落任何登记表
// （档位表 labFeatureTiers ∪ 实验室豁免 labNonFeatureKeys ∪ 渲染豁免
// desktopRenderOmissions = 97），且因不在表内而清不到双周评审视野——
// 「账外欠条清不到」。本门禁把「新增 experimental_* 键必须落账」做成
// 机器断言（E4 修完补防线），手法对齐 tl1265 批量卫生门禁
// （TestLabBulkSettersRegistryHygiene：扫描注册表，表外即红，失败信息
// 点名要求显式登记）。
//
// 定义面口径：生产 toml 定义仅 config.go 与 desktop_preferences.go 两个
// 文件（20261116 git grep 核验），均在 Config struct 树上，故 reflect 遍历
// Default() 即完整定义面（agent/session_control_test.go 等测试文件里的
// 本地 struct tag 非生产定义点，不入口径）。

// collectExperimentalTOMLKeys 递归收集 struct 树上全部 experimental_ 前缀的
// toml 键（含 Ptr/Slice/Map/Array 元素类型；seen 防环）。排序返回保证失败
// 信息稳定可 diff。
func collectExperimentalTOMLKeys(root any) []string {
	seen := map[reflect.Type]bool{}
	var keys []string
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for t.Kind() == reflect.Ptr || t.Kind() == reflect.Slice ||
			t.Kind() == reflect.Map || t.Kind() == reflect.Array {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || seen[t] {
			return
		}
		seen[t] = true
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if tag := f.Tag.Get("toml"); tag != "" && tag != "-" {
				key := strings.Split(tag, ",")[0]
				if strings.HasPrefix(key, "experimental_") {
					keys = append(keys, key)
				}
			}
			walk(f.Type)
		}
	}
	walk(reflect.TypeOf(root))
	sort.Strings(keys)
	return keys
}

// labOwnerViolations reports registered lab keys whose owner column is empty.
// tl2041 D 段（宪法判据 D13 落点）：owner 登记结构化进三表——档位表
// labFeatureTiers.owner=登记域、豁免表 labNonFeatureKeys.owner=需要它的那类
// 用户/维护域（D13 口径）、special 表 labSpecialKeys 值=归属卡/域。缺 owner
// 即红：把「有主」做成机器断言而非注释自觉（报告 §建议1——不新建独立
// lint 脚本，与现有 gate test 同源，避免双真相源）。
func labOwnerViolations(tiers []labFeatureTier, nonFeature map[string]labExemptKey, special map[string]string) []string {
	var bad []string
	for _, f := range tiers {
		if strings.TrimSpace(f.owner) == "" {
			bad = append(bad, f.id+" (labFeatureTiers)")
		}
	}
	for k, v := range nonFeature {
		if strings.TrimSpace(v.owner) == "" {
			bad = append(bad, k+" (labNonFeatureKeys)")
		}
	}
	for k, v := range special {
		if strings.TrimSpace(v) == "" {
			bad = append(bad, k+" (labSpecialKeys)")
		}
	}
	sort.Strings(bad)
	return bad
}

// unregisteredExperimentalKeys 返回未落三张登记表的键（宪法 IV 判定链：
// labFeatureTiers.renderKeys ∪ labNonFeatureKeys ∪ desktopRenderOmissions）。
func unregisteredExperimentalKeys(keys []string) []string {
	registered := map[string]bool{}
	for _, f := range labFeatureTiers {
		for _, k := range f.renderKeys {
			registered[k] = true
		}
	}
	for k := range labNonFeatureKeys {
		registered[k] = true
	}
	for k := range desktopRenderOmissions {
		registered[k] = true
	}
	var missing []string
	for _, k := range keys {
		if !registered[k] {
			missing = append(missing, k)
		}
	}
	return missing
}

// TestExperimentalKeysAllRegisteredInLedgers —— 正例门禁：Config 树上每个
// experimental_* 键必须落三表之一，任一键账外即红。三重防御：
//   - 键数下限 102 = 双删键批叠加后对账（20261206 实测：tl2054 噪音门键退役
//     余 111 → tl2053 B1/B2/B3 六字段退役余 106；tl2041 删键批后为 112；
//     tl2179 experimental_capability_groups 退役余 105；tl2493
//     experimental_local_server 入口常显退役余 104；tl2594
//     experimental_table_wrap 换行恒开退役余 103）；
//     扫描器若漏扫某个定义区，键数跌破下限立刻红（防假阴性）。退役删键
//     合法跌破时随删键 commit 顺手下调本数字——删键留痕，免费的清账哨兵；
//   - 空集防御并入下限（0 < 102 同样触发）；
//   - 两侧基线并集解记录：tl2054 侧 111/tl2053 侧 106，叠加后实测校准。
//   - owner 列断言（tl2041 D 段）：三表全部登记键缺 owner 即红（宪法判据
//     D13「保留终局须登记 owner」的结构化落点）。
func TestExperimentalKeysAllRegisteredInLedgers(t *testing.T) {
	keys := collectExperimentalTOMLKeys(Default())
	t.Logf("collectExperimentalTOMLKeys(Default()) = %d（下限 102，tl2594 后）", len(keys))
	if len(keys) < 102 {
		t.Fatalf("collectExperimentalTOMLKeys(Default()) 只扫到 %d 个 experimental_* 键（下限 102 = 删键批叠加后对账，tl2594 后）——扫描器漏扫，本门禁不可信", len(keys))
	}
	if missing := unregisteredExperimentalKeys(keys); len(missing) > 0 {
		t.Fatalf("这些 experimental_* 键未落任何登记表（宪法 IV：新实验键必须入 labFeatureTiers / labNonFeatureKeys / desktopRenderOmissions 之一并逐键给理由——账外欠条清不到，违宪审查 20261115 违宪-1）: %v", missing)
	}
	if bad := labOwnerViolations(labFeatureTiers, labNonFeatureKeys, labSpecialKeys); len(bad) > 0 {
		t.Fatalf("这些登记键缺 owner 列（宪法判据 D13：保留终局须登记 owner——tl2041 D 段起三表 owner 必填，新键登记时同时挑 owner；豁免表 owner=需要它的那类用户/维护域，档位表 owner=登记域，special 表值=归属卡）: %v", bad)
	}
}

// TestExperimentalLedgerGateCatchesUnregisteredKey —— 反例门禁：构造一个
// 表外键走同一扫描+判定链，必须被点名。守的是门禁本身不恒绿（只测正例
// 的断言形同虚设：判定链写错时正例照样过）。
func TestExperimentalLedgerGateCatchesUnregisteredKey(t *testing.T) {
	fake := struct {
		ExperimentalNotInAnyLedger bool `toml:"experimental_not_in_any_ledger"`
	}{}
	missing := unregisteredExperimentalKeys(collectExperimentalTOMLKeys(fake))
	if len(missing) != 1 || missing[0] != "experimental_not_in_any_ledger" {
		t.Fatalf("判定链未能点名构造的表外键 experimental_not_in_any_ledger (got %v) —— 门禁失效", missing)
	}
}

// TestLabOwnerViolationsCatchesMissingOwner —— owner 断言的反例门禁
// （tl2041 D 段，同上「门禁本身不恒绿」纪律）：三表各构造一条缺 owner 的
// 登记项走同一判定链，必须逐一点名表名+键名。
func TestLabOwnerViolationsCatchesMissingOwner(t *testing.T) {
	tiers := []labFeatureTier{
		{"noOwnerTier", LabTierOptional, []string{"experimental_whatever"}, ""},
	}
	nonFeature := map[string]labExemptKey{
		"experimental_no_owner_exempt": {reason: "test reason", owner: ""},
	}
	special := map[string]string{
		"special_no_owner": "",
	}
	bad := labOwnerViolations(tiers, nonFeature, special)
	want := []string{
		"noOwnerTier (labFeatureTiers)",
		"experimental_no_owner_exempt (labNonFeatureKeys)",
		"special_no_owner (labSpecialKeys)",
	}
	if len(bad) != len(want) {
		t.Fatalf("owner 判定链应点名全部 %d 条缺 owner 登记项, got %d: %v", len(want), len(bad), bad)
	}
	for _, w := range want {
		found := false
		for _, b := range bad {
			if b == w {
				found = true
			}
		}
		if !found {
			t.Fatalf("owner 判定链未点名 %q (got %v) —— 门禁失效", w, bad)
		}
	}
}
