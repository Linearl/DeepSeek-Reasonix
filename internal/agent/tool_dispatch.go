package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"reasonix/internal/evidence"
	"reasonix/internal/tool"
)

func (a *Agent) dispatchResolvedTool(ctx context.Context, plan *toolCallPlan) (result string, images []string, execution *tool.ShellExecution, err error) {
	result, images, execution, err = a.invokeResolvedTool(ctx, plan)
	if err == nil || ctx.Err() != nil || !plan.readOnly || !isTransientToolError(err) {
		return result, images, execution, err
	}
	if plan.effects.StateMutation {
		return result, images, execution, err
	}
	retryResult, retryImages, retryExec, retryErr := a.invokeResolvedTool(ctx, plan)
	if retryExec != nil {
		execution = retryExec
	}
	return retryResult, retryImages, execution, retryErr
}

// The paging prefix cannot prove a write. Bind editable ranges to the
// writer's bounded raw snapshot without changing the delivered window.
func (a *Agent) requiresFullReadSnapshot(plan *toolCallPlan) bool {
	if plan.evidenceName == "read_file" && a.reads.gates && a.task.ledger != nil && registryHasWriterTools(a.svc.tools) {
		return true
	}
	if !a.readPipelineActive() || plan.readTaskID == "" {
		return false
	}
	ob, ok := a.turn.readShadow.coord.Get(plan.readTaskID)
	return ok && ob.Requirement.WholeFile
}

func (a *Agent) invokeResolvedTool(ctx context.Context, plan *toolCallPlan) (result string, images []string, execution *tool.ShellExecution, err error) {
	runTool, runArgs := plan.runTool, plan.runArgs
	if reader, ok := runTool.(tool.ReadExecutor); ok {
		start := time.Now()
		readCtx, cancel := context.WithTimeout(ctx, a.readTimeRemaining(plan.readTaskID))
		defer cancel()
		if a.requiresFullReadSnapshot(plan) {
			readCtx = tool.WithFullReadSnapshot(readCtx)
		}
		var env tool.ReadResultEnvelope
		result, env, err = reader.ExecuteRead(readCtx, runArgs)
		if err == nil {
			err = readCtx.Err()
		}
		plan.readActiveMillis += max(1, time.Since(start).Milliseconds())
		if err == nil && plan.readSnapshot != "" && env.Source.Snapshot != plan.readSnapshot {
			return "", nil, nil, &tool.OperationError{Diagnostic: tool.OperationDiagnostic{Code: tool.ReadSourceChanged, Path: env.Source.CanonicalPath, ExpectedSnapshot: plan.readSnapshot, ActualSnapshot: env.Source.Snapshot, Recovery: "restart the read with a fresh explicit range"}, Cause: fmt.Errorf("read source changed")}
		}
		if errors.Is(err, context.DeadlineExceeded) {
			err = &tool.OperationError{Diagnostic: tool.OperationDiagnostic{Code: tool.ReadHardStop, Path: readPathArg(runArgs), Recovery: "automatic read time exhausted; inspect a bounded range"}, Cause: err}
		}
		if err == nil {
			plan.readEnvelope = &env
		}
		return result, nil, nil, err
	}
	if de, ok := runTool.(tool.DetailedExecutor); ok {
		var detailed tool.DetailedResult
		detailed, err = de.ExecuteDetailed(ctx, runArgs)
		result, images, execution = detailed.Output, detailed.Images, detailed.Execution
		if execution != nil && plan.verification {
			switch {
			case err != nil || (execution.ExitCode != nil && *execution.ExitCode != 0):
				execution.Verification = tool.ShellVerificationFailed
			case execution.ExitCode == nil:
				// tl2392: an exit code that never arrived (background start,
				// timeout migration) is not a completed verification — do not
				// masquerade it as passed while the run may still be in flight.
				execution.Verification = tool.ShellVerificationNotRun
			default:
				// tl2392: an exit-0 test run whose own summary shows no test
				// case executed is withheld evidence, not a pass; unrecognized
				// shapes stay fail-open and static checks are never downgraded.
				execution.Verification = tool.ShellVerificationPassed
				if evidence.IsNoTestsRun(bashCommandFromArgs(plan.evidenceArgs), detailed.Output) {
					execution.Verification = tool.ShellVerificationNoTests
				}
			}
		} else if execution != nil && execution.Verification == "" {
			execution.Verification = tool.ShellVerificationNotVerification
		}
		if execution != nil && evidence.BashCommandMayBeOpaqueMutation(runArgs) &&
			execution.MutationRisk == tool.ShellMutationMayHaveCompleted {
			execution.MutationRisk = tool.ShellMutationUnknown
		}
		return result, images, execution, err
	}
	if it, ok := runTool.(tool.ImageTool); ok {
		result, images, err = it.ExecuteWithImages(ctx, runArgs)
		return result, images, execution, err
	}
	result, err = runTool.Execute(ctx, runArgs)
	var missing *os.PathError
	if errors.Is(err, os.ErrNotExist) && errors.As(err, &missing) {
		err = &tool.OperationError{Diagnostic: tool.OperationDiagnostic{Code: tool.WriteTargetAbsent, Path: missing.Path, Recovery: "read the target at its current path, or create a new file when required"}, Cause: err}
	}
	return result, images, execution, err
}

func isTransientToolError(err error) bool {
	if err == nil {
		return false
	}
	var classified interface{ RetryableToolError() bool }
	if errors.As(err, &classified) {
		return classified.RetryableToolError()
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, token := range []string{
		"execution may have completed", "execution result is unknown",
		"after dispatch", "was not retried",
	} {
		if strings.Contains(msg, token) {
			return false
		}
	}
	for _, token := range []string{
		"timeout", "temporar", "connection reset", "connection refused",
		"broken pipe", "eof", "i/o timeout", "tls handshake", "unavailable",
	} {
		if strings.Contains(msg, token) {
			return true
		}
	}
	return false
}
