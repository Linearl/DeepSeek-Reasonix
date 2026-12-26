package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/netclient"
)

// tl2528 test surface, mirroring the tl2526/tl2473 shape:
//   - capability gating pair (break-on-red): declared 输出=音频 qualifies; a
//     *tts* name without the declaration must NOT (name guessing is retired);
//   - httptest end-to-end: request shape (model/voice/input/response_format),
//     binary audio body → saver, "generated-audio:" refs contract;
//   - readable error branches: unconfigured, missing key, HTTP rejections.

func speechAudioOutOverride(model string) map[string]config.ProviderModelOverride {
	return map[string]config.ProviderModelOverride{model: {OutputAudio: boolPtr(true)}}
}

func generateSpeechTestConfig(saver func(declaredMime string, raw []byte) (string, error)) GenerateSpeechConfig {
	return GenerateSpeechConfig{
		ResolveKey: func(string) (string, bool) { return "test-speech-key", true },
		Proxy:      netclient.ProxySpec{Mode: "off"},
		SaveAudio:  saver,
	}
}

// tl2528 core criterion pair (break-on-red). The green half: an enabled
// connection whose model declares 输出=音频 (OutputAudio) configures the tool
// and the declared model — not Models[0] — is the one that gets called. The
// red half: a model named like a TTS model WITHOUT the declaration does not
// configure (detection is capability-driven, never name-based); an explicit
// false declaration is equally no.
func TestSpeechGenEntryCapabilityGating(t *testing.T) {
	declared := []config.ProviderEntry{{
		Name: "openai", BaseURL: "https://relay.example.com/v1", Model: "gpt-4o-mini-tts", APIKeyEnv: "OPENAI_TTS_KEY",
		ModelOverrides: speechAudioOutOverride("gpt-4o-mini-tts"),
	}}
	entry, ok := speechGenEntryFromProviders(declared)
	if !ok {
		t.Fatal("declared 输出=音频 must qualify (capability-driven gating)")
	}
	if entry.model != "gpt-4o-mini-tts" {
		t.Errorf("entry = %+v, want the declared model", entry)
	}
	// The red half of the pair: the same TTS-ish name without the declaration.
	nameOnly := []config.ProviderEntry{{Name: "openai", BaseURL: "https://relay.example.com/v1", Model: "gpt-4o-mini-tts", APIKeyEnv: "OPENAI_TTS_KEY"}}
	if _, ok := speechGenEntryFromProviders(nameOnly); ok {
		t.Error("name-only *tts* model without 输出=音频 must NOT qualify (name guessing retired)")
	}
	// An explicitly false declaration is not a declaration.
	explicitFalse := []config.ProviderEntry{{
		Name: "openai", BaseURL: "https://relay.example.com/v1", Model: "tts-1",
		ModelOverrides: map[string]config.ProviderModelOverride{"tts-1": {OutputAudio: boolPtr(false)}},
	}}
	if _, ok := speechGenEntryFromProviders(explicitFalse); ok {
		t.Error("output_audio=false must not qualify")
	}
	// tl2526 criterion carried over: mixed chat+audio connection — only the
	// declared model qualifies, and it (not Models[0]) is the model that gets
	// called.
	mixed := []config.ProviderEntry{{
		Name: "mixed", BaseURL: "https://api.openai.com/v1", Models: []string{"gpt-6", "tts-1-hd"}, APIKeyEnv: "OPENAI_TTS_KEY",
		ModelOverrides: speechAudioOutOverride("tts-1-hd"),
	}}
	entry, ok = speechGenEntryFromProviders(mixed)
	if !ok {
		t.Fatal("mixed chat+audio entry with a declared audio model must qualify")
	}
	if entry.model != "tts-1-hd" {
		t.Errorf("entry.model = %q, want the declared tts-1-hd (not Models[0] gpt-6)", entry.model)
	}
	// The name is irrelevant under capability-driven gating: a custom-named
	// relay model declares its way in; a first-entry-without-declaration is
	// skipped in favour of the next qualifying entry (config order).
	custom := []config.ProviderEntry{{
		Name: "relay", BaseURL: "https://relay.example.com/v1", Model: "my-voice-v9", APIKeyEnv: "RELAY_TTS_KEY",
		ModelOverrides: speechAudioOutOverride("my-voice-v9"),
	}}
	if entry, ok := speechGenEntryFromProviders(custom); !ok || entry.model != "my-voice-v9" {
		t.Errorf("custom-named declared model: entry=%+v ok=%v, want qualified", entry, ok)
	}
	ordered := []config.ProviderEntry{
		{Name: "chat", BaseURL: "https://a.example.com/v1", Model: "gpt-6"},
		{Name: "speech", BaseURL: "https://b.example.com/v1", Model: "tts-1", APIKeyEnv: "TTS_KEY", ModelOverrides: speechAudioOutOverride("tts-1")},
	}
	if entry, ok := speechGenEntryFromProviders(ordered); !ok || entry.name != "speech" {
		t.Errorf("config-order pick: entry=%+v ok=%v, want the speech entry", entry, ok)
	}
}

// B1: an unconfigured call is a readable next-step error naming both fix
// surfaces (lab switch + capability declaration).
func TestGenerateSpeechUnconfiguredReadableError(t *testing.T) {
	tool := NewGenerateSpeechTool(GenerateSpeechConfig{
		ResolveKey: func(string) (string, bool) { return "", false },
		Proxy:      netclient.ProxySpec{Mode: "off"},
		SaveAudio:  func(string, []byte) (string, error) { return "", nil },
	})
	_, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"input": "你好"}))
	if err == nil {
		t.Fatal("unconfigured call must error")
	}
	msg := err.Error()
	for _, want := range []string{"not configured", "Settings", "gpt-4o-mini-tts"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing guidance %q", msg, want)
		}
	}
}

// B1: a found entry without a resolvable key points at the exact fix.
func TestGenerateSpeechMissingKeyReadableError(t *testing.T) {
	cfg := generateSpeechTestConfig(func(string, []byte) (string, error) { return "", nil })
	cfg.Providers = []config.ProviderEntry{{Name: "openai-speech", BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini-tts", APIKeyEnv: "OPENAI_TTS_KEY", ModelOverrides: speechAudioOutOverride("gpt-4o-mini-tts")}}
	cfg.ResolveKey = func(string) (string, bool) { return "", false }
	tool := NewGenerateSpeechTool(cfg)
	_, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"input": "hi"}))
	if err == nil {
		t.Fatal("missing key must error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "openai-speech") || !strings.Contains(msg, "Settings") {
		t.Errorf("error %q must name the connection and the fix surface", msg)
	}
}

func TestGenerateSpeechArgValidation(t *testing.T) {
	tool := NewGenerateSpeechTool(generateSpeechTestConfig(nil))
	if _, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"input": "  "})); err == nil || !strings.Contains(err.Error(), "input is required") {
		t.Errorf("empty input: err=%v, want input-required error", err)
	}
	long := strings.Repeat("字", 4097)
	if _, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"input": long})); err == nil || !strings.Contains(err.Error(), "4096") {
		t.Errorf("input over the 4096-char cap: err=%v, want cap error", err)
	}
	if _, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"input": "hi", "format": "midi"})); err == nil || !strings.Contains(err.Error(), "format") {
		t.Errorf("unsupported format: err=%v, want format error", err)
	}
}

// A1-shape happy path: OpenAI audio/speech — one POST, binary audio body →
// saver. The request must carry model/voice/input/response_format exactly and
// the result must list the saved path as a "generated-audio:" line (the
// desktop tool card parses that line to render the player).
func TestGenerateSpeechEndToEnd(t *testing.T) {
	var gotPath, gotAuth, gotContentType string
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write([]byte("RIFF....WAVEfmt fake-bytes"))
	}))
	defer server.Close()
	var savedMime string
	var savedRaw []byte
	cfg := generateSpeechTestConfig(func(mime string, raw []byte) (string, error) {
		savedMime, savedRaw = mime, raw
		return ".reasonix/attachments/generated-20261227-000000-000001.wav", nil
	})
	cfg.Providers = []config.ProviderEntry{{
		Name: "openai-speech", BaseURL: server.URL, Model: "gpt-4o-mini-tts", APIKeyEnv: "OPENAI_TTS_KEY",
		ModelOverrides: speechAudioOutOverride("gpt-4o-mini-tts"),
	}}
	tool := NewGenerateSpeechTool(cfg)
	out, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"input": "早上好，今天天气不错", "voice": "nova", "format": "wav"}))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if gotPath != "/v1/audio/speech" {
		t.Errorf("endpoint path = %q, want /v1/audio/speech", gotPath)
	}
	if gotAuth != "Bearer test-speech-key" {
		t.Errorf("Authorization = %q, want bearer key", gotAuth)
	}
	if gotContentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", gotContentType)
	}
	if gotBody["model"] != "gpt-4o-mini-tts" {
		t.Errorf("request model = %v, want gpt-4o-mini-tts (the declared model)", gotBody["model"])
	}
	if gotBody["input"] != "早上好，今天天气不错" {
		t.Errorf("request input = %v, want the tool input", gotBody["input"])
	}
	if gotBody["voice"] != "nova" {
		t.Errorf("request voice = %v, want nova", gotBody["voice"])
	}
	if gotBody["response_format"] != "wav" {
		t.Errorf("request response_format = %v, want wav", gotBody["response_format"])
	}
	if savedMime != "audio/wav" {
		t.Errorf("saved mime = %q, want audio/wav (declared from the requested format)", savedMime)
	}
	if string(savedRaw) != "RIFF....WAVEfmt fake-bytes" {
		t.Errorf("saved bytes = %q, want the provider audio body", savedRaw)
	}
	if !strings.Contains(out, "generated-audio: .reasonix/attachments/generated-20261227-000000-000001.wav") {
		t.Errorf("result %q must carry the generated-audio refs line", out)
	}
}

// Defaults: voice/format omitted → alloy + wav on the wire.
func TestGenerateSpeechDefaults(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write([]byte("RIFFfake"))
	}))
	defer server.Close()
	var savedMime string
	cfg := generateSpeechTestConfig(func(mime string, raw []byte) (string, error) {
		savedMime = mime
		return ".reasonix/attachments/generated-x.wav", nil
	})
	cfg.Providers = []config.ProviderEntry{{
		Name: "openai-speech", BaseURL: server.URL, Model: "tts-1", APIKeyEnv: "OPENAI_TTS_KEY",
		ModelOverrides: speechAudioOutOverride("tts-1"),
	}}
	tool := NewGenerateSpeechTool(cfg)
	if _, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"input": "hello"})); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if gotBody["voice"] != "alloy" || gotBody["response_format"] != "wav" {
		t.Errorf("defaults: voice=%v format=%v, want alloy/wav", gotBody["voice"], gotBody["response_format"])
	}
	if savedMime != "audio/wav" {
		t.Errorf("saved mime = %q, want audio/wav", savedMime)
	}
}

// base URLs with the /v1 suffix must not double it.
func TestSpeechEndpointJoin(t *testing.T) {
	if got := speechEndpoint("https://api.openai.com/v1"); got != "https://api.openai.com/v1/audio/speech" {
		t.Errorf("v1-suffixed base: %q", got)
	}
	if got := speechEndpoint("https://api.openai.com"); got != "https://api.openai.com/v1/audio/speech" {
		t.Errorf("bare base: %q", got)
	}
	if got := speechEndpoint(""); got != "https://api.openai.com/v1/audio/speech" {
		t.Errorf("empty base: %q", got)
	}
}

// A3: completed-but-rejected responses map to readable next-step errors.
func TestGenerateSpeechStatusErrors(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantSubstr []string
	}{
		{name: "key rejected", status: http.StatusUnauthorized, body: `{"error":{"message":"bad key"}}`, wantSubstr: []string{"key was rejected", "Settings"}},
		{name: "quota", status: http.StatusPaymentRequired, body: "insufficient quota", wantSubstr: []string{"quota"}},
		{name: "rate limited", status: http.StatusTooManyRequests, body: "slow down", wantSubstr: []string{"rate limited"}},
		{name: "model not found", status: http.StatusNotFound, body: "unknown model", wantSubstr: []string{"404", "Settings"}},
		{name: "bad request", status: http.StatusBadRequest, body: "voice not found", wantSubstr: []string{"400", "voice"}},
		{name: "server error", status: http.StatusInternalServerError, body: "boom", wantSubstr: []string{"retry"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			cfg := generateSpeechTestConfig(func(string, []byte) (string, error) { return "", nil })
			cfg.Providers = []config.ProviderEntry{{
				Name: "openai-speech", BaseURL: server.URL, Model: "gpt-4o-mini-tts", APIKeyEnv: "OPENAI_TTS_KEY",
				ModelOverrides: speechAudioOutOverride("gpt-4o-mini-tts"),
			}}
			tool := NewGenerateSpeechTool(cfg)
			_, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"input": "hi"}))
			if err == nil {
				t.Fatal("rejected response must error")
			}
			for _, want := range tc.wantSubstr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q missing %q", err.Error(), want)
				}
			}
		})
	}
}

// An empty 200 body is a broken response, not a zero-byte attachment.
func TestGenerateSpeechEmptyBodyError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	cfg := generateSpeechTestConfig(func(string, []byte) (string, error) { return ".reasonix/attachments/generated-x.wav", nil })
	cfg.Providers = []config.ProviderEntry{{
		Name: "openai-speech", BaseURL: server.URL, Model: "gpt-4o-mini-tts", APIKeyEnv: "OPENAI_TTS_KEY",
		ModelOverrides: speechAudioOutOverride("gpt-4o-mini-tts"),
	}}
	tool := NewGenerateSpeechTool(cfg)
	_, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"input": "hi"}))
	if err == nil || !strings.Contains(err.Error(), "empty audio body") {
		t.Errorf("empty body: err=%v, want empty-audio error", err)
	}
}

// A saver failure surfaces as a readable save error, not silent success.
func TestGenerateSpeechSaveFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("RIFFfake"))
	}))
	defer server.Close()
	cfg := generateSpeechTestConfig(func(string, []byte) (string, error) { return "", errors.New("disk full") })
	cfg.Providers = []config.ProviderEntry{{
		Name: "openai-speech", BaseURL: server.URL, Model: "gpt-4o-mini-tts", APIKeyEnv: "OPENAI_TTS_KEY",
		ModelOverrides: speechAudioOutOverride("gpt-4o-mini-tts"),
	}}
	tool := NewGenerateSpeechTool(cfg)
	_, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"input": "hi"}))
	if err == nil || !strings.Contains(err.Error(), "could not be saved") {
		t.Errorf("save failure: err=%v, want save error", err)
	}
}
