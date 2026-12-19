package obsredact

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// fake credentials — every sample below is a syntactically valid secret shape
// but a fabricated value. The 破坏即红 contract: if any of these reaches an
// observation exit verbatim, the exit is leaking and this file must go red.
const (
	fakeOpenAIKey = "sk-proj-abcdefghijklmnopqrstuvwxyz123456"
	fakeGHToken   = "ghp_" + "AbcDefGhiJklmNoPqrStu1234567890"
	fakeAWSKey    = "AKIA" + "ABCDEFGHIJKLMNOP"
	fakeGCPKey    = "AIza" + "AbcDefGhiJklmNoPqrStuVwxYz0123456789"
	fakeJWT       = "eyJ" + "abcdefgh" + "." + "ijklmnop" + "." + "qrstuvwx"
	fakeBearer    = "Bearer " + "abcdefghijklmnopqrstuvwxyz123456"
	fakeBasic     = "Basic " + "YWJjZGVmZ2hpamtsbW5vcA=="
	fakeToken     = "tok_" + "abcdefghij1234567890"
)

// TestRedactCredentialSamples 构造含 token 样本验证出口无泄漏（tl1980 验收 4
// 的破坏即红本体）：每个样本经 Redact 后不得残留任何可复用凭据片段。
func TestRedactCredentialSamples(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		never []string
	}{
		{
			name:  "openai style key in provider diagnostics",
			in:    `provider call failed key=` + fakeOpenAIKey + ` status=401`,
			never: []string{fakeOpenAIKey, "sk-proj-abcdefghijklmnopqrstuvwxyz"},
		},
		{
			name:  "github token in tool output line",
			in:    `git push rejected remote: ` + fakeGHToken,
			never: []string{fakeGHToken},
		},
		{
			name:  "aws key in error text",
			in:    `upload denied aws access key id ` + fakeAWSKey,
			never: []string{fakeAWSKey},
		},
		{
			name:  "google api key in url",
			in:    `maps request https://maps.example/x?key=` + fakeGCPKey + ` failed`,
			never: []string{fakeGCPKey},
		},
		{
			name:  "jwt in session header dump",
			in:    `auth header ` + fakeJWT + ` rejected`,
			never: []string{"eyJ" + "abcdefgh"},
		},
		{
			name:  "bearer header in http error",
			in:    `request unauthorized: authorization: ` + fakeBearer,
			never: []string{"abcdefghijklmnopqrstuvwxyz123456"},
		},
		{
			name:  "basic auth header",
			in:    `handshake sent authorization: ` + fakeBasic,
			never: []string{"YWJjZGVmZ2hpamtsbW5vcA"},
		},
		{
			name:  "kv token pair slog shape",
			in:    `detail="token=` + fakeToken + ` tab=1"`,
			never: []string{fakeToken},
		},
		{
			name:  "kv api_key pair yaml shape",
			in:    `config written api_key: ` + fakeToken + `-value`,
			never: []string{fakeToken},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Redact(tc.in)
			for _, n := range tc.never {
				if strings.Contains(out, n) {
					t.Fatalf("泄漏残留 %q\n输入: %s\n输出: %s", n, tc.in, out)
				}
			}
		})
	}
}

// TestRedactUserPaths 路径用户名脱敏：Windows 正/双反斜杠（slog 引号转义形态）
// 与 POSIX 两种 home 形态，保留结构丢弃账号名。
func TestRedactUserPaths(t *testing.T) {
	cases := []struct {
		name, in, want, never string
	}{
		{
			name:  "windows profile path",
			in:    `read file C:\Users\yinji\Documents\report.docx ok`,
			want:  `C:\Users\<user>\Documents\report.docx`,
			never: "yinji",
		},
		{
			name:  "windows path inside slog quoted detail (escaped backslashes)",
			in:    `detail="path=C:\\Users\\yinji\\AppData\\Roaming\\reasonix\\logs"`,
			want:  `C:\\Users\\<user>\\AppData`,
			never: "yinji",
		},
		{
			name:  "posix home path",
			in:    `wrote /home/yinji/work/a.go`,
			want:  `/home/<user>/work/a.go`,
			never: "yinji",
		},
		{
			name:  "macos users path",
			in:    `cache at /Users/yinji/Library/Caches`,
			want:  `/Users/<user>/Library/Caches`,
			never: "yinji",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Redact(tc.in)
			if tc.want != "" && !strings.Contains(out, tc.want) {
				t.Fatalf("结构未保留\n输入: %s\n输出: %s\n期望含: %s", tc.in, out, tc.want)
			}
			if strings.Contains(out, tc.never) {
				t.Fatalf("用户名泄漏\n输入: %s\n输出: %s", tc.in, out)
			}
		})
	}
}

// TestRedactBenignUntouched 快路径与误伤边界：普通观测行逐字节不变；
// 空值/短值的 password= 形态不算泄漏也不被误改。
func TestRedactBenignUntouched(t *testing.T) {
	lines := []string{
		`time=2026-12-19T10:00:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_abc span=wire-arrive phase=end dur_ms=1200 deltas=42`,
		`time=2026-12-19T10:00:01 level=WARN msg="save lock wait" feature=iostate wait_ms=850`,
		`desktop: frontend turn detail="trace_id=turn_abc tab=tab_1 sub_deltas=3 commit_deltas=3 flush_count=2 fence_drops=0 replay_skips=0"`,
		`model list: gpt-x, claude-y, gemini-z`,
		`password= (unset by user)`,               // 空值形态不动
		`pwd=. relative path stays`,               // 短值不动
		`keywords=alpha,beta,gamma payload stats`, // key 前缀误伤守卫
	}
	for _, in := range lines {
		if out := Redact(in); out != in {
			t.Fatalf("良性行被改写\n输入: %s\n输出: %s", in, out)
		}
	}
}

// TestWriterRedactsAcrossChunkBoundary 破坏即红对偶（写侧）：样本被 Write
// 分块切开（pipe copier 真实形态），拼接后的出口行仍无泄漏。
func TestWriterRedactsAcrossChunkBoundary(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	line := `provider failed key=` + fakeOpenAIKey + ` retry=1` + "\n"
	mid := strings.Index(line, fakeOpenAIKey) + 5
	if _, err := w.Write([]byte(line[:mid])); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(line[mid:])); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.Contains(out, fakeOpenAIKey) {
		t.Fatalf("分块写泄漏: %s", out)
	}
	if !strings.Contains(out, "sk-[redacted]") {
		t.Fatalf("脱敏形态缺失: %s", out)
	}
}

// TestWriterDropsOverlongLine 硬边界 stance：超长行整体丢弃出占位符，
// 绝不原样穿透（哪怕其中没有命中规则）。
func TestWriterDropsOverlongLine(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	big := strings.Repeat("x", maxBufferedLine+16) + "\n" + "after\n"
	if n, err := w.Write([]byte(big)); err != nil || n != len(big) {
		t.Fatalf("Write 合同破坏 n=%d err=%v", n, err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.Contains(out, strings.Repeat("x", 64)) {
		t.Fatalf("超长行原样穿透")
	}
	if !strings.Contains(out, "[obsredact: dropped overlong line]") || !strings.Contains(out, "after\n") {
		t.Fatalf("占位/后续行缺失: %q", out[:min(200, len(out))])
	}
}

// TestWriterCloseFlushesPartial Close 把残余半行（脱敏后）落盘。
func TestWriterCloseFlushesPartial(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if _, err := w.Write([]byte("tail token=" + fakeToken)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "tail token=[redacted]" {
		t.Fatalf("半行收口错误: %q", buf.String())
	}
}

// TestWriterClosedRejects Close 后再写报错不透传。
func TestWriterClosedRejects(t *testing.T) {
	w := NewWriter(&bytes.Buffer{})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("x")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("期望 ErrClosed, got %v", err)
	}
}

// TestSlogTextHandlerThroughWriter 出口真实形态：slog TextHandler 渲染行经
// Writer 后凭据样本无泄漏（applog/servelog 接线的等价断言）。
func TestSlogTextHandlerThroughWriter(t *testing.T) {
	var buf bytes.Buffer
	h := slog.NewTextHandler(NewWriter(&buf), nil)
	slog.New(h).Info("provider diagnostics",
		"feature", "turn-trace",
		"key", fakeOpenAIKey,
		"home", `C:\Users\yinji\AppData\Roaming\reasonix`,
	)
	out := buf.String()
	if strings.Contains(out, fakeOpenAIKey) || strings.Contains(out, "yinji") {
		t.Fatalf("slog 出口泄漏: %s", out)
	}
	if !strings.Contains(out, "feature=turn-trace") {
		t.Fatalf("普通字段被破坏: %s", out)
	}
}
