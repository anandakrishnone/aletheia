package transcribe

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/anandakrishnone/aletheia/internal/store"
)

// Result holds the output of transcribing a Samsung call recording.
type Result struct {
	Backend   string                    `json:"backend"`
	Language  string                    `json:"language,omitempty"`
	Text      string                    `json:"text,omitempty"`
	Summary   string                    `json:"summary,omitempty"`
	Segments  []store.TranscriptSegment `json:"segments,omitempty"`
	Deferred  bool                      `json:"deferred,omitempty"` // true for agent-native
	AudioPath string                    `json:"audio_path,omitempty"`
}

// Transcriber defines a pluggable call transcription backend.
type Transcriber interface {
	Name() string
	Transcribe(ctx context.Context, call store.Call) (Result, error)
}

// Config selects and configures a transcription backend.
type Config struct {
	Backend      string // "agent-native", "gemini", "whisper"
	GeminiAPIKey string
	GeminiModel  string
	GeminiBase   string
	WhisperBin   string
	WhisperModel string
	FFmpegBin    string
	Language     string // optional hint (e.g. "en", "ml", "hi", "ta", "auto")
}

// New constructs the configured Transcriber backend.
func New(cfg Config) (Transcriber, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Backend)) {
	case "", "agent-native", "agent":
		return &AgentNative{}, nil
	case "gemini":
		key := strings.TrimSpace(cfg.GeminiAPIKey)
		if key == "" {
			key = strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
		}
		if key == "" {
			return nil, fmt.Errorf("gemini backend requires GEMINI_API_KEY or --gemini-api-key")
		}
		model := strings.TrimSpace(cfg.GeminiModel)
		if model == "" {
			model = strings.TrimSpace(os.Getenv("ALETHEIA_GEMINI_MODEL"))
		}
		if model == "" {
			model = "gemini-2.5-flash"
		}
		base := strings.TrimSpace(cfg.GeminiBase)
		if base == "" {
			base = "https://generativelanguage.googleapis.com"
		}
		return &Gemini{
			APIKey:   key,
			Model:    model,
			BaseURL:  strings.TrimRight(base, "/"),
			Language: strings.TrimSpace(cfg.Language),
			Client:   &http.Client{Timeout: 5 * time.Minute},
		}, nil
	case "whisper", "whisper.cpp":
		return &Whisper{
			Binary:    strings.TrimSpace(cfg.WhisperBin),
			ModelPath: strings.TrimSpace(cfg.WhisperModel),
			FFmpegBin: strings.TrimSpace(cfg.FFmpegBin),
			Language:  strings.TrimSpace(cfg.Language),
		}, nil
	default:
		return nil, fmt.Errorf("unknown transcription backend %q (expected agent-native, gemini, or whisper)", cfg.Backend)
	}
}

// --- 1. agent-native backend (100% local deferral to multimodal AI agent) ---

type AgentNative struct{}

func (a *AgentNative) Name() string { return "agent-native" }

func (a *AgentNative) Transcribe(_ context.Context, call store.Call) (Result, error) {
	if strings.TrimSpace(call.LocalPath) == "" {
		return Result{}, fmt.Errorf("call %d has no local audio path", call.ID)
	}
	return Result{
		Backend:   "agent-native",
		Deferred:  true,
		AudioPath: call.LocalPath,
	}, nil
}

// --- 2. Gemini API backend (ideal for multilingual / code-mixed phone calls) ---

type Gemini struct {
	APIKey   string
	Model    string
	BaseURL  string
	Language string
	Client   *http.Client
}

func (g *Gemini) Name() string { return "gemini" }

const geminiInlineMaxBytes = 15 * 1024 * 1024 // 15 MiB

func (g *Gemini) Transcribe(ctx context.Context, call store.Call) (Result, error) {
	if strings.TrimSpace(call.LocalPath) == "" {
		return Result{}, fmt.Errorf("call %d has no local audio path", call.ID)
	}
	st, err := os.Stat(call.LocalPath)
	if err != nil {
		return Result{}, fmt.Errorf("stat audio: %w", err)
	}
	mime := audioMIMEType(call.LocalPath)
	client := g.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}

	var audioPart map[string]any
	var uploadedFileName string
	if st.Size() <= geminiInlineMaxBytes {
		raw, err := os.ReadFile(call.LocalPath)
		if err != nil {
			return Result{}, fmt.Errorf("read audio: %w", err)
		}
		audioPart = map[string]any{
			"inlineData": map[string]any{
				"mimeType": mime,
				"data":     base64.StdEncoding.EncodeToString(raw),
			},
		}
	} else {
		fileURI, fileName, err := g.uploadResumable(ctx, client, call.LocalPath, mime, st.Size())
		if err != nil {
			return Result{}, fmt.Errorf("gemini file upload: %w", err)
		}
		uploadedFileName = fileName
		defer g.deleteUploadedFile(client, uploadedFileName)
		audioPart = map[string]any{
			"fileData": map[string]any{
				"mimeType": mime,
				"fileUri":  fileURI,
			},
		}
	}

	langHint := ""
	if g.Language != "" && !strings.EqualFold(g.Language, "auto") {
		langHint = fmt.Sprintf(" Expected language(s): %s.", g.Language)
	}
	prompt := fmt.Sprintf(
		"Transcribe this phone call recording accurately verbatim, preserving code-switching and multilingual speech in natural script or clear Romanized + English form where spoken.%s "+
			"Identify speakers neutrally as 'Speaker 1' and 'Speaker 2' (or '%s' if clearly identifiable). Do NOT invent content or make psychological diagnoses. "+
			"Return strictly valid JSON with keys: "+
			`{"language": "detected language(s)", "transcript": "full verbatim transcript", "summary": "2-3 sentence factual summary of topics and concrete commitments", "segments": [{"start_sec": 0.0, "end_sec": 5.2, "speaker": "Speaker 1", "text": "..."}]}.`,
		langHint, call.ContactLabel,
	)

	reqBody := map[string]any{
		"contents": []map[string]any{{
			"parts": []any{
				audioPart,
				map[string]any{"text": prompt},
			},
		}},
		"generationConfig": map[string]any{
			"temperature":      0.1,
			"responseMimeType": "application/json",
		},
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return Result{}, err
	}

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", g.BaseURL, g.Model)
	respBytes, statusCode, err := g.doJSONWithRetry(ctx, client, endpoint, payload, 2)
	if err != nil {
		return Result{}, fmt.Errorf("gemini request: %w", err)
	}
	if statusCode >= 400 {
		return Result{}, fmt.Errorf("gemini API HTTP %d: %s", statusCode, strings.TrimSpace(string(respBytes)))
	}

	var apiResp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBytes, &apiResp); err != nil {
		return Result{}, fmt.Errorf("decode gemini response: %w", err)
	}
	if len(apiResp.Candidates) == 0 || len(apiResp.Candidates[0].Content.Parts) == 0 {
		return Result{}, fmt.Errorf("gemini returned empty transcript response")
	}

	rawText := strings.TrimSpace(apiResp.Candidates[0].Content.Parts[0].Text)
	rawText = stripCodeFences(rawText)

	var parsed struct {
		Language   string                    `json:"language"`
		Transcript string                    `json:"transcript"`
		Summary    string                    `json:"summary"`
		Segments   []store.TranscriptSegment `json:"segments"`
	}
	if err := json.Unmarshal([]byte(rawText), &parsed); err != nil || strings.TrimSpace(parsed.Transcript) == "" {
		// Graceful fallback if model returned plain text.
		return Result{
			Backend:   "gemini:" + g.Model,
			Language:  g.Language,
			Text:      rawText,
			AudioPath: call.LocalPath,
		}, nil
	}

	return Result{
		Backend:   "gemini:" + g.Model,
		Language:  parsed.Language,
		Text:      strings.TrimSpace(parsed.Transcript),
		Summary:   strings.TrimSpace(parsed.Summary),
		Segments:  parsed.Segments,
		AudioPath: call.LocalPath,
	}, nil
}

func (g *Gemini) doJSONWithRetry(ctx context.Context, client *http.Client, endpoint string, payload []byte, maxRetries int) ([]byte, int, error) {
	var lastBody []byte
	var lastStatus int
	backoff := 250 * time.Millisecond
	for attempt := 0; attempt <= maxRetries; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-goog-api-key", g.APIKey)

		resp, err := client.Do(req)
		if err != nil {
			if attempt == maxRetries || ctx.Err() != nil {
				return nil, 0, err
			}
		} else {
			body, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if readErr != nil {
				return nil, resp.StatusCode, readErr
			}
			lastBody, lastStatus = body, resp.StatusCode
			if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
				return body, resp.StatusCode, nil
			}
			if attempt == maxRetries {
				return body, resp.StatusCode, nil
			}
		}
		select {
		case <-ctx.Done():
			return lastBody, lastStatus, ctx.Err()
		case <-time.After(backoff):
			backoff *= 2
		}
	}
	return lastBody, lastStatus, nil
}

func (g *Gemini) uploadResumable(ctx context.Context, client *http.Client, filePath, mime string, size int64) (uri string, name string, err error) {
	initURL := fmt.Sprintf("%s/upload/v1beta/files", g.BaseURL)
	meta, _ := json.Marshal(map[string]any{"file": map[string]any{"display_name": filepath.Base(filePath)}})

	initReq, err := http.NewRequestWithContext(ctx, http.MethodPost, initURL, bytes.NewReader(meta))
	if err != nil {
		return "", "", err
	}
	initReq.Header.Set("x-goog-api-key", g.APIKey)
	initReq.Header.Set("X-Goog-Upload-Protocol", "resumable")
	initReq.Header.Set("X-Goog-Upload-Command", "start")
	initReq.Header.Set("X-Goog-Upload-Header-Content-Length", fmt.Sprintf("%d", size))
	initReq.Header.Set("X-Goog-Upload-Header-Content-Type", mime)
	initReq.Header.Set("Content-Type", "application/json")

	initResp, err := client.Do(initReq)
	if err != nil {
		return "", "", err
	}
	_ = initResp.Body.Close()
	if initResp.StatusCode >= 400 {
		return "", "", fmt.Errorf("upload start HTTP %d", initResp.StatusCode)
	}
	uploadURL := initResp.Header.Get("X-Goog-Upload-URL")
	if uploadURL == "" {
		return "", "", fmt.Errorf("missing X-Goog-Upload-URL header")
	}

	f, err := os.Open(filePath)
	if err != nil {
		return "", "", err
	}
	defer f.Close()

	upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, f)
	if err != nil {
		return "", "", err
	}
	upReq.ContentLength = size
	upReq.Header.Set("x-goog-api-key", g.APIKey)
	upReq.Header.Set("X-Goog-Upload-Offset", "0")
	upReq.Header.Set("X-Goog-Upload-Command", "upload, finalize")

	upResp, err := client.Do(upReq)
	if err != nil {
		return "", "", err
	}
	defer upResp.Body.Close()
	body, _ := io.ReadAll(upResp.Body)
	if upResp.StatusCode >= 400 {
		return "", "", fmt.Errorf("upload finalize HTTP %d: %s", upResp.StatusCode, strings.TrimSpace(string(body)))
	}
	var res struct {
		File struct {
			Name string `json:"name"`
			URI  string `json:"uri"`
		} `json:"file"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.File.URI == "" {
		return "", "", fmt.Errorf("parse uploaded file URI failed: %s", string(body))
	}
	return res.File.URI, res.File.Name, nil
}

// deleteUploadedFile removes the temporary remote audio file immediately after transcription so
// private recordings do not linger on the Gemini Files API.
func (g *Gemini) deleteUploadedFile(client *http.Client, fileName string) {
	fileName = strings.TrimLeft(strings.TrimSpace(fileName), "/")
	if fileName == "" {
		return
	}
	dCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	delURL := fmt.Sprintf("%s/v1beta/%s", g.BaseURL, fileName)
	req, err := http.NewRequestWithContext(dCtx, http.MethodDelete, delURL, nil)
	if err != nil {
		return
	}
	req.Header.Set("x-goog-api-key", g.APIKey)
	if resp, err := client.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

// --- 3. Local Whisper / whisper.cpp backend (100% offline) ---

type Whisper struct {
	Binary    string // "whisper-cli" (whisper.cpp) or "whisper" (OpenAI CLI)
	ModelPath string // path to ggml-*.bin (for whisper.cpp) or model size e.g. "medium" (for OpenAI whisper)
	FFmpegBin string
	Language  string
}

func (w *Whisper) Name() string { return "whisper" }

func (w *Whisper) Transcribe(ctx context.Context, call store.Call) (Result, error) {
	if strings.TrimSpace(call.LocalPath) == "" {
		return Result{}, fmt.Errorf("call %d has no local audio path", call.ID)
	}
	bin, isCPP, err := w.resolveBinary()
	if err != nil {
		return Result{}, err
	}

	tmpDir, err := os.MkdirTemp("", "aletheia-whisper-*")
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	if isCPP {
		return w.runWhisperCPP(ctx, bin, call.LocalPath, tmpDir)
	}
	return w.runOpenAIWhisper(ctx, bin, call.LocalPath, tmpDir)
}

func (w *Whisper) resolveBinary() (bin string, isCPP bool, err error) {
	if w.Binary != "" {
		p, err := exec.LookPath(w.Binary)
		if err != nil {
			return "", false, fmt.Errorf("whisper binary %q not found: %w", w.Binary, err)
		}
		base := strings.ToLower(filepath.Base(p))
		return p, strings.Contains(base, "whisper-cli") || strings.Contains(base, "whisper-cpp"), nil
	}
	for _, cand := range []string{"whisper-cli", "whisper-cpp"} {
		if p, err := exec.LookPath(cand); err == nil {
			return p, true, nil
		}
	}
	if p, err := exec.LookPath("whisper"); err == nil {
		return p, false, nil
	}
	return "", false, fmt.Errorf("neither whisper-cli (whisper.cpp) nor whisper CLI found in PATH")
}

func (w *Whisper) runWhisperCPP(ctx context.Context, bin, audioPath, tmpDir string) (Result, error) {
	model := strings.TrimSpace(w.ModelPath)
	if model == "" {
		model = strings.TrimSpace(os.Getenv("ALETHEIA_WHISPER_MODEL"))
	}
	if model == "" {
		return Result{}, fmt.Errorf("whisper.cpp requires --whisper-model or ALETHEIA_WHISPER_MODEL path to a ggml model file")
	}

	wavPath := filepath.Join(tmpDir, "audio.wav")
	ffmpegBin := w.FFmpegBin
	if ffmpegBin == "" {
		ffmpegBin = "ffmpeg"
	}
	ffCmd := exec.CommandContext(ctx, ffmpegBin, "-y", "-i", audioPath, "-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", wavPath)
	if out, err := ffCmd.CombinedOutput(); err != nil {
		return Result{}, fmt.Errorf("ffmpeg wav conversion failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	outPrefix := filepath.Join(tmpDir, "transcript")
	args := []string{"-m", model, "-f", wavPath, "-oj", "-of", outPrefix}
	if w.Language != "" {
		args = append(args, "-l", w.Language)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return Result{}, fmt.Errorf("whisper-cli failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	raw, err := os.ReadFile(outPrefix + ".json")
	if err != nil {
		return Result{}, fmt.Errorf("read whisper-cli JSON output: %w", err)
	}
	return parseWhisperCPPJSON(raw, audioPath)
}

func (w *Whisper) runOpenAIWhisper(ctx context.Context, bin, audioPath, tmpDir string) (Result, error) {
	model := strings.TrimSpace(w.ModelPath)
	if model == "" {
		model = "turbo"
	}
	args := []string{audioPath, "--model", model, "--output_format", "json", "--output_dir", tmpDir}
	if w.Language != "" && !strings.EqualFold(w.Language, "auto") {
		args = append(args, "--language", w.Language)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return Result{}, fmt.Errorf("whisper CLI failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	stem := strings.TrimSuffix(filepath.Base(audioPath), filepath.Ext(audioPath))
	raw, err := os.ReadFile(filepath.Join(tmpDir, stem+".json"))
	if err != nil {
		return Result{}, fmt.Errorf("read whisper JSON output: %w", err)
	}
	return parseOpenAIWhisperJSON(raw, audioPath)
}

func parseWhisperCPPJSON(data []byte, audioPath string) (Result, error) {
	var parsed struct {
		Result struct {
			Language string `json:"language"`
		} `json:"result"`
		Transcription []struct {
			Offsets struct {
				From int64 `json:"from"`
				To   int64 `json:"to"`
			} `json:"offsets"`
			Text string `json:"text"`
		} `json:"transcription"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return Result{}, err
	}
	var segs []store.TranscriptSegment
	var parts []string
	for _, t := range parsed.Transcription {
		txt := strings.TrimSpace(t.Text)
		if txt == "" {
			continue
		}
		parts = append(parts, txt)
		segs = append(segs, store.TranscriptSegment{
			StartSec: float64(t.Offsets.From) / 1000.0,
			EndSec:   float64(t.Offsets.To) / 1000.0,
			Text:     txt,
		})
	}
	return Result{
		Backend:   "whisper.cpp",
		Language:  parsed.Result.Language,
		Text:      strings.Join(parts, " "),
		Segments:  segs,
		AudioPath: audioPath,
	}, nil
}

func parseOpenAIWhisperJSON(data []byte, audioPath string) (Result, error) {
	var parsed struct {
		Language string `json:"language"`
		Text     string `json:"text"`
		Segments []struct {
			Start float64 `json:"start"`
			End   float64 `json:"end"`
			Text  string  `json:"text"`
		} `json:"segments"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return Result{}, err
	}
	segs := make([]store.TranscriptSegment, 0, len(parsed.Segments))
	for _, s := range parsed.Segments {
		if txt := strings.TrimSpace(s.Text); txt != "" {
			segs = append(segs, store.TranscriptSegment{StartSec: s.Start, EndSec: s.End, Text: txt})
		}
	}
	return Result{
		Backend:   "whisper",
		Language:  parsed.Language,
		Text:      strings.TrimSpace(parsed.Text),
		Segments:  segs,
		AudioPath: audioPath,
	}, nil
}

func audioMIMEType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".m4a", ".mp4":
		return "audio/mp4"
	case ".aac":
		return "audio/aac"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".ogg", ".opus":
		return "audio/ogg"
	case ".amr", ".3ga":
		return "audio/amr"
	case ".3gp":
		return "audio/3gpp"
	default:
		return "audio/mp4"
	}
}

func stripCodeFences(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx != -1 {
			s = s[idx+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	return strings.TrimSpace(s)
}
