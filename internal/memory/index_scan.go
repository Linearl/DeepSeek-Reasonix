// tl2406: streaming line scanner for MEMORY.md, replacing the pre-tl2406
// whole-file read that peaked ~8.4GB on the 4.1GB index (tl2404). Task-book
// hard constraints (§四.A): the whole file is never in memory, and lines are
// surfaced with an explicit cap — a longer line arrives as a bounded prefix
// plus its original byte length, so peak memory stays O(indexScanBufferBytes)
// regardless of input size (asserted by the memory-safety gate).
package memory

import (
	"bufio"
	"io"
)

// indexLine is one physical line of MEMORY.md as produced by scanIndexLines.
type indexLine struct {
	// number is the 1-based line number in the file.
	number int
	// text is the line minus the trailing newline, capped at
	// ManagedIndexLineMaxBytes (truncated=true); trailing CR bytes stay in
	// (callers TrimRight "\r" like the pre-tl2406 path did).
	text string
	// byteLen is the original line length in bytes excluding the trailing
	// newline — the truthful size even when text is a truncated prefix.
	byteLen int64
	// truncated reports that text is a prefix of a longer line.
	truncated bool
}

// scanIndexLines streams r line by line into visit; visit and read errors
// abort the scan. The boolean result reports a trailing newline byte — the
// pre-tl2406 SplitSeq turned that into an extra preserved blank line, which
// flushIndexIn must reproduce byte-for-byte.
//
// Encoding handling: a UTF-8 BOM is skipped; a UTF-16 BOM fails with
// errIndexEncodingUnsupported (the index is always written as UTF-8, and
// byte-oriented classification of UTF-16 content would misclassify every
// managed line — failing loudly beats silently mangling). Any other encoding
// (GB18030, lossy bytes) is processed as raw bytes: managed-line regexes may
// then miss, which routes the line into the rebuild/quarantine classifiers —
// never into a re-encode (task book §四.D: no new transcoding introduced).
func scanIndexLines(r io.Reader, visit func(indexLine) error) (bool, error) {
	br := bufio.NewReaderSize(r, indexScanBufferBytes)
	if skip, err := indexBOMSkip(br); err != nil {
		return false, err
	} else if skip > 0 {
		if _, err := br.Discard(skip); err != nil {
			return false, err
		}
	}
	num := 0
	trailing := false
	for {
		num++
		line, terminated, done, err := readIndexLine(br)
		if err != nil {
			return trailing, err
		}
		if done {
			return trailing, nil
		}
		trailing = terminated
		line.number = num
		if err := visit(line); err != nil {
			return trailing, err
		}
	}
}

// indexBOMSkip reports how many leading BOM bytes to discard, or the
// unsupported-encoding error for UTF-16 content. Peek(3) covers both the
// UTF-16 pair and the full UTF-8 BOM.
func indexBOMSkip(br *bufio.Reader) (int, error) {
	head, err := br.Peek(3)
	if err != nil && err != io.EOF {
		return 0, err
	}
	switch {
	case len(head) >= 2 && head[0] == 0xFF && head[1] == 0xFE,
		len(head) >= 2 && head[0] == 0xFE && head[1] == 0xFF:
		return 0, errIndexEncodingUnsupported
	case len(head) >= 3 && head[0] == 0xEF && head[1] == 0xBB && head[2] == 0xBF:
		return 3, nil
	}
	return 0, nil
}

// readIndexLine reads one physical line: done=true at clean EOF; terminated
// reports a newline-terminated line. buf is bounded at ManagedIndexLineMaxBytes
// — once truncated, the rest of the line is consumed (counted) and dropped.
func readIndexLine(br *bufio.Reader) (line indexLine, terminated bool, done bool, err error) {
	var buf []byte
	truncated := false
	for {
		chunk, e := br.ReadSlice('\n')
		switch e {
		case nil:
			chunk = chunk[:len(chunk)-1] // strip '\n'
			line.byteLen += int64(len(chunk))
			if !truncated {
				if len(buf)+len(chunk) > ManagedIndexLineMaxBytes {
					buf = append(buf, chunk[:ManagedIndexLineMaxBytes-len(buf)]...)
					truncated = true
				} else {
					buf = append(buf, chunk...)
				}
			}
			line.text = string(buf)
			line.truncated = truncated
			return line, true, false, nil
		case bufio.ErrBufferFull:
			// The line is longer than the read buffer: keep counting, keep the
			// prefix within the cap, and keep draining until the real newline.
			line.byteLen += int64(len(chunk))
			if !truncated {
				if len(buf)+len(chunk) > ManagedIndexLineMaxBytes {
					buf = append(buf, chunk[:ManagedIndexLineMaxBytes-len(buf)]...)
					truncated = true
				} else {
					buf = append(buf, chunk...)
				}
			}
		case io.EOF:
			if line.byteLen == 0 && !truncated && len(buf) == 0 && len(chunk) == 0 {
				return line, false, true, nil
			}
			line.byteLen += int64(len(chunk))
			if !truncated {
				if len(buf)+len(chunk) > ManagedIndexLineMaxBytes {
					buf = append(buf, chunk[:ManagedIndexLineMaxBytes-len(buf)]...)
					truncated = true
				} else {
					buf = append(buf, chunk...)
				}
			}
			line.text = string(buf)
			line.truncated = truncated
			return line, false, false, nil
		default:
			return line, false, false, e
		}
	}
}
