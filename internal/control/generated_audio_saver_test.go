package control

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tinyWAV builds a minimal valid 8 kHz 8-bit mono PCM WAV with n samples —
// the generate_speech (tl2528) fixture shape: a container the net/http
// sniffer recognises, small enough to keep the fixture cheap.
func tinyWAV(n int) []byte {
	dataSize := n
	fileSize := 36 + dataSize
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(fileSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], 8000)
	binary.LittleEndian.PutUint32(buf[28:32], 8000)
	binary.LittleEndian.PutUint16(buf[32:34], 1)
	binary.LittleEndian.PutUint16(buf[34:36], 8)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))
	for i := range n {
		buf[44+i] = byte(i % 251)
	}
	return buf
}

// tl2528: the generate_speech saver stores tool-generated audio in the same
// attachment store under the "generated-" prefix — the TTS twin of the
// tl2473 image saver.
func TestSaveGeneratedAudioBytesInRoot(t *testing.T) {
	raw := tinyWAV(64)
	root := t.TempDir()
	got, err := SaveGeneratedAudioBytesInRoot(root, "audio/wav", raw)
	if err != nil {
		t.Fatalf("SaveGeneratedAudioBytesInRoot: %v", err)
	}
	if !strings.HasPrefix(got, ".reasonix/attachments/generated-") || !strings.HasSuffix(got, ".wav") {
		t.Fatalf("path = %q, want generated-*.wav attachment path", got)
	}
	stored, err := os.ReadFile(filepath.Join(root, got))
	if err != nil {
		t.Fatal(err)
	}
	if string(stored) != string(raw) {
		t.Fatalf("stored bytes differ from the generated audio")
	}
}

// A missing declared mime must not mislabel the file: the byte sniff
// recognises WAV/MP3/FLAC/OGG on its own.
func TestSaveGeneratedAudioBytesInRootSniffsUndeclaredWAV(t *testing.T) {
	t.Chdir(t.TempDir())
	got, err := SaveGeneratedAudioBytesInRoot(t.TempDir(), "", tinyWAV(32))
	if err != nil {
		t.Fatalf("sniffed save: %v", err)
	}
	if !strings.HasSuffix(got, ".wav") {
		t.Fatalf("path = %q, want .wav from the byte sniff", got)
	}
}

// Declared mimes with no sniffer-visible magic (PCM, ADTS) ride the declared
// type — the speech tool always knows the requested format.
func TestSaveGeneratedAudioBytesInRootDeclaresPCM(t *testing.T) {
	t.Chdir(t.TempDir())
	got, err := SaveGeneratedAudioBytesInRoot(t.TempDir(), "audio/pcm", []byte{0x01, 0x02, 0x03, 0x04})
	if err != nil {
		t.Fatalf("pcm save: %v", err)
	}
	if !strings.HasSuffix(got, ".pcm") {
		t.Fatalf("path = %q, want .pcm from the declared mime", got)
	}
}

// Rejections: empty payload, unsupported declared type with unrecognisable
// bytes, oversize.
func TestSaveGeneratedAudioBytesInRootRejections(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := SaveGeneratedAudioBytesInRoot(t.TempDir(), "audio/wav", nil); err == nil {
		t.Fatal("empty payload must fail")
	}
	if _, err := SaveGeneratedAudioBytesInRoot(t.TempDir(), "audio/midi", []byte{0x00, 0x01, 0x02, 0x03}); err == nil {
		t.Fatal("unsupported declared type with unrecognisable bytes must fail")
	}
	saved := audioAttachmentLimit
	audioAttachmentLimit = 8
	t.Cleanup(func() { audioAttachmentLimit = saved })
	if _, err := SaveGeneratedAudioBytesInRoot(t.TempDir(), "audio/wav", tinyWAV(64)); err == nil {
		t.Fatal("oversize payload must fail")
	}
}
