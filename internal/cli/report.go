package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/contracts"
	"reasonix/internal/i18n"
)

var sendCLIReport = contracts.SendCrashReport

func reportCommand(args []string) int {
	return reportCommandWithIO(args, cliIsInteractive(), os.Stdin, os.Stdout, os.Stderr)
}

func reportCommandWithIO(args []string, interactive bool, in io.Reader, out, errOut io.Writer) int {
	home := config.ReasonixHomeDir()
	action := ""
	id := ""
	if len(args) > 0 {
		action = strings.ToLower(strings.TrimSpace(args[0]))
	}
	if len(args) > 1 {
		id = strings.TrimSpace(args[1])
	}
	if len(args) > 2 {
		reportUsage(errOut)
		return 2
	}

	switch action {
	case "list":
		if id != "" {
			reportUsage(errOut)
			return 2
		}
		reports, err := contracts.ListCrashReports(home)
		if err != nil {
			fmt.Fprintln(errOut, i18n.M.ErrorPrefix, err)
			return 1
		}
		if len(reports) == 0 {
			fmt.Fprintln(out, i18n.M.ReportNoPending)
			return 0
		}
		for _, pending := range reports {
			fmt.Fprintf(out, "%s  %s  %s/%s  %s\n", pending.ID, pending.CapturedAt().Format(time.RFC3339), pending.Report.OS, pending.Report.Arch, pending.Report.Version)
		}
		return 0
	case "show":
		return showCLIReport(home, id, out, errOut)
	case "send":
		pending, err := loadCLIReport(home, id, errOut)
		if err != nil {
			return reportLoadResult(err, out)
		}
		return sendPendingCLIReport(home, pending, out, errOut)
	case "delete":
		pending, err := loadCLIReport(home, id, errOut)
		if err != nil {
			return reportLoadResult(err, out)
		}
		if err := contracts.RemoveCrashReport(home, pending.ID); err != nil {
			fmt.Fprintln(errOut, i18n.M.ErrorPrefix, err)
			return 1
		}
		fmt.Fprintf(out, i18n.M.ReportDeletedFmt+"\n", pending.ID)
		return 0
	case "":
		pending, err := loadCLIReport(home, "", errOut)
		if err != nil {
			return reportLoadResult(err, out)
		}
		if rc := printCLIReport(pending, out, errOut); rc != 0 {
			return rc
		}
		if !interactive {
			fmt.Fprintf(out, "\n"+i18n.M.ReportPreviewOnlyFmt+"\n", pending.ID)
			return 0
		}
		// tl2262: with no configured crash_report_endpoint (the default — the
		// upstream crash.reasonix.io endpoint is NXDOMAIN) there is nothing to
		// consent to. Show the review, say so, keep the report local.
		if cfg, cfgErr := config.Load(); cfgErr != nil {
			fmt.Fprintln(errOut, i18n.M.ErrorPrefix, fmt.Sprintf(i18n.M.ReportConfigFailedFmt, cfgErr))
			return 1
		} else if crashReportSendEndpoint(cfg) == "" {
			fmt.Fprintln(out, i18n.M.ReportEndpointUnconfigured)
			return 0
		}
		answer := ask(bufio.NewScanner(in), out, "\n"+i18n.M.ReportSendPrompt, "y/N")
		if !strings.EqualFold(strings.TrimSpace(answer), "y") && !strings.EqualFold(strings.TrimSpace(answer), "yes") {
			fmt.Fprintln(out, i18n.M.ReportKept)
			return 0
		}
		return sendPendingCLIReport(home, pending, out, errOut)
	default:
		reportUsage(errOut)
		return 2
	}
}

func loadCLIReport(home, id string, errOut io.Writer) (contracts.PendingCrashReport, error) {
	pending, err := contracts.LoadCrashReport(home, id)
	if err != nil {
		if !errors.Is(err, contracts.ErrNoCrashReports) {
			fmt.Fprintln(errOut, i18n.M.ErrorPrefix, err)
		}
		return contracts.PendingCrashReport{}, err
	}
	return pending, nil
}

func showCLIReport(home, id string, out, errOut io.Writer) int {
	pending, err := loadCLIReport(home, id, errOut)
	if err != nil {
		return reportLoadResult(err, out)
	}
	return printCLIReport(pending, out, errOut)
}

func reportLoadResult(err error, out io.Writer) int {
	if errors.Is(err, contracts.ErrNoCrashReports) {
		fmt.Fprintln(out, i18n.M.ReportNoPending)
		return 0
	}
	return 1
}

func printCLIReport(pending contracts.PendingCrashReport, out, errOut io.Writer) int {
	preview, err := contracts.PreviewCrashReport(pending.Report)
	if err != nil {
		fmt.Fprintln(errOut, i18n.M.ErrorPrefix, err)
		return 1
	}
	fmt.Fprintf(out, i18n.M.ReportHeaderFmt+"\n"+i18n.M.ReportCapturedFmt+"\n\n%s\n", pending.ID, pending.CapturedAt().Format(time.RFC3339), preview)
	return 0
}

// crashReportSendEndpoint derives the CLI report-send ingest URL from the
// configured [telemetry] crash_report_endpoint base (tl2262). Empty — the
// default — means sending is disabled: the upstream crash.reasonix.io
// endpoint is NXDOMAIN and no URL is hardcoded anymore.
func crashReportSendEndpoint(cfg *config.Config) string {
	base := strings.TrimSpace(cfg.CrashReportEndpoint())
	if base == "" {
		return ""
	}
	return strings.TrimRight(base, "/") + "/v1/report"
}

func sendPendingCLIReport(home string, pending contracts.PendingCrashReport, out, errOut io.Writer) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(errOut, i18n.M.ErrorPrefix, fmt.Sprintf(i18n.M.ReportConfigFailedFmt, err))
		return 1
	}
	endpoint := crashReportSendEndpoint(cfg)
	if endpoint == "" {
		fmt.Fprintln(out, i18n.M.ReportEndpointUnconfigured)
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := sendCLIReport(ctx, pending.Report, cfg.NetworkProxySpec(), endpoint); err != nil {
		if errors.Is(err, contracts.ErrCrashReportEndpointUnset) {
			// Defensive second gate — the check above should have caught it.
			fmt.Fprintln(out, i18n.M.ReportEndpointUnconfigured)
			return 0
		}
		fmt.Fprintln(errOut, i18n.M.ErrorPrefix, fmt.Sprintf(i18n.M.ReportUploadFailedFmt, err))
		return 1
	}
	if err := contracts.RemoveCrashReport(home, pending.ID); err != nil {
		fmt.Fprintln(errOut, i18n.M.ErrorPrefix, fmt.Sprintf(i18n.M.ReportSentDeleteFailedFmt, err))
		return 1
	}
	fmt.Fprintf(out, i18n.M.ReportSentFmt+"\n", pending.ID)
	return 0
}

func reportUsage(w io.Writer) {
	fmt.Fprintln(w, i18n.M.ReportUsageBody)
}
