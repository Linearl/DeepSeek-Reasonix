package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	fileenc "reasonix/internal/fileutil/encoding"
	"reasonix/internal/sandbox"
	"reasonix/internal/tool"
)

func init() { tool.RegisterBuiltin(writeFile{}) }

// writeFile writes a file. roots, when non-empty, confines the target to the
// workspace (see confine); guard rejects Reasonix session-data targets even
// inside the roots (see SessionDataGuard); the zero value registered at init is
// unconfined and is overridden per run by ConfineWriters. workDir, when
// non-empty, is the directory a relative path resolves against (see resolveIn).
type writeFile struct {
	roots   []string
	rootSet *sandbox.WritableRootSet
	guard   SessionDataGuard
	managed ManagedConfigPaths
	workDir string
	// overlay, when non-nil, routes the write through the host transport so an
	// open editor buffer updates too. Consulted only after write confinement,
	// and only for plain-UTF-8 targets (the overlay is text-only, so non-UTF-8
	// files keep the local encoding-preserving path).
	overlay FileOverlay
	// receipt is an optional per-runtime effect hook. hadPrior means an existing
	// file was overwritten; prior is its previous content.
	receipt func(path string, hadPrior bool, prior []byte)
}

func (writeFile) Name() string { return "write_file" }

func (writeFile) Description() string {
	return "Write content to a file at the given path (overwriting existing content). Creates parent directories as needed."
}

// tl1613: guidance for write_file's optional description argument (collapsed
// card title; pre-escaped for direct JSON embedding).
const writeFileDescriptionFieldPrompt = `One line in the user's language saying what this file is for - e.g. \"Add regression test for the bash description field\". Do not echo the content or the path: the user reads this description, often without seeing the body. Avoid words like \"complex\" or \"risk\".`

func (writeFile) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":"File path"},"description":{"type":"string","description":"` + writeFileDescriptionFieldPrompt + `"},"content":{"type":"string","description":"Full content to write"},` + expectedContentSchemaField() + `,"source_token":{"type":"string","description":"Optional: the source_token printed by the read_file that showed you this file. Citing it names the exact version you are editing, so a change made outside this session is caught instead of silently overwritten. The token is optional: omit it and the host checks this write against every window you have read this turn; a cited token must cover every line this write replaces."}},"required":["path","content"]}`)
}

func (writeFile) ReadOnly() bool { return false }

func (w writeFile) DeclareWriteAccess(args json.RawMessage) (tool.WriteAccessDeclaration, error) {
	return declareFilePathWriteAccess(w.workDir, args)
}

// DeclareEvidenceTarget requires whole-file evidence only when the write would
// replace existing content; creating a new file has no prior content to see.
func (w writeFile) DeclareEvidenceTarget(ctx context.Context, args json.RawMessage) (tool.EvidenceTargetInfo, error) {
	var p struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return tool.EvidenceTargetInfo{}, fmt.Errorf("invalid args: %w", err)
	}
	if strings.TrimSpace(p.Path) == "" {
		return tool.EvidenceTargetInfo{}, fmt.Errorf("path is required")
	}
	path, err := sanitizePreviewTarget(ctx, w.workDir, p.Path, w.rootSet, w.roots, w.guard, w.managed)
	if err != nil {
		return tool.EvidenceTargetInfo{}, err
	}
	src, err := readEditSource(ctx, w.overlay, path)
	if os.IsNotExist(err) {
		return tool.EvidenceTargetInfo{Path: path, Absent: true}, nil
	}
	if err != nil {
		return tool.EvidenceTargetInfo{}, err
	}
	if err := src.assertUnchanged(ctx, w.overlay, path); err != nil {
		return tool.EvidenceTargetInfo{}, err
	}
	info := tool.EvidenceTargetInfo{Path: path, WholeFile: true, Snapshot: src.readSnapshot(path), SourceTextDigest: digestText(src.content)}
	if src.content == "" {
		info.WholeFile = false
		return info, nil
	}
	lines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(src.content, "\r\n", "\n"), "\n"), "\n")
	info.Ranges = []tool.ReadRange{{Start: 0, End: len(lines)}}
	for _, line := range lines {
		info.Hashes = append(info.Hashes, digestText(line))
	}
	return info, nil
}

func (w writeFile) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Path     string `json:"path"`
		Content  string `json:"content"`
		Expected string `json:"expected"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if p.Path == "" {
		return "", fmt.Errorf("path is required")
	}
	path, err := sanitizeWriteTarget(ctx, w.workDir, p.Path, w.rootSet, w.roots, w.guard, w.managed)
	if err != nil {
		return "", err
	}
	p.Path = path
	if err := checkOptimisticExpected(ctx, w.overlay, p.Path, p.Expected, "write_file"); err != nil {
		return "", err
	}
	// Preserve the existing file's encoding (GBK/UTF-16/BOM) on overwrite instead
	// of always writing UTF-8, which would silently corrupt a non-UTF-8 file. A
	// missing file yields enc=UTF8 — the right default for a new one. Reading via
	// the overlay makes the no-op check see the same buffer Preview does.
	src, rerr := readEditSource(ctx, w.overlay, p.Path)
	if rerr == nil && src.content == p.Content {
		return fmt.Sprintf("%s already contains the exact content; no changes made", p.Path), nil
	}
	if rerr != nil && !os.IsNotExist(rerr) {
		return "", rerr
	}
	if err := src.assertUnchanged(ctx, w.overlay, p.Path); err != nil {
		return "", err
	}
	// The host overlay applies the write to the editor buffer and the file in
	// one step. Text-only, so it handles plain UTF-8 targets (and new files);
	// non-UTF-8 files stay on the local encoding-preserving path below.
	if w.overlay != nil && filepath.IsAbs(p.Path) && (rerr != nil || src.enc == fileenc.UTF8) {
		if err := src.recordWrite(ctx, p.Path, p.Content, "overlay", w.overlay); err != nil {
			return "", err
		}
		if err := src.assertUnchanged(ctx, w.overlay, p.Path); err != nil {
			return "", err
		}
		if ok, werr := w.overlay.WriteTextFile(ctx, p.Path, p.Content); ok {
			if werr != nil {
				if tool.HasWriteIntentHook(ctx) {
					return "", fmt.Errorf("write outcome unknown: %w", werr)
				}
				return "", fmt.Errorf("write %s: %w", p.Path, werr)
			}
			if w.receipt != nil {
				w.receipt(p.Path, rerr == nil, []byte(src.content))
			}
			// tl2250: the model authored the whole content — file it as fresh
			// read evidence for the new version, so the next same-file edit
			// (or overwrite) passes the gate without a re-read_file.
			collectWholeFileReadBack(ctx, p.Path, p.Content, src.postWriteSnapshot(p.Path, p.Content))
			return fmt.Sprintf("wrote %d bytes to %s", len(p.Content), p.Path), nil
		}
		if tool.HasWriteIntentHook(ctx) {
			return "", fmt.Errorf("write outcome unknown: original overlay did not confirm the write")
		}
	}
	if err := src.recordWrite(ctx, p.Path, p.Content, "disk", w.overlay); err != nil {
		return "", err
	}
	if err := src.assertUnchanged(ctx, w.overlay, p.Path); err != nil {
		return "", err
	}
	if dir := filepath.Dir(p.Path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("mkdir %s: %w", dir, err)
		}
	}
	hadPrior := rerr == nil
	var prior []byte
	if hadPrior {
		prior = []byte(src.content)
	}
	if err := writeFileEncoded(p.Path, p.Content, src.enc); err != nil {
		return "", fmt.Errorf("write %s: %w", p.Path, err)
	}
	if w.receipt != nil {
		w.receipt(p.Path, hadPrior, prior)
	}
	// tl2250: same filing as the overlay route — the model authored the whole
	// content, so the new version is fresh read evidence for the next edit.
	collectWholeFileReadBack(ctx, p.Path, p.Content, src.postWriteSnapshot(p.Path, p.Content))
	return fmt.Sprintf("wrote %d bytes to %s", len(p.Content), p.Path), nil
}

// BindFileWriteReceipt returns t with a per-runtime write receipt callback when
// t is write_file. Other tools are returned unchanged.
func BindFileWriteReceipt(t tool.Tool, receipt func(path string, hadPrior bool, prior []byte)) tool.Tool {
	w, ok := t.(writeFile)
	if !ok {
		return t
	}
	w.receipt = receipt
	return w
}
