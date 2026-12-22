// tl2406: shared thresholds and structural classifiers for MEMORY.md index
// lines — the single source of truth (DP-0049) for every index-line size
// limit; tl2405's write-side cap must consume these constants, not redefine
// them. The classifier judges *structure* (can a `- [title](name.md)` target
// be parsed from the line start), never length: the em-dash `—` eaten by a
// UTF-8↔GBK double decode is what made malformed lines immortal
// (indexLineRe misses them forever), and a pure size filter misses 72 short
// malformed lines (tl2404/tl2406 forensics, task book §三/§四.A).
package memory

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ManagedIndexLineMaxBytes caps one rendered MEMORY.md index line in bytes —
// the shared budget for tl2406 giant-line quarantine and tl2405's write-side
// cap (truncate/reject there; never a second constant). Healthy lines are a
// few hundred bytes; the forensic max was 18.4MB.
const ManagedIndexLineMaxBytes = 4096

// indexScanBufferBytes is the streaming scanner's read buffer; line handling
// stays O(buffer) regardless of file size — longer lines surface as truncated
// prefixes with their original length reported separately.
const indexScanBufferBytes = 64 * 1024

// tl2405 write-side caps (task book §二): the prevention half for the tl2404
// bloat incident. Every memory size threshold lives in this file only
// (DP-0049 single source); write paths consume them, never redefine them.

// IndexTitleMaxRunes caps the index link label. Task-book magnitude
// ("title ≤80 字符"): a label is a sentence fragment that must stay on one
// line at any prompt width; the extraction chain already truncates near this
// size, so legitimate titles are untouched and the cap only stops runaway
// callers and corrupted inputs.
const IndexTitleMaxRunes = 80

// IndexDescriptionMaxRunes caps the one-line summary on the persisted index
// line. Task-book magnitude (200): the injection tiers already bound theirs at
// 150 runes (InjectionDescriptionRunes); the persisted index allows a modest
// step above that because it is read by humans and the streaming scanner, not
// carried in the session prefix.
const IndexDescriptionMaxRunes = 200

// FactBodyMaxRunes caps one fact's body. 20,000 is the tl2404 forensic
// ceiling: across the 513 real write calls examined in the tl2406 forensics,
// none produced content above 20k runes — so a legitimate write never
// truncates, and anything larger arrives only from runaway callers or
// external corruption.
const FactBodyMaxRunes = 20000

// IndexFileMaxBytes arms the flush-time size gate on the append path (task
// book §二.2 "如 2MB"). 2MB fits ~500 budget-size (4KB) index lines or ~6,600
// healthy ~300B lines — far above any real store (the healthy MEMORY.md at
// the tl2404 incident measured ~34KB), yet ~2000× below the 4.2GB incident
// scale, so tripping it always means pathology. The gate only refuses
// giant-line appends (≥ ManagedIndexLineMaxBytes); normal entries always pass.
const IndexFileMaxBytes = 2 << 20

// ReclaimedDirName is the quarantine dir inside a memory dir: reclaimed lines
// and pre-reclaim backups land here (reversible by hand), never deleted.
const ReclaimedDirName = "_reclaimed"

// errIndexEncodingUnsupported: MEMORY.md carries a UTF-16 BOM. The index is
// always written UTF-8, so this means heavy external re-encoding; callers
// treat it like an unreadable index (report, never overwrite) with a loud log.
var errIndexEncodingUnsupported = errors.New("memory index is not UTF-8 (UTF-16 BOM detected)")

// indexTargetRe parses the `- [title](<name>.md)` target WITHOUT requiring the
// em-dash — the structural-parseability criterion (task book §四.A). A target
// means "damaged shape, recoverable entry"; the em-dash's absence is only the
// symptom the double decode produces, which indexLineRe requires and misses.
var indexTargetRe = regexp.MustCompile(`^\s*-\s\[.*?\]\(([^)]+)\.md\)`)

// indexLineClass is what the streaming scanner decided about one line of
// MEMORY.md.
type indexLineClass int

const (
	// indexLineManaged matches indexLineRe: a managed index line. flushIndexIn
	// replaces it with the fresh line (or drops it when the fact is gone).
	indexLineManaged indexLineClass = iota
	// indexLineRebuildable fails indexLineRe but has a `](<name>.md)` target:
	// damaged shape, recoverable from the fact file's frontmatter.
	indexLineRebuildable
	// indexLineGiant is a non-managed line at or above ManagedIndexLineMaxBytes
	// (with or without a parseable target): quarantined, never preserved
	// verbatim again.
	indexLineGiant
	// indexLineKeep is everything else (blank lines, hand-written prose,
	// headings, short junk): preserved byte-for-byte like pre-tl2406.
	indexLineKeep
)

// classifyIndexLine maps a raw line (newline stripped, CR still present, as
// the pre-tl2406 TrimRight handling saw it) to its class. Managed lines are
// never length-checked — only non-managed lines can be giant: length marks
// the subclass, it is never the primary criterion.
func classifyIndexLine(line string) indexLineClass {
	if indexLineRe.MatchString(line) {
		return indexLineManaged
	}
	if indexTargetRe.MatchString(line) {
		return indexLineRebuildable
	}
	if len(line) >= ManagedIndexLineMaxBytes {
		return indexLineGiant
	}
	return indexLineKeep
}

// enforceMemorySizeCaps is the Save-path application of the tl2405 caps
// (task book §二.1/§二.3, truncate-first): title/description collapse to their
// single-line form and cap, the body caps at FactBodyMaxRunes, and the result
// must still pass CheckIndexLineBudget. Fields within the caps pass through
// byte-identical to the pre-cap path — normal entries are never cut, and a
// cut is always loud (Warn: the fact's content changed, that must be
// noticeable). Values are bounded before budget checks, the frontmatter
// render, and the index render see them, so the stored file, the index line,
// and the returned Memory all agree on the bounded shape.
func enforceMemorySizeCaps(m Memory) (Memory, error) {
	var cut []string
	if t := oneLine(m.Title); utf8.RuneCountInString(t) > IndexTitleMaxRunes {
		m.Title = truncateRunes(t, IndexTitleMaxRunes)
		cut = append(cut, fmt.Sprintf("title:%d", utf8.RuneCountInString(t)))
	}
	if d := oneLine(m.Description); utf8.RuneCountInString(d) > IndexDescriptionMaxRunes {
		m.Description = truncateRunes(d, IndexDescriptionMaxRunes)
		cut = append(cut, fmt.Sprintf("description:%d", utf8.RuneCountInString(d)))
	}
	if n := utf8.RuneCountInString(m.Body); n > FactBodyMaxRunes {
		m.Body = truncateRunes(m.Body, FactBodyMaxRunes)
		cut = append(cut, fmt.Sprintf("body:%d", n))
	}
	if len(cut) > 0 {
		slog.Warn("memory: oversized fact fields truncated to write-side caps",
			"name", m.Name,
			"fields", strings.Join(cut, ","),
			"caps", fmt.Sprintf("title=%d,description=%d,body=%d", IndexTitleMaxRunes, IndexDescriptionMaxRunes, FactBodyMaxRunes))
	}
	if err := CheckIndexLineBudget(m.Name, m); err != nil {
		return Memory{}, err
	}
	return m, nil
}

// CheckIndexLineBudget is tl2405's structural reject (task book §二.1): it
// renders the managed index line for name/m and refuses writes whose rendered
// line alone would exceed ManagedIndexLineMaxBytes. After field truncation a
// compliant render cannot approach the budget (name is slug-bounded to ~250
// bytes, title/description are rune-capped), so only a runaway identity — the
// task book's "structurally impossible to comply" shape — can trip this;
// truncate-first everywhere else, reject only here.
func CheckIndexLineBudget(name string, m Memory) error {
	line := renderIndexLine(name, m)
	if len(line) <= ManagedIndexLineMaxBytes {
		return nil
	}
	slog.Warn("memory: rendered index line exceeds the single-line budget; refusing write",
		"name", name, "bytes", len(line), "budget", ManagedIndexLineMaxBytes)
	return fmt.Errorf("memory %q: rendered index line is %d bytes, over the %d-byte single-line budget; the memory name must shrink", name, len(line), ManagedIndexLineMaxBytes)
}

// indexLineTargetName extracts the fact-file stem a rebuildable line points
// at. Returns "" when the line has no parseable target.
func indexLineTargetName(line string) string {
	m := indexTargetRe.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// rebuildIndexLine re-renders the canonical index line from the fact file a
// damaged line points at — the task book's repair path (rebuild from the
// body, never delete: deleting would orphan healthy entries). ok=false means
// the target is unresolvable and the caller keeps the original line.
func rebuildIndexLine(dir, name string) (string, bool) {
	if name == "" {
		return "", false
	}
	// tl2296 path-injection barrier: a malformed line's target is untrusted
	// input; only local single-component stems are resolved.
	if !filepathIsLocalName(name) {
		return "", false
	}
	path, err := safeJoin(dir, name+".md")
	if err != nil {
		return "", false
	}
	m, ok := loadMemory(path)
	if !ok {
		return "", false
	}
	if mName := m.Name; mName != "" && mName != name {
		name = mName // trust the frontmatter: it is what the store resolves
	}
	return renderIndexLine(name, m), true
}

// filepathIsLocalName: a plain single-component stem. safeJoin already
// rejects traversal; this also rejects "a/b" targets outside the layout.
func filepathIsLocalName(name string) bool {
	if name == "" || !filepath.IsLocal(name) {
		return false
	}
	return !strings.ContainsAny(name, `/\`)
}

// reclaimRecord is a quarantined line's provenance: line number, byte length,
// bounded preview. Full bodies stay in the pre-reclaim backup, which carries
// the original bytes for true rollback.
type reclaimRecord struct {
	lineNumber int
	byteLen    int
	preview    string
}

// header returns the provenance comment written above the quarantined line.
func (r reclaimRecord) header() string {
	return fmt.Sprintf("<!-- line %d, %d bytes -->", r.lineNumber, r.byteLen)
}
