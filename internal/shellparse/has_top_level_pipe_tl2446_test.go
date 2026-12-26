package shellparse

import "testing"

// tl2446：管道判定。HasTopLevelPipe 是警告/门禁两个分类器的共同前提。
func TestHasTopLevelPipeTl2446(t *testing.T) {
	cases := []struct {
		command string
		hasPipe bool
		ok      bool
	}{
		{command: `a | b`, hasPipe: true, ok: true},
		{command: `a |& b`, hasPipe: true, ok: true},
		{command: `a | b | c`, hasPipe: true, ok: true},
		// 引号里的 | 是字面量，不是管道。
		{command: `echo "a|b"`, hasPipe: false, ok: true},
		{command: `grep 'x|y' file`, hasPipe: false, ok: true},
		// && / ; / || 不算管道。
		{command: `a && b`, hasPipe: false, ok: true},
		{command: `a; b`, hasPipe: false, ok: true},
		{command: `a || b`, hasPipe: false, ok: true},
		// 子 shell 内的管道也算（退出码语义同样受影响）。
		{command: `(a | grep x) | head -1`, hasPipe: true, ok: true},
		{command: ``, hasPipe: false, ok: true},
	}
	for _, tt := range cases {
		hasPipe, ok := HasTopLevelPipe(tt.command)
		if ok != tt.ok || hasPipe != tt.hasPipe {
			t.Errorf("HasTopLevelPipe(%q)=(%v,%v) want (%v,%v)", tt.command, hasPipe, ok, tt.hasPipe, tt.ok)
		}
	}
	// heredoc 不可静态判定：ok=false。
	if _, ok := HasTopLevelPipe("cat <<EOF\na|b\nEOF"); ok {
		t.Error("heredoc command must report ok=false")
	}
}
