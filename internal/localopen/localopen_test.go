package localopen

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func pinHomeDir(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", dir)
		return
	}
	t.Setenv("HOME", dir)
}

// tl1974 验收 1：%VAR%/~ 四形态（斜杠式、反斜杠式、~/、~\）展开为绝对路径。
func TestNormalizeExpandsEnvVarAndTildeForms(t *testing.T) {
	appdata := t.TempDir()
	t.Setenv("APPDATA", appdata)

	var slashFormWant string
	if runtime.GOOS == "windows" {
		// FromSlash 在展开之前把 "/" 归一为 "\"，展开结果用平台分隔符。
		slashFormWant = filepath.Join(appdata, "reasonix", "skills", "ll-memory-distill", "SKILL.md")
	} else {
		slashFormWant = appdata + "/reasonix/skills/ll-memory-distill/SKILL.md"
	}
	got, err := Normalize("%APPDATA%/reasonix/skills/ll-memory-distill/SKILL.md")
	if err != nil {
		t.Fatalf("Normalize(%%APPDATA%% slash form): %v", err)
	}
	if got != slashFormWant {
		t.Fatalf("Normalize(%%APPDATA%% slash form) = %q, want %q", got, slashFormWant)
	}

	// 反斜杠式：Windows 上展开结果 dir\reasonix\AGENTS.md；Unix 上反斜杠是
	// 字面文件名字符，绝对性由前缀 dir 保证，逐字拼接比对。
	backslashWant := appdata + `\reasonix\AGENTS.md`
	got, err = Normalize(`%APPDATA%\reasonix\AGENTS.md`)
	if err != nil {
		t.Fatalf("Normalize(%%APPDATA%% backslash form): %v", err)
	}
	if got != backslashWant {
		t.Fatalf("Normalize(%%APPDATA%% backslash form) = %q, want %q", got, backslashWant)
	}

	home := t.TempDir()
	pinHomeDir(t, home)
	// Windows 上 FromSlash 在展开之前已把 "~/x.md" 归一为 "~\x.md"，
	// 两种斜杠式展开后同为 home\x.md；Unix 上 "/" 保持，"\" 是字面文件名字符。
	tildeSep := "/"
	if runtime.GOOS == "windows" {
		tildeSep = `\`
	}
	for _, tc := range []struct{ in, want string }{
		{"~/x.md", home + tildeSep + "x.md"},
		{`~\x.md`, home + `\x.md`},
	} {
		got, err := Normalize(tc.in)
		if err != nil {
			t.Fatalf("Normalize(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// tl1974 验收 2（零回归）：绝对路径与 file URL 行为不变。
func TestNormalizeKeepsAbsoluteAndFileURLBehavior(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "report.md")
	got, err := Normalize(abs)
	if err != nil || got != abs {
		t.Fatalf("Normalize(absolute) = (%q, %v), want unchanged passthrough", got, err)
	}
	url := "file:///" + filepath.ToSlash(abs)
	if runtime.GOOS != "windows" {
		url = "file://" + filepath.ToSlash(abs)
	}
	got, err = Normalize(url)
	if err != nil || got != abs {
		t.Fatalf("Normalize(file URL) = (%q, %v), want %q", got, err, abs)
	}
}

// tl1974 破坏即红对偶 ①：未定义变量保留字面，IsAbs 判非绝对照常拒绝。
func TestNormalizeRejectsUndefinedEnvVar(t *testing.T) {
	for _, in := range []string{"%RL_NO_SUCH_VAR_XYZ%/x.md", `%RL_NO_SUCH_VAR_XYZ%\x.md`} {
		got, err := Normalize(in)
		if err == nil || !strings.Contains(err.Error(), "not absolute") {
			t.Fatalf("Normalize(%q) = (%q, %v), want not-absolute error", in, got, err)
		}
		if strings.Contains(got, t.TempDir()) {
			t.Fatalf("Normalize(%q) unexpectedly expanded to %q", in, got)
		}
	}
}

// tl1974 破坏即红对偶 ②：展开产出越界遍历 / 设备名 / drive-relative 仍拒。
func TestNormalizeRejectsUnsafeExpandedValues(t *testing.T) {
	t.Run("traversal stays relative", func(t *testing.T) {
		t.Setenv("RL_TRAV", `..\..`)
		if got, err := Normalize(`%RL_TRAV%\x.md`); err == nil || !strings.Contains(err.Error(), "not absolute") {
			t.Fatalf("Normalize(expanded traversal) = (%q, %v), want not-absolute error", got, err)
		}
	})
	t.Run("device syntax", func(t *testing.T) {
		t.Setenv("RL_DEV", `\\.\PhysicalDrive0`)
		if got, err := Normalize(`%RL_DEV%`); err == nil || !strings.Contains(err.Error(), "unsafe local path syntax") {
			t.Fatalf("Normalize(expanded device path) = (%q, %v), want unsafe-syntax error", got, err)
		}
	})
	t.Run("drive-relative", func(t *testing.T) {
		t.Setenv("RL_DRV", `C:relative`)
		if got, err := Normalize(`%RL_DRV%\x.md`); err == nil || !strings.Contains(err.Error(), "not absolute") {
			t.Fatalf("Normalize(expanded drive-relative) = (%q, %v), want not-absolute error", got, err)
		}
	})
}

// tl1974 破坏即红对偶 ③：~user 与裸 ~ 不展开，照常拒绝。
func TestNormalizeRejectsTildeUserForm(t *testing.T) {
	home := t.TempDir()
	pinHomeDir(t, home)
	for _, in := range []string{"~otheruser/x.md", `~otheruser\x.md`, "~"} {
		if got, err := Normalize(in); err == nil || !strings.Contains(err.Error(), "not absolute") {
			t.Fatalf("Normalize(%q) = (%q, %v), want not-absolute error", in, got, err)
		}
	}
}

// tl1974 破坏即红对偶 ④：展开不得绕过可执行拒绝——变量值指向真实 .exe 时
// Normalize 放行（已是绝对路径），TargetPathAllowed 仍因可执行后缀拒绝。
func TestExpandedExecutableStillRefusedByTargetGate(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "evil.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RL_EXE", exe)

	got, err := Normalize("%RL_EXE%")
	if err != nil {
		t.Fatalf("Normalize(%%RL_EXE%%) expansion failed: %v", err)
	}
	if got != exe {
		t.Fatalf("Normalize(%%RL_EXE%%) = %q, want %q", got, exe)
	}
	if TargetAllowed(got, false, 0o644) {
		t.Fatal("TargetAllowed(expanded .exe) = true, want false")
	}
	info, err := os.Stat(got)
	if err != nil {
		t.Fatal(err)
	}
	if TargetPathAllowed(got, info) {
		t.Fatal("TargetPathAllowed(expanded .exe) = true, want false")
	}
}

// 家目录不可得（未定义/为空）时 ~ 前缀保留字面 → IsAbs 拒绝。
func TestNormalizeRejectsTildeWhenHomeUnavailable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", "")
	} else {
		t.Setenv("HOME", "")
	}
	if got, err := Normalize("~/x.md"); err == nil || !strings.Contains(err.Error(), "not absolute") {
		t.Fatalf("Normalize(~/x.md) with empty home = (%q, %v), want not-absolute error", got, err)
	}
}

// non-goal：${VAR}/$VAR 形式不支持展开，保留字面照常拒绝。
func TestNormalizeDoesNotExpandDollarSyntax(t *testing.T) {
	for _, in := range []string{"$HOME/x.md", "${HOME}/x.md"} {
		if got, err := Normalize(in); err == nil || !strings.Contains(err.Error(), "not absolute") {
			t.Fatalf("Normalize(%q) = (%q, %v), want not-absolute error", in, got, err)
		}
	}
}

// %VAR% 扫描器的畸形输入：不成对 / 空名 / 非法字符名一律保留字面。
func TestNormalizeKeepsMalformedPercentFormsLiteral(t *testing.T) {
	for _, in := range []string{"%", "%%", "100%.md", "a %b c% d/x.md", "%bad name!/x.md"} {
		if got, err := Normalize(in); err == nil {
			t.Fatalf("Normalize(%q) = %q, want not-absolute error", in, got)
		}
	}
}
