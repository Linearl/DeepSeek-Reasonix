package builtin

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"reasonix/internal/shellparse"
	"reasonix/internal/shellrun"
	"reasonix/internal/tool"
)

// tl2250: conservative bash read backfill. A successful, UNTRUNCATED,
// single-command read from the shell's safe list (cat / head / tail / sed -n
// print / grep exit 0) files a read observation for the file it read, so a
// follow-up edit passes the write gate without a separate read_file — the
// zcode bash-read-file-state-parity behavior. Everything else stays closed:
// pipes, redirections, multiple commands, variable or glob arguments, byte
// counts, truncated stdout, and any non-zero exit all skip the filing (the
// safe direction is never to backfill; the model then just reads the file
// normally).

// bashReadBackMaxLines bounds the whole-file backfill the same way the edit
// readBack evidence face does: past the agent's own whole-file evidence scan
// bound the observation degrades to "no evidence" instead of retaining tens
// of thousands of line digests a cat call would authorize in bulk.
const bashReadBackMaxLines = maxReadBackEvidenceLines

// sedPrintScript accepts only `Np` / `N,Mp` — a pure line-range print with no
// regex address, no `d`/`s` verbs, no `;`, no `$`. Anything else a sed script
// could do (in particular -i writes) is rejected by the flag whitelist before
// this pattern is ever consulted.
var sedPrintScript = regexp.MustCompile(`^([0-9]+)(?:,([0-9]+))?p$`)

// parsePositiveCount parses a bare decimal count. `+5` is refused: `tail -n
// +5` means "from line 5 on", not "the last 5 lines" — a different window
// than the anchor this parser models, so it is refused rather than guessed.
func parsePositiveCount(s string) (int, bool) {
	if s == "" || strings.HasPrefix(s, "+") {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.Atoi(s)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

// positiveCountArg accepts `-n N`, `-nN`, `-N`, `--lines=N` and `--lines N`
// shapes for head/tail and returns N>0. Byte counts (-c/--bytes) never match
// here: a cut mid-line proves nothing about whole lines.
func positiveCountArg(argv []string, i int) (n, next int, ok bool) {
	next = i + 1
	arg := argv[i]
	switch {
	case arg == "-n" || arg == "--lines":
		if next >= len(argv) {
			return 0, 0, false
		}
		v, ok := parsePositiveCount(argv[next])
		if !ok {
			return 0, 0, false
		}
		return v, next + 1, true
	case strings.HasPrefix(arg, "-n"):
		v, ok := parsePositiveCount(strings.TrimPrefix(arg, "-n"))
		if !ok {
			return 0, 0, false
		}
		return v, next, true
	case strings.HasPrefix(arg, "--lines="):
		v, ok := parsePositiveCount(strings.TrimPrefix(arg, "--lines="))
		if !ok {
			return 0, 0, false
		}
		return v, next, true
	case strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--"):
		v, ok := parsePositiveCount(strings.TrimPrefix(arg, "-"))
		if !ok {
			return 0, 0, false
		}
		return v, next, true
	}
	return 0, 0, false
}

// bashReadWindow is the backfill plan derived from a whitelisted command.
type bashReadWindow struct {
	// full selects the whole-file window (cat, grep exit 0).
	full bool
	// head/tail counts. tail anchors to the last count lines.
	headLines, tailLines int
	// sed explicit 1-based inclusive line span.
	spanStart, spanEnd int
}

// classifyBashRead maps a parsed static argv onto a backfill plan. ok=false
// keeps the pre-tl2250 behavior: bash reads file nothing.
func classifyBashRead(argv []string) (w bashReadWindow, ok bool) {
	if len(argv) < 2 {
		return bashReadWindow{}, false
	}
	switch filepath.Base(argv[0]) {
	case "cat":
		flags := 0
		for _, arg := range argv[1:] {
			if strings.HasPrefix(arg, "-") {
				// Only line-numbering flags: they prefix line numbers but
				// never rewrite content.
				if arg == "-n" || arg == "--number" || arg == "-b" || arg == "--number-nonblank" {
					flags++
					continue
				}
				return bashReadWindow{}, false
			}
		}
		if len(argv)-1-flags != 1 {
			return bashReadWindow{}, false
		}
		return bashReadWindow{full: true}, true
	case "head":
		return classifyHeadTail(argv[1:], true)
	case "tail":
		return classifyHeadTail(argv[1:], false)
	case "sed":
		return classifySedRead(argv[1:])
	case "grep", "egrep", "fgrep":
		// zcode parity: a grep that exits zero proves the file was there and
		// readable; the backfill is the whole file (the model saw at least the
		// matching lines). No flags at all — -r would sweep directories, -l
		// changes what the output names, anything else grows the audit face.
		if len(argv) != 3 || strings.HasPrefix(argv[1], "-") || strings.HasPrefix(argv[2], "-") {
			return bashReadWindow{}, false
		}
		return bashReadWindow{full: true}, true
	}
	return bashReadWindow{}, false
}

func classifyHeadTail(args []string, head bool) (bashReadWindow, bool) {
	w := bashReadWindow{}
	i := 0
	count := 0
	for i < len(args) {
		arg := args[i]
		if arg == "--" {
			return bashReadWindow{}, false
		}
		if strings.HasPrefix(arg, "-") {
			n, next, ok := positiveCountArg(args, i)
			if !ok || count > 0 {
				return bashReadWindow{}, false
			}
			count = n
			i = next
			continue
		}
		break
	}
	paths := args[i:]
	if count <= 0 || len(paths) != 1 {
		return bashReadWindow{}, false
	}
	if head {
		w.headLines = count
	} else {
		w.tailLines = count
	}
	return w, true
}

func classifySedRead(args []string) (bashReadWindow, bool) {
	// `-n` (or its long forms) must come first; every other flag is rejected —
	// above all -i/-e/-f and their long forms, which could write or inject.
	if len(args) < 2 {
		return bashReadWindow{}, false
	}
	switch args[0] {
	case "-n", "--quiet", "--silent":
	default:
		return bashReadWindow{}, false
	}
	script, paths := args[1], args[2:]
	if strings.HasPrefix(script, "-") {
		return bashReadWindow{}, false
	}
	if len(paths) != 1 || strings.HasPrefix(paths[0], "-") {
		return bashReadWindow{}, false
	}
	m := sedPrintScript.FindStringSubmatch(script)
	if m == nil {
		return bashReadWindow{}, false
	}
	start, err1 := strconv.Atoi(m[1])
	w := bashReadWindow{spanStart: start, spanEnd: start}
	if err1 != nil || start < 1 {
		return bashReadWindow{}, false
	}
	if m[2] != "" {
		end, err2 := strconv.Atoi(m[2])
		if err2 != nil || end < start {
			return bashReadWindow{}, false
		}
		w.spanEnd = end
	}
	return w, true
}

// backfillBashReadEvidence files the read observation for a completed,
// successful foreground bash call. Every refusal path is silent: this only
// ever WIDENS what the model may edit without a re-read, and a missed
// backfill just costs one read_file.
func backfillBashReadEvidence(ctx context.Context, command, workDir, out string) {
	if ctx == nil || strings.TrimSpace(command) == "" {
		return
	}
	// The model must have seen the whole stdout. The 10 MiB collector embeds
	// an explicit marker when it clipped; a truncated cat proves nothing.
	if out != "" && strings.Contains(out, shellrun.CombinedOutputTruncatedMarker()) {
		return
	}
	// Single static command: no pipes, lists, redirections, assignments,
	// background, or runtime expansions (ParseStaticCommand's default policy),
	// and no unquoted glob (StaticWord passes `*` literals through).
	cmd, staticErr := shellparse.ParseStaticCommand(command, shellparse.StaticCommandPolicy{})
	if staticErr != nil || len(cmd.Argv) < 2 {
		return
	}
	argv := cmd.Argv
	if shellparse.ContainsUnquotedGlob(command) {
		return
	}
	w, ok := classifyBashRead(argv)
	if !ok {
		return
	}
	path := argv[len(argv)-1]
	abs, err := bashReadPath(workDir, path)
	if err != nil {
		return
	}
	src, err := readEditSource(ctx, nil, abs)
	if err != nil {
		return // missing/unreadable file: nothing to backfill
	}
	lines := splitReadBackLines(src.content)
	if len(lines) == 0 || len(lines) > bashReadBackMaxLines {
		return
	}
	start, end := bashBackfillSpan(w, len(lines))
	if start < 1 || end < start || end > len(lines) {
		return
	}
	obs := &tool.ReadBackObservation{
		Path:       abs,
		StartLine:  start,
		LineHashes: lineHashes(lines[start-1 : end]),
		// The shell read the file from disk; bind the evidence to exactly the
		// content on disk at read time. Any later change (the model's own edit
		// or an outside one) shifts the snapshot and the stale rejection
		// stands.
		Snapshot:   src.readSnapshot(abs),
		WindowOnly: true,
	}
	tool.CollectReadBackObservation(ctx, obs)
}

// bashBackfillSpan resolves the plan to a 1-based inclusive window.
func bashBackfillSpan(w bashReadWindow, total int) (start, end int) {
	switch {
	case w.full:
		return 1, total
	case w.headLines > 0:
		return 1, min(w.headLines, total)
	case w.tailLines > 0:
		return max(1, total-w.tailLines+1), total
	default:
		return w.spanStart, min(w.spanEnd, total)
	}
}

// bashReadPath resolves the last argv field against the session work dir (the
// bash tool always launches there; a cd inside one command has no cross-command
// effect). Windows drive letters keep their backslashes as the shell delivered
// them — StaticWord already consumed bash escapes, so argv is exactly what the
// read command resolved.
func bashReadPath(workDir, path string) (string, error) {
	base := filepath.Base(path)
	if base == "." || base == ".." || base == "/" || base == string(filepath.Separator) {
		return "", filepath.ErrBadPattern
	}
	if !filepath.IsAbs(path) {
		dir := workDir
		if dir == "" {
			var err error
			if dir, err = os.Getwd(); err != nil {
				return "", err
			}
		}
		path = filepath.Join(dir, path)
	}
	return filepath.Clean(path), nil
}
