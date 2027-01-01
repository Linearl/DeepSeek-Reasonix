package main

import (
	"os"
	"testing"

	"reasonix/internal/config"
)

// tl2059 B 名单判据测试：classifySlug 必须是纯机械判据（slug 名形），误伤
// 真实工作区 slug = 红线（用户数据绝不入残渣名单）。
func TestClassifySlug(t *testing.T) {
	// temp-root / state-root-self 判据是运行时前缀（os.TempDir /
	// config.MemoryUserDir），夹具必须随机器派生——硬编码开发机用户名会让
	// 判据在其它机器（CI runner 等）对不上前缀而假红（2027-01-01 巡检实证）。
	tmpRoot := slugify(os.TempDir())
	stateRoot := slugify(config.MemoryUserDir())
	cases := []struct {
		slug string
		want string
	}{
		// 真实工作区：判据都不得命中（空串=非残渣）。红线判例：global-workspace
		// 本尊是用户真工作区（1.1GiB 实测），任何 state 树宽前缀判据都不得命中。
		{"C--Users-yinji-AppData-Roaming-reasonix-global-workspace", ""},
		{"D--1.workspace-ai-novel", ""},
		{"D--1.工作空间-03-方太快连", ""},
		{"D--3.娱乐-SillyTavern", ""},
		{"d--1.workspace-cooking_action_recognition", ""},
		{"C--Users-yinji-OneDrive-workspace-codex_test - 2", ""},
		{"c--users-yinji-appdata-roaming-reasonix-global-workspace-github-repo-reasonix", ""},
		// Go 测试残渣：%TEMP% 直下与 %TEMP%\reasonix\session-tmp\<pid> 下。
		{tmpRoot + "-testgateway503bodycarriesserveoutput102624540-001", "temp-root"},
		{tmpRoot + "-reasonix-session-tmp-3109040821-testmanagerspawnfailureanddegraded1228327728-001-proj", "temp-root"},
		{tmpRoot + "-reasonix-session-tmp-2510192046-rxprobe", "temp-root"},
		// 附表判据（逐条人裁，绝不与 temp-root 混算）。
		{"c--users-yinji-appdata-roaming-reasonix-global-workspace-github-repo-worktrees-wt-701", "worktree-orphan"},
		{"c--users-yinji-appdata-local-reasonix-worktrees-4bc7230fd166f9fd-dae5405031-video_comprehension", "worktree-orphan"},
		{"c--users-yinji-appdata-roaming-reasonix-global-workspace-tmp-gc-verify", "workspace-tmp"},
		{stateRoot + "-projects", "state-root-self"},
		// system32 残渣。
		{"c--windows-system32", "system32"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := classifySlug(tc.slug); got != tc.want {
			t.Fatalf("classifySlug(%q) = %q, want %q", tc.slug, got, tc.want)
		}
	}
}

// slugify 与引擎 slug 形态的前缀一致性：盘上真实 slug 必须以 slugify(真实根)
// 为前缀，前缀判定才成立。用真实形态锚（temp 根）双向验证。
func TestSlugifyMatchesOnDiskShape(t *testing.T) {
	got := slugify(t.TempDir()) // %TEMP%\xxx → c--users-...-temp-xxx 形态
	if len(got) == 0 || got[0] != 'c' && got[0] != 'd' {
		t.Fatalf("slugify should keep the drive letter first, got %q", got)
	}
	if want := "c--users-yinji-appdata-local-temp"; !hasTempPrefixShape(got) {
		t.Fatalf("slugify(%q)=%q lacks the on-disk temp prefix shape %q", t.TempDir(), got, want)
	}
}

// hasTempPrefixShape checks the slugified temp dir starts with the same
// literal segments the on-disk slugs carry.
func hasTempPrefixShape(slug string) bool {
	const marker = "appdata-local-temp"
	return len(slug) >= len(marker) && containsFold(slug[:len(slug)], marker)
}

func containsFold(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if eqFold(s[i:i+len(sub)], sub) {
			return true
		}
	}
	return false
}

func eqFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
