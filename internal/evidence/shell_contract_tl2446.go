package evidence

// tl2446 管道形态分类器：门禁判定形态窄拦截 + 警告不拦截。
// 竞品实证（Claude Code/Codex/Gemini CLI/Aider/OpenHands）对内联解释器+管道
// 全不拦；真风险只在「退出码被当作通过/失败判定」的门禁形态。

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"reasonix/internal/shellparse"
	"reasonix/internal/shellsafe"
)

// gatePipeTailViewers 是末段会让退出码换人的管道 viewer 清单（tl2446）。
var gatePipeTailViewers = map[string]bool{
	"tail": true, "head": true, "grep": true, "less": true, "tee": true,
}

// BashToolCallGatePipeViewer reports the gate-check shape (tl2446 窄拦截):
// a host-recognized verifier piped into a tail/head/grep/less/tee FINAL
// stage — the one shape where hiding a verifier's status has real cost.
// Only genuine pipes (`|`/`|&`) count: `&&` short-circuits and reports the
// failing stage, so `go test ./... && tail -5` stays allowed.
func BashToolCallGatePipeViewer(args json.RawMessage) bool {
	command, ok := bashCommandFromArgs(args)
	if !ok {
		return false
	}
	return bashCommandGatePipeViewer(command)
}

func bashCommandGatePipeViewer(command string) bool {
	if pipe, ok := shellparse.HasTopLevelPipe(command); !ok || !pipe {
		return false
	}
	segments, _, ok := shellparse.SplitTopLevel(command)
	if !ok || len(segments) < 2 {
		return false
	}
	if !bashSegmentHeadIsViewer(segments[len(segments)-1]) {
		return false
	}
	for _, segment := range segments[:len(segments)-1] {
		if bashSegmentIsVerifierLoose(segment) {
			return true
		}
	}
	return false
}

// bashSegmentIsVerifierLoose 复用 bashMayMutate 的两路验证器判定：argv 可
// 解析走精确分类，不可解析（go test ./... 的包模式）走宽松段头兜底。
func bashSegmentIsVerifierLoose(segment string) bool {
	normalized, _ := shellsafe.NormalizeBashSafeRedirectsForMatch(segment)
	if normalized == "" {
		normalized = segment
	}
	if fields, ok := bashStaticArgv(normalized); ok {
		return bashSegmentIsVerification(fields)
	}
	return bashBaseLooksLikeVerification(normalized)
}

// bashSegmentHeadIsViewer reports whether the segment's command word is one
// of the pipe-tail viewers; an unparseable tail is never classified on a
// guess (parse failure → false).
func bashSegmentHeadIsViewer(segment string) bool {
	normalized, _ := shellsafe.NormalizeBashSafeRedirectsForMatch(segment)
	argv, malformed := shellparse.StaticFields(normalized)
	if malformed != "" || len(argv) == 0 {
		return false
	}
	base := strings.ToLower(filepath.Base(argv[0]))
	return gatePipeTailViewers[base]
}

// BashToolCallPipeExitAdvisory reports whether the command's pipe semantics
// warrant the post-execution exit-status advisory (tl2446 警告不拦截): a
// viewer stands as the final piped stage, or an inline interpreter runs in a
// non-final stage. Verifier-terminal pipelines (the recommended read-only
// extraction form `tail … | node --check -`) get no advisory.
func BashToolCallPipeExitAdvisory(args json.RawMessage) bool {
	command, ok := bashCommandFromArgs(args)
	if !ok {
		return false
	}
	if pipe, ok := shellparse.HasTopLevelPipe(command); !ok || !pipe {
		return false
	}
	segments, _, ok := shellparse.SplitTopLevel(command)
	if !ok || len(segments) < 2 {
		return false
	}
	if bashSegmentHeadIsViewer(segments[len(segments)-1]) {
		return true
	}
	for i := 0; i < len(segments)-1; i++ {
		if bashSegmentUsesOpaqueInlineInterpreter(segments[i]) {
			return true
		}
	}
	return false
}

// PipeExitAdvisoryMessage 是放行结果附的一行提醒（tl2446 任务书规定文案）。
const PipeExitAdvisoryMessage = "注意：本命令管道退出码=末段的退出码，前段失败不可见；若退出码将作为通过/失败判定，请改写为 `cmd > log 2>&1; echo EXIT=$?` 或加 `set -o pipefail`"

// GatePipeViewerBlockMessage is the narrow-deny text with a copyable rewrite.
// The rewrite is the pipefail form — not `cmd > log 2>&1; echo EXIT=$?`:
// for a host-recognized verifier that redirect form is itself blocked by the
// mask_exit preflight, so suggesting it would hand the model a command the
// host refuses (错误文案给的「下一步」必须已存在).
func GatePipeViewerBlockMessage(args json.RawMessage) string {
	command, _ := bashCommandFromArgs(args)
	rewrite := command
	if rewrite == "" {
		rewrite = "<verifier> | <viewer>"
	}
	return "blocked: 本命令是门禁判定形态——测试/构建类命令经管道把退出码让给了末段的 viewer（tail/head/grep/less/tee），" +
		"管道退出码=末段退出码，验证器失败会被末段吞掉、工具结果看起来像通过。" +
		"可复制改写：`set -o pipefail; " + rewrite + "`（pipefail 下退出码取首个非零段，前段失败可见）；" +
		"或把验证器单独执行、让其退出码作为工具结果。"
}
