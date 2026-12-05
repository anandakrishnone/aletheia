package transcribe

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/anandakrishnone/aletheia/internal/store"
)

func TestAgentNativeDeferral(t *testing.T) {
	tr, err := New(Config{Backend: "agent-native"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := tr.Transcribe(context.Background(), store.Call{ID: 7, LocalPath: "/tmp/call.m4a"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Deferred || res.AudioPath != "/tmp/call.m4a" || res.Backend != "agent-native" {
		t.Fatalf("unexpected agent-native result: %+v", res)
	}
}

func TestGeminiInlineTranscription(t *testing.T) {
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "" {
			t.Errorf("API key leaked into URL query string: %s", r.URL.String())
		}
		if r.Header.Get("x-goog-api-key") != "test-key" {
			t.Errorf("missing x-goog-api-key header, got %q", r.Header.Get("x-goog-api-key"))
		}
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("temporary overload"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"parts": []map[string]any{{
						"text": `{"language":"en-ml","transcript":"Njan naale payment send cheyyam, definitely by 4pm.","summary":"Speaker promised payment tomorrow by 4pm.","segments":[{"start_sec":0,"end_sec":4.5,"speaker":"Speaker 1","text":"Njan naale payment send cheyyam, definitely by 4pm."}]}`,
					}},
				},
			}},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	audioFile := filepath.Join(t.TempDir(), "test.m4a")
	if err := os.WriteFile(audioFile, []byte("mock-audio-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	tr, err := New(Config{
		Backend:      "gemini",
		GeminiAPIKey: "test-key",
		GeminiModel:  "gemini-2.5-flash",
		GeminiBase:   srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := tr.Transcribe(context.Background(), store.Call{ID: 1, LocalPath: audioFile, ContactLabel: "Rahul"})
	if err != nil {
		t.Fatalf("gemini transcribe: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("expected retry after 503 (2 attempts), got %d", attempts)
	}
	if res.Language != "en-ml" || len(res.Segments) != 1 || res.Summary == "" {
		t.Fatalf("unexpected gemini result: %+v", res)
	}
}

func TestGeminiResumableUploadAndDeleteCleanup(t *testing.T) {
	deleted := false
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "secret-key" {
			t.Errorf("missing x-goog-api-key header on %s %s", r.Method, r.URL.Path)
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/upload/v1beta/files":
			w.Header().Set("X-Goog-Upload-URL", srv.URL+"/upload-target")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/upload-target":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"file":{"name":"files/abc123","uri":"https://example.invalid/files/abc123"}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1beta/files/abc123":
			deleted = true
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	audioFile := filepath.Join(t.TempDir(), "large.m4a")
	if err := os.WriteFile(audioFile, []byte("mock-large-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := &Gemini{APIKey: "secret-key", Model: "gemini-2.5-flash", BaseURL: srv.URL, Client: srv.Client()}
	uri, name, err := g.uploadResumable(context.Background(), srv.Client(), audioFile, "audio/mp4", 16)
	if err != nil || uri == "" || name != "files/abc123" {
		t.Fatalf("uploadResumable failed: uri=%q name=%q err=%v", uri, name, err)
	}
	g.deleteUploadedFile(srv.Client(), name)
	if !deleted {
		t.Fatalf("expected DELETE cleanup on /v1beta/files/abc123")
	}
}

func TestWhisperJSONParsers(t *testing.T) {
	cppRaw := []byte(`{"result":{"language":"en"},"transcription":[{"offsets":{"from":0,"to":2500},"text":" Hello world "},{"offsets":{"from":2500,"to":5000},"text":" Second line."}]}`)
	res, err := parseWhisperCPPJSON(cppRaw, "/tmp/a.m4a")
	if err != nil || res.Text != "Hello world Second line." || len(res.Segments) != 2 {
		t.Fatalf("unexpected whisper.cpp parse: %+v err=%v", res, err)
	}

	oaiRaw := []byte(`{"language":"ta","text":"Vanakkam friend","segments":[{"start":0.0,"end":2.1,"text":"Vanakkam friend"}]}`)
	res2, err := parseOpenAIWhisperJSON(oaiRaw, "/tmp/b.m4a")
	if err != nil || res2.Language != "ta" || len(res2.Segments) != 1 {
		t.Fatalf("unexpected openai whisper parse: %+v err=%v", res2, err)
	}
}

func TestWhisperBackendsAndHelpers(t *testing.T) {
	// Helper coverage: audioMIMEType, stripCodeFences, New errors, Name().
	mimeCases := map[string]string{
		"a.m4a": "audio/mp4", "a.mp4": "audio/mp4", "a.mp3": "audio/mpeg",
		"a.wav": "audio/wav", "a.ogg": "audio/ogg", "a.opus": "audio/ogg",
		"a.amr": "audio/amr", "a.3gp": "audio/3gpp", "a.aac": "audio/aac",
		"a.bin": "audio/mp4",
	}
	for path, want := range mimeCases {
		if got := audioMIMEType(path); got != want {
			t.Errorf("audioMIMEType(%q) = %q, want %q", path, got, want)
		}
	}
	if got := stripCodeFences("```json\n{\"a\":1}\n```"); got != `{"a":1}` {
		t.Fatalf("stripCodeFences unexpected: %q", got)
	}
	if _, err := New(Config{Backend: "unknown-backend"}); err == nil {
		t.Fatalf("expected error on unknown backend")
	}
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	if _, err := New(Config{Backend: "gemini"}); err == nil {
		t.Fatalf("expected error when gemini key missing")
	}

	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test helper")
	}

	binDir := t.TempDir()
	audioFile := filepath.Join(binDir, "sample_call.m4a")
	_ = os.WriteFile(audioFile, []byte("mock-audio"), 0o600)

	// Fake ffmpeg + whisper-cli (whisper.cpp).
	fakeFFmpeg := filepath.Join(binDir, "ffmpeg")
	_ = os.WriteFile(fakeFFmpeg, []byte("#!/bin/sh\nfor last; do true; done\nprintf 'RIFF' > \"$last\"\n"), 0o755)

	fakeCPP := filepath.Join(binDir, "whisper-cli")
	_ = os.WriteFile(fakeCPP, []byte(`#!/bin/sh
OUT=""
while [ $# -gt 0 ]; do
  if [ "$1" = "-of" ]; then OUT="$2"; shift 2; continue; fi
  shift
done
printf '{"result":{"language":"en"},"transcription":[{"offsets":{"from":0,"to":1500},"text":"Confirmed Friday."}]}' > "${OUT}.json"
`), 0o755)

	trCPP, err := New(Config{Backend: "whisper", WhisperBin: fakeCPP, WhisperModel: "/tmp/ggml-tiny.bin", FFmpegBin: fakeFFmpeg, Language: "en"})
	if err != nil || trCPP.Name() != "whisper" {
		t.Fatalf("New whisper-cli failed: %v", err)
	}
	resCPP, err := trCPP.Transcribe(context.Background(), store.Call{ID: 10, LocalPath: audioFile})
	if err != nil || resCPP.Text != "Confirmed Friday." || resCPP.Language != "en" {
		t.Fatalf("whisper-cli transcribe failed: %+v err=%v", resCPP, err)
	}

	// Fake OpenAI whisper CLI.
	fakeOAI := filepath.Join(binDir, "whisper")
	_ = os.WriteFile(fakeOAI, []byte(`#!/bin/sh
OUTDIR=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--output_dir" ]; then OUTDIR="$2"; shift 2; continue; fi
  shift
done
printf '{"language":"hi","text":"Kal bhej dunga","segments":[{"start":0,"end":2,"text":"Kal bhej dunga"}]}' > "${OUTDIR}/sample_call.json"
`), 0o755)

	trOAI, err := New(Config{Backend: "whisper", WhisperBin: fakeOAI, Language: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	resOAI, err := trOAI.Transcribe(context.Background(), store.Call{ID: 11, LocalPath: audioFile})
	if err != nil || resOAI.Text != "Kal bhej dunga" || resOAI.Language != "hi" {
		t.Fatalf("openai whisper transcribe failed: %+v err=%v", resOAI, err)
	}

	// Missing local path error check.
	if _, err := trOAI.Transcribe(context.Background(), store.Call{ID: 12}); err == nil {
		t.Fatalf("expected error on missing local path")
	}
}
