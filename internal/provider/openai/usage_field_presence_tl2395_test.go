package openai

// tl2395 复测件（包166 调研09 复核退回后的补测）：区分「缓存用量字段缺失」与
// 「显式零值」，核对转换器层各形态的实际出站读数。全部离线构造，不发请求。
// 结论锚点见各测试函数前注释；同形合并点在 agent 层 mergeSamplingUsage。

import (
	"encoding/json"
	"testing"
)

func tl2395UnmarshalUsage(t *testing.T, raw string) *wireUsage {
	t.Helper()
	var u wireUsage
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		t.Fatalf("unmarshal wireUsage: %v\nraw: %s", err, raw)
	}
	return &u
}

// 两缓存键的「缺失 / 显式 0 / null」三态解码同形：int 不承载存在性，想把
// 「显式零」当「缺失」或反之，在本层类型上不可能。
func TestTL2395CacheFieldPresence(t *testing.T) {
	head := `{"prompt_tokens":146,"completion_tokens":50,"total_tokens":196`
	missing := tl2395UnmarshalUsage(t, head+`}`)
	explicitZero := tl2395UnmarshalUsage(t, head+`,"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":0}`)
	nullFields := tl2395UnmarshalUsage(t, head+`,"prompt_cache_hit_tokens":null,"prompt_cache_miss_tokens":null}`)
	if *missing != *explicitZero || *explicitZero != *nullFields {
		t.Fatalf("three states decoded differently: missing=%+v explicitZero=%+v null=%+v",
			*missing, *explicitZero, *nullFields)
	}
	if missing.PromptTokens != 146 || missing.PromptCacheHitTokens != 0 || missing.PromptCacheMissTokens != 0 {
		t.Fatalf("unexpected decode: %+v", *missing)
	}
}

// prompt_tokens_details 是指针：存在性可分辨（nil vs {"cached_tokens":0}），
// 但 normaliseUsage 输出不透传该区别。
func TestTL2395DetailsPointerPresence(t *testing.T) {
	head := `{"prompt_tokens":146,"completion_tokens":50,"total_tokens":196`
	absent := tl2395UnmarshalUsage(t, head+`}`)
	zeroPresent := tl2395UnmarshalUsage(t, head+`,"prompt_tokens_details":{"cached_tokens":0}}`)
	if absent.PromptTokensDetails != nil {
		t.Fatalf("absent details should decode to nil, got %+v", absent.PromptTokensDetails)
	}
	if zeroPresent.PromptTokensDetails == nil || zeroPresent.PromptTokensDetails.CachedTokens != 0 {
		t.Fatalf("explicit zero details should decode to non-nil with cached_tokens=0, got %+v", zeroPresent.PromptTokensDetails)
	}
	// normaliseUsage 把两种形态折叠成同一输出——存在性在此丢失（本层既有行为）。
	outAbsent := normaliseUsage(absent)
	outZero := normaliseUsage(zeroPresent)
	if *outAbsent != *outZero {
		t.Fatalf("normaliseUsage should not distinguish details presence: absent=%+v zero=%+v", *outAbsent, *outZero)
	}
	if outAbsent.CacheHitTokens != 0 || outAbsent.CacheMissTokens != 0 {
		t.Fatalf("prompt-only usage should normalise to zero cache split, got %+v", *outAbsent)
	}
}

// normaliseUsage 五形态输出矩阵（prompt=146 completion=50 为公共基线）：
// 只有输入总量 ≡ 两分项显式零（本层即同形）；显式全未命中/部分命中原值保留。
func TestTL2395NormaliseUsageShapeMatrix(t *testing.T) {
	base := func(extra string) string {
		return `{"prompt_tokens":146,"completion_tokens":50,"total_tokens":196` + extra
	}
	cases := []struct {
		name        string
		raw         string
		wantHit     int
		wantMiss    int
		sameAsBelow string // 与哪个形态输出同形（""=独立形态）
	}{
		// 形态2：只有输入总量，两个缓存键完全缺失。
		{"prompt_only", base(`}`), 0, 0, "both_zero"},
		// 形态3：两分项显式零（与形态2 在本层即同形）。
		{"both_zero", base(`,"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":0}`), 0, 0, ""},
		// 形态4：明确全未命中——服务端显式给出 miss=prompt；本层即与形态2/3 可分。
		{"explicit_full_miss", base(`,"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":146}`), 0, 146, ""},
		// 形态5：部分命中——服务端原值保留。
		{"partial_hit", base(`,"prompt_cache_hit_tokens":100,"prompt_cache_miss_tokens":46}`), 100, 46, ""},
		// 附带形态：只给命中量、缺 miss 键——miss 由 prompt-hit 推导（normaliseUsage 内推导）。
		{"hit_only_derive_miss", base(`,"prompt_cache_hit_tokens":100}`), 100, 46, "partial_hit"},
	}
	outputs := map[string]*providerUsageShape{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := tl2395UnmarshalUsage(t, tc.raw)
			out := normaliseUsage(u)
			if out.CacheHitTokens != tc.wantHit || out.CacheMissTokens != tc.wantMiss {
				t.Fatalf("normaliseUsage hit=%d miss=%d, want hit=%d miss=%d",
					out.CacheHitTokens, out.CacheMissTokens, tc.wantHit, tc.wantMiss)
			}
			if out.PromptTokens != 146 || out.CompletionTokens != 50 || out.TotalTokens != 196 {
				t.Fatalf("prompt/completion/total distorted: %+v", out)
			}
			outputs[tc.name] = &providerUsageShape{hit: out.CacheHitTokens, miss: out.CacheMissTokens, prompt: out.PromptTokens}
		})
	}
	// 同形断言：prompt_only ≡ both_zero；hit_only ≡ partial_hit（推导值落到同读数）。
	if *outputs["prompt_only"] != *outputs["both_zero"] {
		t.Fatalf("prompt_only and both_zero should normalise identically: %+v vs %+v",
			*outputs["prompt_only"], *outputs["both_zero"])
	}
	if *outputs["hit_only_derive_miss"] != *outputs["partial_hit"] {
		t.Fatalf("hit_only derived shape should match partial_hit: %+v vs %+v",
			*outputs["hit_only_derive_miss"], *outputs["partial_hit"])
	}
	// 异形断言：显式全未命中在本层即可与「两分项零/缺失」区分（miss 0 vs 146）。
	if *outputs["explicit_full_miss"] == *outputs["both_zero"] {
		t.Fatalf("explicit_full_miss must stay distinguishable from both_zero at the converter layer")
	}
}

type providerUsageShape struct {
	hit    int
	miss   int
	prompt int
}
