package control

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"reasonix/internal/proc"
	"reasonix/internal/provider"
	"reasonix/internal/secrets"
)

const maxFileAttachmentBytes = 25 * 1024 * 1024
const maxAttachmentCreateAttempts = 1000

// imageAttachmentLimit is the raw-byte ceiling for one image attachment
// (tl2277). Default mirrors provider.MaxImageAttachmentBytes (50 MiB, the
// task-1008 audio / tl1767 video style ceiling); it is a package-level var so
// tests can narrow it and exercise the boundary without materialising
// 50 MiB fixtures on disk.
var imageAttachmentLimit = int64(provider.MaxImageAttachmentBytes)

// ErrImageAttachmentTooLarge marks the tl2277 oversize rejection for image
// attachments, enforced at every entry (pasted data URL, native clipboard,
// OS path drop) and again on the assembly/read path so nothing oversized can
// reach provider message construction. The desktop bridge surfaces Error()
// text verbatim, so the frontend classifier matches the fixed "50 MB inline
// limit" substring to show the honest tri-language toast; keep the wording
// stable, or update desktop/frontend/src/components/Composer.tsx in the same
// commit.
var ErrImageAttachmentTooLarge = errors.New("image attachment exceeds the 50 MB inline limit")

// ErrNoClipboardImage reports that the clipboard was read successfully but holds
// no supported image. It is distinct from a missing clipboard tool: callers
// offering an image-first paste shortcut use it to fall back to text before
// surfacing an image-specific diagnostic.
var ErrNoClipboardImage = errors.New("clipboard does not contain an image")

// ErrUnsupportedClipboardImage marks the more specific no-pasteable-image case
// where the clipboard advertised only image formats Reasonix cannot save.
var ErrUnsupportedClipboardImage = errors.New("clipboard image type is not supported")

type unsupportedClipboardImageError struct {
	tool  string
	types []string
}

func (e unsupportedClipboardImageError) Error() string {
	return fmt.Sprintf("%s offers unsupported image types: %s", e.tool, strings.Join(e.types, ", "))
}

// Unsupported image formats still mean there is no image Reasonix can paste.
// Wrapping the sentinel lets image-first shortcuts try their normal text
// fallback before surfacing the more specific diagnostic.
func (e unsupportedClipboardImageError) Unwrap() []error {
	return []error{ErrNoClipboardImage, ErrUnsupportedClipboardImage}
}

var (
	lookClipboardTool = exec.LookPath
	runClipboardTool  = func(path string, args ...string) ([]byte, []byte, error) {
		cmd := proc.Command(path, args...)
		cmd.Env = secrets.ProcessEnv()
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		return out, stderr.Bytes(), err
	}
)

var attachmentPathSeq atomic.Uint64
var attachmentNow = time.Now
var safeAttachmentExt = regexp.MustCompile(`^\.[a-z0-9]{1,12}$`)

// SaveAttachmentDataURL stores a non-image file (dropped/pasted in the desktop
// app, where the browser exposes bytes but not a real path) under
// .reasonix/attachments and returns its repo-relative path for @referencing.
// origName supplies only the extension; the stored name is generated.
func SaveAttachmentDataURL(origName, dataURL string) (string, error) {
	const marker = ";base64,"
	_, after, ok := strings.Cut(dataURL, marker)
	if !strings.HasPrefix(dataURL, "data:") || !ok {
		return "", fmt.Errorf("unsupported pasted file")
	}
	raw, err := base64.StdEncoding.DecodeString(after)
	if err != nil {
		return "", fmt.Errorf("decode pasted file: %w", err)
	}
	return SaveAttachmentBytes(origName, raw)
}

func SaveAttachmentBytes(origName string, raw []byte) (string, error) {
	return SaveAttachmentBytesInRoot(".", origName, raw)
}

func SaveAttachmentBytesInRoot(root, origName string, raw []byte) (string, error) {
	if len(raw) == 0 || len(raw) > maxFileAttachmentBytes {
		return "", fmt.Errorf("attachment must be between 1 byte and 25 MB")
	}
	ext := strings.ToLower(filepath.Ext(origName))
	if !safeAttachmentExt.MatchString(ext) {
		ext = ".bin"
	}
	return saveAttachmentBytesInRoot(root, ext, raw)
}

// SaveAttachmentDataURLIn is the root-scoped variant of SaveAttachmentDataURL
// (tl2193): same base semantics as SaveImageDataURLIn — base is the owning
// workspace root, so the desktop tab-scoped binds never depend on the process
// working directory.
func SaveAttachmentDataURLIn(base, origName, dataURL string) (string, error) {
	const marker = ";base64,"
	if !strings.HasPrefix(dataURL, "data:") || !strings.Contains(dataURL, marker) {
		return "", fmt.Errorf("unsupported pasted file")
	}
	_, after, ok := strings.Cut(dataURL, marker)
	if !ok {
		return "", fmt.Errorf("unsupported pasted file")
	}
	raw, err := base64.StdEncoding.DecodeString(after)
	if err != nil {
		return "", fmt.Errorf("decode pasted file: %w", err)
	}
	return SaveAttachmentBytesInRoot(base, origName, raw)
}

// SaveAudioAttachmentDataURL stores a task-1008 audio attachment under
// base/.reasonix/attachments. Unlike the generic file path it accepts up to
// the provider's 50 MB inline audio ceiling and validates the five accepted
// extensions, so an mp3 masquerading as .txt is rejected rather than silently
// unsendable at the construction layer.
func SaveAudioAttachmentDataURL(origName, dataURL string) (string, error) {
	return SaveAudioAttachmentDataURLIn(".", origName, dataURL)
}

// SaveAudioAttachmentDataURLIn is the root-scoped variant of
// SaveAudioAttachmentDataURL (same base semantics as SaveImageDataURLIn).
func SaveAudioAttachmentDataURLIn(base, origName, dataURL string) (string, error) {
	const marker = ";base64,"
	if !strings.HasPrefix(dataURL, "data:") || !strings.Contains(dataURL, marker) {
		return "", fmt.Errorf("unsupported pasted audio file")
	}
	if !provider.IsAudioAttachmentPath(origName) {
		return "", fmt.Errorf("audio attachment must be one of: %s (got %q)", strings.Join(provider.AudioAttachmentExts, ", "), filepath.Ext(origName))
	}
	_, after, ok := strings.Cut(dataURL, marker)
	if !ok {
		return "", fmt.Errorf("unsupported pasted audio file")
	}
	raw, err := base64.StdEncoding.DecodeString(after)
	if err != nil {
		return "", fmt.Errorf("decode pasted audio file: %w", err)
	}
	if len(raw) == 0 || len(raw) > provider.MaxAudioAttachmentBytes {
		return "", fmt.Errorf("audio attachment must be between 1 byte and 50 MB")
	}
	ext := strings.ToLower(filepath.Ext(origName))
	return saveAttachmentBytesInRoot(base, ext, raw)
}

// SaveVideoAttachmentDataURL stores a tl1767 video attachment under
// base/.reasonix/attachments. Like the audio path it validates the accepted
// extensions and enforces the provider's 50 MB inline ceiling, so an mp4
// masquerading as .txt is rejected rather than silently unsendable at the
// construction layer.
func SaveVideoAttachmentDataURL(origName, dataURL string) (string, error) {
	return SaveVideoAttachmentDataURLIn(".", origName, dataURL)
}

// SaveVideoAttachmentDataURLIn is the root-scoped variant of
// SaveVideoAttachmentDataURL (same base semantics as SaveAudioAttachmentDataURLIn).
func SaveVideoAttachmentDataURLIn(base, origName, dataURL string) (string, error) {
	const marker = ";base64,"
	if !strings.HasPrefix(dataURL, "data:") || !strings.Contains(dataURL, marker) {
		return "", fmt.Errorf("unsupported pasted video file")
	}
	if !provider.IsVideoAttachmentPath(origName) {
		return "", fmt.Errorf("video attachment must be one of: %s (got %q)", strings.Join(provider.VideoAttachmentExts, ", "), filepath.Ext(origName))
	}
	_, after, ok := strings.Cut(dataURL, marker)
	if !ok {
		return "", fmt.Errorf("unsupported pasted video file")
	}
	raw, err := base64.StdEncoding.DecodeString(after)
	if err != nil {
		return "", fmt.Errorf("decode pasted video file: %w", err)
	}
	if len(raw) == 0 || len(raw) > provider.MaxVideoAttachmentBytes {
		return "", fmt.Errorf("video attachment must be between 1 byte and 50 MB")
	}
	ext := strings.ToLower(filepath.Ext(origName))
	return saveAttachmentBytesInRoot(base, ext, raw)
}

func SaveImageDataURL(dataURL string) (string, error) {
	return SaveImageDataURLIn(".", dataURL)
}

// SaveImageDataURLIn stores the pasted image under base/.reasonix/attachments.
// base is the owning workspace root; "" or "." keeps the historical
// process-working-directory behaviour, which the CLI relies on.
func SaveImageDataURLIn(base, dataURL string) (string, error) {
	const prefix = "data:"
	const marker = ";base64,"
	if !strings.HasPrefix(dataURL, prefix) {
		return "", fmt.Errorf("unsupported pasted image")
	}
	i := strings.Index(dataURL, marker)
	if i <= len(prefix) {
		return "", fmt.Errorf("unsupported pasted image")
	}
	mime := strings.ToLower(dataURL[len(prefix):i])
	raw, err := base64.StdEncoding.DecodeString(dataURL[i+len(marker):])
	if err != nil {
		return "", fmt.Errorf("decode pasted image: %w", err)
	}
	return SaveImageBytesInRoot(base, mime, raw)
}

func SaveImageBytes(declaredMime string, raw []byte) (string, error) {
	return SaveImageBytesInRoot(".", declaredMime, raw)
}

func SaveImageBytesInRoot(root, declaredMime string, raw []byte) (string, error) {
	if len(raw) == 0 || int64(len(raw)) > imageAttachmentLimit {
		return "", fmt.Errorf("pasted image must be between 1 byte and 50 MB: %w", ErrImageAttachmentTooLarge)
	}
	mime := detectedImageMime(raw)
	if mime == "" {
		return "", fmt.Errorf("pasted data is not a supported image")
	}
	if declaredMime != "" && imageExt(declaredMime) == "" {
		return "", fmt.Errorf("unsupported image type: %s", declaredMime)
	}
	ext := imageExt(mime)
	return saveAttachmentBytesInRoot(root, ext, raw)
}

// SaveGeneratedImageBytesInRoot stores a tool-generated image under
// root/.reasonix/attachments (tl2473). Identical storage path, size ceiling,
// and refs classification as every other image attachment — the only
// difference is the file-name prefix: "generated-" instead of "clipboard-",
// so a generated image is distinguishable from a pasted one in transcripts
// and attachment listings. base semantics match SaveImageBytesInRoot.
func SaveGeneratedImageBytesInRoot(root, declaredMime string, raw []byte) (string, error) {
	if len(raw) == 0 || int64(len(raw)) > imageAttachmentLimit {
		return "", fmt.Errorf("generated image must be between 1 byte and 50 MB: %w", ErrImageAttachmentTooLarge)
	}
	mime := detectedImageMime(raw)
	if mime == "" {
		return "", fmt.Errorf("generated data is not a supported image")
	}
	if declaredMime != "" && imageExt(declaredMime) == "" {
		return "", fmt.Errorf("unsupported image type: %s", declaredMime)
	}
	ext := imageExt(mime)
	return saveAttachmentBytesInRootWithPrefix(root, "generated", ext, raw)
}

// audioAttachmentLimit mirrors the image one: the task-1008 audio ceiling
// (50 MiB) also bounds tool-generated audio; a package-level var so tests can
// narrow it without materialising large fixtures.
var audioAttachmentLimit = int64(provider.MaxImageAttachmentBytes)

// SaveGeneratedAudioBytesInRoot stores tool-generated audio under
// root/.reasonix/attachments (tl2528) — the generate_speech twin of
// SaveGeneratedImageBytesInRoot: same store, same "generated-" prefix, same
// @ref classification. The declared mime comes from the requested speech
// format (raw PCM and ADTS have no sniffer-visible magic), with a byte-sniff
// fallback so a relabelled WAV/MP3/FLAC/OGG still lands with a sane type.
func SaveGeneratedAudioBytesInRoot(root, declaredMime string, raw []byte) (string, error) {
	if len(raw) == 0 || int64(len(raw)) > audioAttachmentLimit {
		return "", fmt.Errorf("generated audio must be between 1 byte and 50 MB: %w", ErrImageAttachmentTooLarge)
	}
	mime := declaredAudioMime(declaredMime, raw)
	if mime == "" {
		return "", fmt.Errorf("generated data is not a supported audio format")
	}
	return saveAttachmentBytesInRootWithPrefix(root, "generated", audioExt(mime), raw)
}

// declaredAudioMime resolves the attachment mime: the declared speech-format
// mime wins (it is the ground truth the caller requested); otherwise the
// bytes are sniffed with net/http content detection.
func declaredAudioMime(declaredMime string, raw []byte) string {
	if ext := audioExt(declaredMime); ext != "" {
		return strings.ToLower(strings.TrimSpace(declaredMime))
	}
	if len(raw) == 0 {
		return ""
	}
	mime := strings.ToLower(http.DetectContentType(raw[:min(len(raw), 512)]))
	if audioExt(mime) != "" {
		return mime
	}
	return ""
}

func audioExt(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "audio/wav", "audio/wave", "audio/x-wav":
		return ".wav"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/flac":
		return ".flac"
	case "audio/ogg", "application/ogg":
		return ".ogg"
	case "audio/aac":
		return ".aac"
	case "audio/pcm", "audio/L16":
		return ".pcm"
	}
	return ""
}

func saveAttachmentBytesInRoot(root, ext string, raw []byte) (string, error) {
	return saveAttachmentBytesInRootWithPrefix(root, "clipboard", ext, raw)
}

func saveAttachmentBytesInRootWithPrefix(root, prefix, ext string, raw []byte) (string, error) {
	if strings.TrimSpace(root) == "" {
		root = "."
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if err := ensureAttachmentRootIn(absRoot); err != nil {
		return "", err
	}
	rel, f, err := createAttachmentFileInWithPrefix(absRoot, prefix, ext)
	if err != nil {
		return "", err
	}
	if n, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(filepath.Join(absRoot, rel))
		return "", err
	} else if n != len(raw) {
		_ = f.Close()
		_ = os.Remove(filepath.Join(absRoot, rel))
		return "", io.ErrShortWrite
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(filepath.Join(absRoot, rel))
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

func SaveImageFile(path string) (string, error) {
	return SaveImageFileIn(".", path)
}

// SaveImageFileIn stores the image file under base/.reasonix/attachments.
func SaveImageFileIn(base, path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("pasted image path must not be a symlink")
	}
	if info.IsDir() || info.Size() <= 0 || info.Size() > imageAttachmentLimit {
		return "", fmt.Errorf("pasted image must be between 1 byte and 50 MB: %w", ErrImageAttachmentTooLarge)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(info, opened) {
		return "", fmt.Errorf("pasted image changed while opening")
	}
	raw, err := io.ReadAll(io.LimitReader(f, imageAttachmentLimit+1))
	if err != nil {
		return "", err
	}
	if len(raw) == 0 || int64(len(raw)) > imageAttachmentLimit {
		return "", fmt.Errorf("pasted image must be between 1 byte and 50 MB: %w", ErrImageAttachmentTooLarge)
	}
	if after, err := f.Stat(); err != nil {
		return "", err
	} else if !os.SameFile(opened, after) || after.Size() != opened.Size() {
		return "", fmt.Errorf("pasted image changed while reading")
	}
	return SaveImageBytesInRoot(base, "", raw)
}

func SaveAttachmentFile(path string) (string, error) {
	return SaveAttachmentFileIn(".", path)
}

// SaveAudioAttachmentFileIn stores a task-1008 audio file dropped from the OS
// under base/.reasonix/attachments, with the same 50 MB ceiling and extension
// whitelist as the pasted-audio path (the generic 25 MB file cap does not fit
// inline audio).
func SaveAudioAttachmentFileIn(base, path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("attachment path must not be a symlink")
	}
	if info.IsDir() || !provider.IsAudioAttachmentPath(path) {
		return "", fmt.Errorf("not an accepted audio attachment")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 || len(raw) > provider.MaxAudioAttachmentBytes {
		return "", fmt.Errorf("audio attachment must be between 1 byte and 50 MB")
	}
	return saveAttachmentBytesInRoot(base, strings.ToLower(filepath.Ext(path)), raw)
}

// SaveVideoAttachmentFileIn stores a tl1767 video file dropped from the OS
// under base/.reasonix/attachments, with the same 50 MB ceiling and extension
// whitelist as the pasted-video path (the generic 25 MB file cap does not fit
// inline video).
func SaveVideoAttachmentFileIn(base, path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("attachment path must not be a symlink")
	}
	if info.IsDir() || !provider.IsVideoAttachmentPath(path) {
		return "", fmt.Errorf("not an accepted video attachment")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 || len(raw) > provider.MaxVideoAttachmentBytes {
		return "", fmt.Errorf("video attachment must be between 1 byte and 50 MB")
	}
	return saveAttachmentBytesInRoot(base, strings.ToLower(filepath.Ext(path)), raw)
}

// SaveAttachmentFileIn stores the file under base/.reasonix/attachments.
func SaveAttachmentFileIn(base, path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("attachment path must not be a symlink")
	}
	if info.IsDir() || info.Size() <= 0 || info.Size() > maxFileAttachmentBytes {
		return "", fmt.Errorf("attachment must be between 1 byte and 25 MB")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(info, opened) {
		return "", fmt.Errorf("attachment changed while opening")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxFileAttachmentBytes+1))
	if err != nil {
		return "", err
	}
	if len(raw) == 0 || len(raw) > maxFileAttachmentBytes {
		return "", fmt.Errorf("attachment must be between 1 byte and 25 MB")
	}
	if after, err := f.Stat(); err != nil {
		return "", err
	} else if !os.SameFile(opened, after) || after.Size() != opened.Size() {
		return "", fmt.Errorf("attachment changed while reading")
	}
	ext := strings.ToLower(filepath.Ext(path))
	if !safeAttachmentExt.MatchString(ext) {
		ext = ".bin"
	}
	absBase, absErr := filepath.Abs(attachmentBase(base))
	if absErr != nil {
		return "", absErr
	}
	if err := ensureAttachmentRootIn(absBase); err != nil {
		return "", err
	}
	rel, dst, err := createAttachmentFileIn(absBase, ext)
	if err != nil {
		return "", err
	}
	if _, err := dst.Write(raw); err != nil {
		_ = dst.Close()
		_ = os.Remove(rel)
		return "", err
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(rel)
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

func SaveClipboardImage() (string, error) {
	return SaveClipboardImageIn(".")
}

// SaveClipboardImageIn stores the OS clipboard image under base/.reasonix/attachments.
func SaveClipboardImageIn(base string) (string, error) {
	switch runtime.GOOS {
	case "darwin":
		return saveDarwinClipboardImage(base)
	case "windows":
		return saveWindowsClipboardImage(base)
	case "linux":
		return saveLinuxClipboardImage(base)
	default:
		return "", fmt.Errorf("clipboard image paste is not supported on %s yet", runtime.GOOS)
	}
}

func saveWindowsClipboardImage(base string) (string, error) {
	// Windows PowerShell 5.1 (preinstalled) reaches the GUI clipboard; pwsh (Core)
	// lacks Get-Clipboard -Format Image, so invoke powershell.exe. The PNG is
	// returned as base64 on stdout so no temp file is involved.
	script := `Add-Type -AssemblyName System.Drawing
$img = Get-Clipboard -Format Image
if ($null -eq $img) { [Console]::Error.WriteLine('clipboard has no image'); exit 1 }
$ms = New-Object System.IO.MemoryStream
$img.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png)
[Convert]::ToBase64String($ms.ToArray())`
	cmd := proc.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = secrets.ProcessEnv()
	proc.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return "", fmt.Errorf("read clipboard image: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("read clipboard image: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	if err != nil {
		return "", fmt.Errorf("decode clipboard image: %w", err)
	}
	return SaveImageBytesInRoot(base, "", raw)
}

// clipboardImageTypes lists the image mimes we can save, most preferred
// first; Wayland compositors and screenshot apps offer any of these.
var clipboardImageTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

func clipboardImageReadArgs(tool, mime string) []string {
	if tool == "wl-paste" {
		return []string{"--type", mime, "--no-newline"}
	}
	return []string{"-selection", "clipboard", "-t", mime, "-o"}
}

func saveLinuxClipboardImage(base string) (string, error) {
	type clipboardTool struct {
		name      string
		typesArgs []string
	}
	tools := []clipboardTool{
		{name: "wl-paste", typesArgs: []string{"--list-types"}},
		{name: "xclip", typesArgs: []string{"-selection", "clipboard", "-t", "TARGETS", "-o"}},
	}
	foundTool := false
	confirmedNoImage := false
	var probeFailures, readFailures []error
	for _, tool := range tools {
		path, err := lookClipboardTool(tool.name)
		if err != nil {
			continue
		}
		foundTool = true
		types, stderr, err := runClipboardTool(path, tool.typesArgs...)
		if err != nil {
			if clipboardProbeMeansNoImage(tool.name, stderr) {
				confirmedNoImage = true
				continue
			}
			probeFailures = append(probeFailures, fmt.Errorf("probe %s clipboard types: %w", tool.name, err))
			continue
		}
		mime := ""
		for _, want := range clipboardImageTypes {
			if clipboardTypeListed(types, want) {
				mime = want
				break
			}
		}
		if mime == "" {
			if offered := offeredImageTypes(types); len(offered) > 0 {
				readFailures = append(readFailures, unsupportedClipboardImageError{tool: tool.name, types: offered})
				continue
			}
			confirmedNoImage = true
			continue
		}
		out, _, err := runClipboardTool(path, clipboardImageReadArgs(tool.name, mime)...)
		if err != nil {
			readFailures = append(readFailures, fmt.Errorf("read clipboard image with %s: %w", tool.name, err))
			continue
		}
		if len(out) == 0 {
			readFailures = append(readFailures, fmt.Errorf("read clipboard image with %s: empty image data", tool.name))
			continue
		}
		rel, err := SaveImageBytesInRoot(base, "", out)
		if err != nil {
			readFailures = append(readFailures, fmt.Errorf("save clipboard image from %s: %w", tool.name, err))
			continue
		}
		return rel, nil
	}
	if !foundTool {
		return "", fmt.Errorf("clipboard image paste needs wl-paste (Wayland) or xclip (X11)")
	}
	if len(readFailures) > 0 {
		return "", fmt.Errorf("read clipboard image: %w", errors.Join(readFailures...))
	}
	if confirmedNoImage {
		return "", ErrNoClipboardImage
	}
	return "", fmt.Errorf("read clipboard image: %w", errors.Join(probeFailures...))
}

func clipboardTypeListed(raw []byte, want string) bool {
	for field := range strings.FieldsSeq(string(raw)) {
		if strings.EqualFold(field, want) {
			return true
		}
	}
	return false
}

// offeredImageTypes returns safely quoted image/* MIME names that Reasonix
// cannot save. Clipboard owners control these strings, so errors must never
// contain their terminal control sequences verbatim.
func offeredImageTypes(raw []byte) []string {
	var offered []string
	for field := range strings.FieldsSeq(string(raw)) {
		lower := strings.ToLower(field)
		if strings.HasPrefix(lower, "image/") && !slices.Contains(clipboardImageTypes, lower) {
			offered = append(offered, strconv.QuoteToASCII(field))
		}
	}
	return offered
}

func clipboardProbeMeansNoImage(tool string, stderr []byte) bool {
	message := string(stderr)
	switch tool {
	case "wl-paste":
		return strings.Contains(message, "Nothing is copied")
	case "xclip":
		return strings.Contains(message, "There is no owner for the") && strings.Contains(message, "selection")
	default:
		return false
	}
}

func ImageDataURL(path string) (string, error) {
	return ImageDataURLIn(".", path)
}

// ImageDataURLIn reads the attachment relative to base, the owning workspace
// root -- not the process working directory, which a relaunch into the
// install root changes out from under relative references.
func ImageDataURLIn(base, path string) (string, error) {
	raw, mime, err := readAttachmentImage(base, path)
	if err != nil {
		return "", err
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw), nil
}

// visionImageDataURL reads an attachment and, unlike ImageDataURL (which feeds
// the desktop preview at full resolution), downscales/recompresses it before
// base64 so an oversized photo doesn't balloon the request bytes and image
// tokens. Best-effort: an undecodable format passes through at original size.
func visionImageDataURL(base, path string) (string, error) {
	raw, mime, err := readAttachmentImage(base, path)
	if err != nil {
		return "", err
	}
	raw, mime = compressForVision(raw, mime)
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw), nil
}

func readAttachmentImage(base, path string) (raw []byte, mime string, err error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(base, "..") {
		return nil, "", fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	if strings.Contains(path, "..") {
		return nil, "", fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	clean, err := cleanAttachmentPath(base, path)
	if err != nil {
		slog.Warn("control: attachment path rejected", "path", path, "err", err)
		return nil, "", err
	}
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(clean, "..") {
		return nil, "", err
	}
	info, err := os.Lstat(clean)
	if err != nil {
		// The reference is relative to base (the owning workspace root), not to
		// the process working directory. When those differ -- a relaunch whose
		// working directory is the install root, or a session open in another
		// workspace -- the file is simply not there, and a bare stat error reads
		// as "the image never arrived". Record every end of the mismatch.
		cwd, _ := os.Getwd()
		resolved, _ := filepath.Abs(clean)
		slog.Warn("control: attachment image not found",
			"path", path, "base", base, "cwd", cwd, "resolved", resolved, "err", err)
		return nil, "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, "", fmt.Errorf("attachment path must not be a symlink")
	}
	if info.IsDir() || info.Size() <= 0 || info.Size() > imageAttachmentLimit {
		return nil, "", fmt.Errorf("attachment image must be between 1 byte and 50 MB: %w", ErrImageAttachmentTooLarge)
	}
	f, err := os.Open(clean)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	if !os.SameFile(info, opened) {
		return nil, "", fmt.Errorf("attachment changed while opening")
	}
	raw, err = io.ReadAll(io.LimitReader(f, imageAttachmentLimit+1))
	if err != nil {
		return nil, "", err
	}
	if len(raw) == 0 || int64(len(raw)) > imageAttachmentLimit {
		return nil, "", fmt.Errorf("attachment image must be between 1 byte and 50 MB: %w", ErrImageAttachmentTooLarge)
	}
	if after, err := f.Stat(); err != nil {
		return nil, "", err
	} else if !os.SameFile(opened, after) || after.Size() != opened.Size() {
		return nil, "", fmt.Errorf("attachment changed while reading")
	}
	mime = detectedImageMime(raw)
	if mime == "" {
		return nil, "", fmt.Errorf("attachment is not an image")
	}
	return raw, mime, nil
}

func cleanAttachmentPath(base, path string) (string, error) {
	if filepath.IsAbs(path) {
		return "", fmt.Errorf("attachment path must be relative")
	}
	base = attachmentBase(base)
	clean := filepath.Clean(filepath.FromSlash(path))
	// Containment is a property of the reference shape -- relative and under
	// .reasonix/attachments -- and must hold regardless of base. The base only
	// decides where the reference resolves, so both sides of the symlink walk
	// are joined into the same (base-qualified) namespace here.
	relRoot := filepath.Join(".reasonix", "attachments")
	if clean == "." || clean == relRoot || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || !strings.HasPrefix(clean, relRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("attachment path is outside .reasonix/attachments")
	}
	if err := ensureAttachmentRootIn(base); err != nil {
		return "", err
	}
	if err := rejectSymlinkComponents(filepath.Join(base, clean), filepath.Join(base, relRoot)); err != nil {
		return "", err
	}
	return filepath.Join(base, clean), nil
}

func rejectSymlinkComponents(path, root string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	if strings.Contains(root, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", root)
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	if rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
		return fmt.Errorf("attachment path is outside .reasonix/attachments")
	}
	cur := root
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(cur, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", cur)
	}
		info, err := os.Lstat(cur)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("attachment path must not contain symlinks")
		}
	}
	return nil
}

// attachmentBase normalises an empty base to the process working directory,
// matching the historical behaviour that the CLI still relies on.
func attachmentBase(base string) string {
	if strings.TrimSpace(base) == "" {
		return "."
	}
	return base
}

func ensureAttachmentRoot() error {
	return ensureAttachmentRootIn(".")
}

func ensureAttachmentRootIn(base string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(base, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", base)
	}
	root := filepath.Join(base, ".reasonix", "attachments")
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(root, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", root)
	}
	if info, err := os.Lstat(root); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("attachment directory must not be a symlink")
		}
		if !info.IsDir() {
			return fmt.Errorf("attachment path exists but is not a directory")
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("attachment directory is invalid")
	}
	return nil
}

func saveDarwinClipboardImage(base string) (string, error) {
	return saveDarwinClipboardImageWith(base, saveDarwinClipboardClass)
}

func saveDarwinClipboardImageWith(base string, readClass func(string, string) (string, error)) (string, error) {
	for _, class := range []string{"PNGf", "JPEG"} {
		rel, err := readClass(base, class)
		if err == nil {
			return rel, nil
		}
		if !errors.Is(err, ErrNoClipboardImage) {
			return "", err
		}
	}
	return "", ErrNoClipboardImage
}

func saveDarwinClipboardClass(base, class string) (string, error) {
	if err := ensureAttachmentRootIn(attachmentBase(base)); err != nil {
		return "", err
	}
	rel, f, err := createAttachmentFileIn(attachmentBase(base), ".bin")
	if err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(rel)
		return "", err
	}
	abs, err := filepath.Abs(rel)
	if err != nil {
		_ = os.Remove(rel)
		return "", err
	}
	const noImageMarker = "__REASONIX_NO_CLIPBOARD_IMAGE__"
	script := fmt.Sprintf(`
set hasImageType to false
repeat with typeEntry in (clipboard info)
	if (item 1 of typeEntry) is «class %s» then
		set hasImageType to true
		exit repeat
	end if
end repeat
if not hasImageType then return %q
set outPath to POSIX file %q
set img to the clipboard as «class %s»
set f to open for access outPath with write permission
try
	set eof f to 0
	write img to f
	close access f
on error errMsg
	try
		close access f
	end try
	error errMsg
end try
	`, class, noImageMarker, abs, class)
	clip := proc.Command("osascript", "-e", script)
	clip.Env = secrets.ProcessEnv()
	out, runErr := clip.CombinedOutput()
	if err := classifyDarwinClipboardResult(out, runErr, noImageMarker); err != nil {
		_ = os.Remove(rel)
		return "", err
	}
	raw, err := os.ReadFile(rel)
	_ = os.Remove(rel)
	if err != nil {
		return "", err
	}
	return SaveImageBytesInRoot(base, "", raw)
}

func classifyDarwinClipboardResult(out []byte, runErr error, noImageMarker string) error {
	detail := strings.TrimSpace(string(out))
	if runErr == nil {
		if detail == noImageMarker {
			return ErrNoClipboardImage
		}
		return nil
	}
	if detail == "" {
		return fmt.Errorf("read clipboard image: %w", runErr)
	}
	return fmt.Errorf("read clipboard image: %s: %w", detail, runErr)
}

func createAttachmentFile(ext string) (string, *os.File, error) {
	return createAttachmentFileInWithPrefix(".", "clipboard", ext)
}

func createAttachmentFileIn(base, ext string) (string, *os.File, error) {
	return createAttachmentFileInWithPrefix(base, "clipboard", ext)
}

func createAttachmentFileInWithPrefix(base, prefix, ext string) (string, *os.File, error) {
	for range maxAttachmentCreateAttempts {
		rel := attachmentPathWithPrefix(prefix, ext)
		f, err := os.OpenFile(filepath.Join(base, rel), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		return rel, f, nil
	}
	return "", nil, fmt.Errorf("create unique attachment path")
}

func attachmentPath(ext string) string {
	return attachmentPathWithPrefix("clipboard", ext)
}

func attachmentPathWithPrefix(prefix, ext string) string {
	seq := attachmentPathSeq.Add(1)
	name := fmt.Sprintf("%s-%s-%06d%s", prefix, attachmentNow().Format("20060102-150405.000000"), seq, ext)
	return filepath.Join(".reasonix", "attachments", name)
}

func detectedImageMime(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	mime := http.DetectContentType(raw[:min(len(raw), 512)])
	if imageExt(mime) == "" {
		return ""
	}
	return mime
}

func imageExt(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	}
	return ""
}

// imageAttachmentMime maps an attachment file extension back to its served
// content type — the inverse of imageExt for the read path.
func imageAttachmentMime(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	}
	return ""
}

// AttachmentImage is an opened image attachment ready to stream over HTTP.
type AttachmentImage struct {
	File    *os.File
	Mime    string
	Name    string
	ModTime time.Time
	Size    int64
}

// Close releases the underlying file handle.
func (a *AttachmentImage) Close() error {
	if a == nil || a.File == nil {
		return nil
	}
	return a.File.Close()
}

// OpenAttachmentImageInRoot opens one saved image attachment for HTTP serving —
// the read-side mirror of SaveImageBytesInRoot's write-side guarantees. rel
// must lexically resolve to a flat file directly inside
// <root>/.reasonix/attachments (generated names are flat), carry an accepted
// image extension, be a regular non-symlink file, and fit the same 50 MiB
// ceiling the writers enforce. Only files the attachment writers produced can
// therefore come back out.
func OpenAttachmentImageInRoot(root, rel string) (*AttachmentImage, error) {
	img, err := OpenAttachmentInRoot(root, rel)
	if err != nil {
		return nil, err
	}
	if imageAttachmentMime(filepath.Ext(img.Name)) == "" {
		_ = img.Close()
		return nil, fmt.Errorf("not a servable image attachment type")
	}
	return img, nil
}

// OpenAttachmentInRoot opens one regular, flat file in the workspace
// attachment directory. It is the shared read boundary for project files,
// images, and other user-supplied attachments.
func OpenAttachmentInRoot(root, rel string) (*AttachmentImage, error) {
	if strings.TrimSpace(root) == "" {
		root = "."
	}
	req := strings.TrimSpace(rel)
	if req == "" {
		return nil, fmt.Errorf("attachment path is required")
	}
	if filepath.IsAbs(req) {
		return nil, fmt.Errorf("attachment path must be relative")
	}
	clean := filepath.ToSlash(filepath.Clean(req))
	const dirPrefix = ".reasonix/attachments/"
	name := strings.TrimPrefix(clean, dirPrefix)
	if !strings.HasPrefix(clean, dirPrefix) || name == "" || strings.Contains(name, "/") || name == "." || strings.HasPrefix(name, ".") {
		return nil, fmt.Errorf("attachment path must name a file directly inside %s", dirPrefix)
	}
	if deniedAttachmentExtension(filepath.Ext(name)) {
		return nil, fmt.Errorf("attachment type is not servable")
	}
	contentType := attachmentMime(filepath.Ext(name))
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	full := filepath.Join(absRoot, filepath.FromSlash(clean))
	// containment double-check after joining: even with a lexically clean rel,
	// verify the resolved file stays inside the attachments root.
	attRoot := filepath.Join(absRoot, ".reasonix", "attachments")
	for _, dir := range []string{filepath.Join(absRoot, ".reasonix"), attRoot} {
		info, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil, fmt.Errorf("attachment directory must be a real directory")
		}
	}
	if inside, err := filepath.Rel(attRoot, full); err != nil || inside == ".." || strings.HasPrefix(filepath.ToSlash(inside), "../") {
		return nil, fmt.Errorf("attachment path escapes the attachments directory")
	}
	info, err := os.Lstat(full)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("attachment path must not be a symlink")
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("attachment path is not a regular file")
	}
	if info.Size() <= 0 || info.Size() > imageAttachmentLimit {
		return nil, fmt.Errorf("attachment must be between 1 byte and 50 MiB: %w", ErrImageAttachmentTooLarge)
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("attachment changed while opening")
	}
	if opened.Size() <= 0 || opened.Size() > imageAttachmentLimit {
		_ = f.Close()
		return nil, fmt.Errorf("attachment must be between 1 byte and 50 MiB: %w", ErrImageAttachmentTooLarge)
	}
	return &AttachmentImage{File: f, Mime: contentType, Name: name, ModTime: opened.ModTime(), Size: opened.Size()}, nil
}

func deniedAttachmentExtension(ext string) bool {
	switch strings.ToLower(ext) {
	case ".html", ".htm", ".svg", ".js", ".mjs", ".vbs", ".exe", ".dll", ".bat", ".cmd", ".ps1", ".msi", ".scr", ".lnk", ".url":
		return true
	default:
		return false
	}
}

func attachmentMime(ext string) string {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return imageAttachmentMime(ext)
	case ".pdf":
		return "application/pdf"
	case ".txt", ".md", ".csv", ".json":
		switch strings.ToLower(ext) {
		case ".txt":
			return "text/plain; charset=utf-8"
		case ".md":
			return "text/markdown; charset=utf-8"
		case ".csv":
			return "text/csv; charset=utf-8"
		default:
			return "application/json"
		}
	case ".doc":
		return "application/msword"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xls":
		return "application/vnd.ms-excel"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".ppt":
		return "application/vnd.ms-powerpoint"
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case ".zip":
		return "application/zip"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".flac":
		return "audio/flac"
	case ".ogg":
		return "audio/ogg"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	default:
		return "application/octet-stream"
	}
}

// AttachmentContentDisposition returns a safely quoted download disposition
// for an attachment's flat file name.
func AttachmentContentDisposition(name string) string {
	value, err := mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(name)})
	if err != nil {
		return "attachment"
	}
	return value
}
