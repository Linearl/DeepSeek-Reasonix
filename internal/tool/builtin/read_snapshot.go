package builtin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"reasonix/internal/tool"
)

// Only full reads and host-requested snapshots need a bounded whole-file
// identity. Ordinary previews keep the cheaper paging anchor.
const maxReadSnapshotBytes = 64 << 20

// readFilePrefixAnchorBytes is the head sampled to fingerprint an oversized
// file when a whole-file identity is not affordable (tl2046). Append-only
// sources — running logs such as events.jsonl — never rewrite their head and
// only grow, so the head digest plus the current size pins the version every
// delivered page belongs to and paged continuation can be bounded. A changed
// head or a shrunken file moves the anchor, and the read stays under the
// version-change guards instead of stitching two contents together.
const readFilePrefixAnchorBytes = 4 << 10

func (r readFile) ResolveReadPath(args json.RawMessage) (string, error) {
	// Path identity must remain available even when another argument is
	// invalid, so a failed continuation still belongs to its bounded task.
	var p struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", err
	}
	if strings.TrimSpace(p.Path) == "" {
		return "", fmt.Errorf("path is required")
	}
	return sanitizeReadPath(r.workDir, p.Path, r.paths).Path, nil
}

func (r readFile) ExecuteRead(ctx context.Context, args json.RawMessage) (string, tool.ReadResultEnvelope, error) {
	p, err := parseReadFileParams(args)
	if err != nil {
		return "", tool.ReadResultEnvelope{}, err
	}
	rp := sanitizeReadPath(r.workDir, p.Path, r.paths)
	if confineRead(r.forbidRoots, rp.Path) {
		return "", tool.ReadResultEnvelope{}, &os.PathError{Op: "open", Path: rp.DisplayPath, Err: os.ErrNotExist}
	}
	source := tool.ReadResultSource{CanonicalPath: rp.Path}
	r.captured = &source
	var output string
	if content, ok := r.overlayText(ctx, rp); ok {
		source.Kind = tool.ReadSourceOverlay
		source.Identity = "overlay:" + digestText(content)
		// Both output and identity derive from this exact buffer instance.
		output, err = r.scan(readContextReader{ctx, strings.NewReader(content)}, p.Offset, p.Limit)
	} else {
		source.Kind = tool.ReadSourceDisk
		limit := int64(maxReadSnapshotBytes)
		if p.Intent != tool.ReadIntentFull && !tool.FullReadSnapshotRequested(ctx) {
			limit = readFileDetectSample
		}
		f, openErr := os.Open(rp.Path)
		if openErr != nil {
			if os.IsNotExist(openErr) {
				return "", tool.ReadResultEnvelope{}, &tool.OperationError{Diagnostic: tool.OperationDiagnostic{Code: tool.WriteTargetAbsent, Path: rp.Path, Recovery: "the source is absent; create it only if the task requires a new file"}, Cause: openErr}
			}
			return "", tool.ReadResultEnvelope{}, fmt.Errorf("read %s: %s", rp.DisplayPath, rp.ErrorText(openErr))
		}
		info, statErr := f.Stat()
		if statErr == nil && info.Mode().IsRegular() && info.Size() <= limit {
			if info.Size() > readFileDetectSample && p.Intent != tool.ReadIntentFull {
				// Hash the exact stream that serves the window, without buffering
				// the rest of the file or giving those bytes to the model.
				defer f.Close()
				raw := &io.LimitedReader{R: readContextReader{ctx, f}, N: info.Size() + 1}
				h := sha256.New()
				output, err = r.scanEncoded(io.TeeReader(raw, h), p.Offset, p.Limit)
				if err == nil {
					_, err = io.Copy(h, raw)
				}
				if err != nil {
					return "", tool.ReadResultEnvelope{}, err
				}
				if raw.N != 1 {
					return "", tool.ReadResultEnvelope{}, &tool.OperationError{Diagnostic: tool.OperationDiagnostic{Code: tool.ReadSourceChanged, Path: rp.Path, Recovery: "restart the read with a fresh explicit range"}, Cause: ErrFileChanged}
				}
				source.Identity = fmt.Sprintf("raw-sha256:%x", h.Sum(nil))
				env, _ := r.ReadEnvelope(ctx, args, output)
				return output, env, nil
			}
			raw, readErr := io.ReadAll(io.LimitReader(readContextReader{ctx, f}, limit+1))
			if readErr != nil {
				_ = f.Close()
				return "", tool.ReadResultEnvelope{}, readErr
			}
			if int64(len(raw)) <= limit {
				r.rawSnapshot = raw
				source.Identity = "raw-sha256:" + digestText(string(raw))
			}
		} else if statErr == nil && info.Mode().IsRegular() {
			// tl2046: a file past the snapshot limit used to fall out with an
			// empty identity, so the coordinator blocked every paged
			// continuation of a large log as an unversioned source. Anchor the
			// version on the head bytes plus the size instead: stable for an
			// append-only source, moved by any rewrite the head or a shrink
			// can reveal. Cost is one bounded head read against the fallback's
			// whole-file scan.
			head, readErr := io.ReadAll(io.LimitReader(readContextReader{ctx, f}, readFilePrefixAnchorBytes))
			if readErr != nil {
				_ = f.Close()
				return "", tool.ReadResultEnvelope{}, readErr
			}
			source.Identity = fmt.Sprintf("prefix-sha256:%s:%d", digestText(string(head)), info.Size())
		}
		_ = f.Close()
		output, err = r.Execute(ctx, args)
	}
	source.Snapshot = tool.SourceSnapshot(source.Kind, source.CanonicalPath, source.Identity)
	env, _ := r.ReadEnvelope(ctx, args, output)
	return output, env, err
}

type readContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r readContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
