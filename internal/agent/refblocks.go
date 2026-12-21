package agent

import "strings"

// tl2411: the @-reference block tags are defined HERE and only here. The
// emitter (controller.ResolveRefs via appendRefBlock, internal/control/refs.go)
// takes its tag arguments from these constants, and every consumer that needs
// to recognise a reference block reads ReferenceBlockTags. Before this file
// the whitelist lived twice — hardcoded four-tag lists in control's
// StripReferencedContextPrefix and reasoningLanguageSourceText — while the
// emitter produced seven tags, so audio/video/path-instructions blocks leaked
// verbatim into submit-text-derived surfaces (edit-resend backfill, title
// material, notice rows, /export, reasoning-language detection).
const (
	RefBlockFile             = "file"
	RefBlockDir              = "dir"
	RefBlockResource         = "resource"
	RefBlockImage            = "image"
	RefBlockAudio            = "audio"
	RefBlockVideo            = "video"
	RefBlockPathInstructions = "path-instructions"
)

// ReferenceBlockTags lists every tag appendRefBlock can emit for an
// @-reference. Test anchors assert this exact set; adding an eighth tag means
// registering it here, using the new constant at the appendRefBlock call site,
// and updating those anchors on purpose.
var ReferenceBlockTags = []string{
	RefBlockFile,
	RefBlockDir,
	RefBlockResource,
	RefBlockImage,
	RefBlockAudio,
	RefBlockVideo,
	RefBlockPathInstructions,
}

func isReferenceBlockTag(tag string) bool {
	for _, t := range ReferenceBlockTags {
		if t == tag {
			return true
		}
	}
	return false
}

const refContextPreamble = "Referenced context:"

// StripReferencedContextBlocks removes the "Referenced context:" preamble and
// the reference blocks (<file>, <dir>, <resource>, <image>, <audio>, <video>,
// <path-instructions>) that controller.ResolveRefs injects when the user
// @-references files or resources, returning the user's actual input. Content
// without the preamble is returned untouched. This is the single strip core:
// control.StripReferencedContextPrefix delegates here, and the
// reasoning-language derivation goes through it too, so the two can no longer
// drift apart.
//
// The user's own text must never be mistaken for a block: only tags in
// ReferenceBlockTags are peeled, and only while they lead the message after
// the preamble — an unknown tag or plain text ends the strip and is preserved
// verbatim.
func StripReferencedContextBlocks(content string) string {
	s := strings.TrimSpace(content)
	if !strings.HasPrefix(s, refContextPreamble) {
		return content
	}
	s = strings.TrimSpace(s[len(refContextPreamble):])
	for {
		s = strings.TrimSpace(s)
		if s == "" {
			return ""
		}
		if !strings.HasPrefix(s, "<") {
			break
		}
		tagEnd := strings.IndexAny(s, " >\t\r\n")
		if tagEnd <= 1 {
			break
		}
		tag := s[1:tagEnd]
		if !isReferenceBlockTag(tag) {
			break
		}
		rest, ok := cutReferenceBlock(s, tag)
		if !ok {
			break
		}
		s = rest
	}
	return s
}

// cutReferenceBlock removes one leading reference block of the given tag and
// returns what follows it, trimmed.
//
// The block body is injected verbatim, so a referenced document may itself
// quote a literal "</file>" line. Taking the FIRST closing tag then truncates
// early and leaks the rest of the body as user text (task-brief check item 1).
// The real closing tag is always followed by the "\n\n" block seam or the end
// of the message — appendRefBlock writes "\n\n" between blocks and the caller
// writes "\n\n" before the user's text — so candidates are scanned back to
// front and the last one sitting at a block seam wins. Residual ambiguity
// exists only when the user's own text itself starts with "</tag>\n\n"; that
// shape is accepted (and far rarer) than the docs-quoting-markup shape the
// first-match behaviour broke on every time.
func cutReferenceBlock(s, tag string) (string, bool) {
	closeTag := "</" + tag + ">"
	search := s
	for {
		idx := strings.LastIndex(search, closeTag)
		if idx < 0 {
			return "", false
		}
		after := search[idx+len(closeTag):]
		if after == "" || strings.HasPrefix(after, "\n\n") {
			return strings.TrimSpace(after), true
		}
		search = search[:idx]
	}
}
