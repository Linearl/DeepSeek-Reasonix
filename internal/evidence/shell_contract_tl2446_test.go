package evidence

import (
	"encoding/json"
	"strings"
	"testing"
)

// tl2446 判定器级测试：门禁判定形态（窄拦截）、警告形态（放行+提醒）、
// 以及普通形态的双向排除。

func TestBashToolCallGatePipeViewerTl2446(t *testing.T) {
	cases := []struct {
		command string
		want    bool
	}{
		// 任务书验收②：门禁形态 → deny。
		{command: `go test ./... | tail -5`, want: true},
		// 验证器在中间段同样成立（grep 过滤后再 tail 仍吞退出码）。
		{command: `go test ./... | grep FAIL | tail -3`, want: true},
		{command: `npm test | head -20`, want: true},
		{command: `cargo test | grep -c ok`, want: true},
		// 排除面：普通命令、无验证器、viewer 不在清单、非 pipe 连接。
		{command: `ls | grep foo`, want: false},
		{command: `cat server.log | tail -5`, want: false},
		{command: `python3 -c 'print(1)' | wc -l`, want: false},
		{command: `go test ./... | wc -l`, want: false},
		{command: `go test ./...; tail -5`, want: false},
		// && 短路：失败步状态如实上报，无遮蔽，不拦。
		{command: `go test ./... && tail -5`, want: false},
		{command: `go test ./...`, want: false},
	}
	for _, tt := range cases {
		args, err := json.Marshal(map[string]string{"command": tt.command})
		if err != nil {
			t.Fatal(err)
		}
		if got := BashToolCallGatePipeViewer(args); got != tt.want {
			t.Errorf("GatePipeViewer(%q)=%v want %v", tt.command, got, tt.want)
		}
	}
}

func TestBashToolCallPipeExitAdvisoryTl2446(t *testing.T) {
	cases := []struct {
		command string
		want    bool
	}{
		// 任务书验收③：警告形态——内联解释器接管道。
		{command: `python3 -c 'print(1)' | wc -l`, want: true},
		{command: `node -e 'console.log(1)' | tee out.txt`, want: true},
		// viewer 末段（竞品示例 cmd | tail）。
		{command: `cat server.log | tail -5`, want: true},
		{command: `ls | grep foo`, want: true},
		// 末段=验证器的只读抽取管道（推荐形态）不提示。
		{command: `tail -n +2 snake.js | head -n 20 | node --check -`, want: false},
		// 无管道 / && 短路不提示。
		{command: `python3 -c 'print(1)'`, want: false},
		{command: `go build ./... && go test ./...`, want: false},
		{command: `ls -la`, want: false},
	}
	for _, tt := range cases {
		args, err := json.Marshal(map[string]string{"command": tt.command})
		if err != nil {
			t.Fatal(err)
		}
		if got := BashToolCallPipeExitAdvisory(args); got != tt.want {
			t.Errorf("PipeExitAdvisory(%q)=%v want %v", tt.command, got, tt.want)
		}
	}
}

// TestPipeExitAdvisoryMessageSemanticsTl2446 钉住任务书文案的「退出码=末段」
// 语义与两条改写路径，防止文案退化丢语义。
func TestPipeExitAdvisoryMessageSemanticsTl2446(t *testing.T) {
	if !strings.Contains(PipeExitAdvisoryMessage, "退出码=末段") {
		t.Errorf("advisory lost the exit-status-is-last-stage semantics: %q", PipeExitAdvisoryMessage)
	}
	if !strings.Contains(PipeExitAdvisoryMessage, "set -o pipefail") {
		t.Errorf("advisory lost the pipefail rewrite: %q", PipeExitAdvisoryMessage)
	}
}

// TestGatePipeViewerBlockMessageCarriesRewriteTl2446 钉住 deny 文案的可复制
// 改写（pipefail 形态 + 原命令全文）。
func TestGatePipeViewerBlockMessageCarriesRewriteTl2446(t *testing.T) {
	args, _ := json.Marshal(map[string]string{"command": "go test ./... | tail -5"})
	msg := GatePipeViewerBlockMessage(args)
	if !strings.Contains(msg, "set -o pipefail; go test ./... | tail -5") {
		t.Errorf("deny message lacks the copyable pipefail rewrite of the original command: %q", msg)
	}
	if !strings.Contains(msg, "末段") {
		t.Errorf("deny message lost the last-stage semantics: %q", msg)
	}
}
