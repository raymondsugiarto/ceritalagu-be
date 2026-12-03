package gemini_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yourorg/music-api/internal/module/aiprovider"
	"github.com/yourorg/music-api/internal/module/aiprovider/gemini"
)

// fakeAPI serves one canned reply and records the request it got.
type fakeAPI struct {
	status int
	reply  string
	method string
	path   string
	key    string
	body   map[string]any
}

func (f *fakeAPI) start(t *testing.T) aiprovider.Config {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.method, f.path, f.key = r.Method, r.URL.Path, r.Header.Get("x-goog-api-key")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &f.body)
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, f.reply)
	}))
	t.Cleanup(srv.Close)
	return aiprovider.Config{BaseURL: srv.URL, APIKey: "test-key", Model: "gemini-test"}
}

const validJSON = `{"title":"Untuk Ibu","lyrics":"[Verse]\nHari ini aku bernyanyi\n[Chorus]\nIbu, terima kasih","style_prompt":"pop ballad, female vocal, 90 BPM","vocal_gender":"female","language":"id","mood":"hangat"}`

// reply wraps text as one candidate part, the way generateContent returns it.
func reply(text string) string {
	b, _ := json.Marshal(map[string]any{
		"candidates": []any{map[string]any{
			"content":      map[string]any{"role": "model", "parts": []any{map[string]any{"text": text}}},
			"finishReason": "STOP",
		}},
	})
	return string(b)
}

var prompt = aiprovider.LyricsStyleRequest{SystemPrompt: "Kamu penulis lagu.", UserPrompt: "Untuk Ibu."}

func TestGenerateLyricsStyle_ParsesJSONReply(t *testing.T) {
	t.Parallel()
	api := &fakeAPI{status: 200, reply: reply(validJSON)}
	cfg := api.start(t)

	got, err := gemini.NewTextAdapter(http.DefaultClient).GenerateLyricsStyle(context.Background(), prompt, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Untuk Ibu" || got.VocalGender != "female" || got.Language != "id" {
		t.Fatalf("unexpected result: %+v", got)
	}
	if api.method != http.MethodPost || api.path != "/v1beta/models/gemini-test:generateContent" || api.key != "test-key" {
		t.Fatalf("wrong request: %s %s key=%s", api.method, api.path, api.key)
	}
	gc := api.body["generationConfig"].(map[string]any)
	if gc["responseMimeType"] != "application/json" {
		t.Fatalf("JSON mode not requested: %v", gc)
	}
	if gc["maxOutputTokens"] != float64(8192) {
		t.Fatalf("default maxOutputTokens not sent: %v", gc)
	}
	sys := api.body["systemInstruction"].(map[string]any)
	if sys["parts"].([]any)[0].(map[string]any)["text"] != "Kamu penulis lagu." {
		t.Fatalf("system prompt not sent as systemInstruction: %v", sys)
	}
}

func TestGenerateLyricsStyle_SkipsThoughtParts(t *testing.T) {
	t.Parallel()
	body, _ := json.Marshal(map[string]any{"candidates": []any{map[string]any{
		"content": map[string]any{"parts": []any{
			map[string]any{"text": "Sedang berpikir tentang lagu...", "thought": true},
			map[string]any{"text": validJSON},
		}},
		"finishReason": "STOP",
	}}})
	api := &fakeAPI{status: 200, reply: string(body)}
	cfg := api.start(t)

	got, err := gemini.NewTextAdapter(http.DefaultClient).GenerateLyricsStyle(context.Background(), prompt, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Untuk Ibu" {
		t.Fatalf("thinking text leaked into the reply: %+v", got)
	}
}

func TestGenerateLyricsStyle_Params(t *testing.T) {
	t.Parallel()
	api := &fakeAPI{status: 200, reply: reply(validJSON)}
	cfg := api.start(t)
	cfg.Params = map[string]any{"temperature": 0.7, "max_output_tokens": float64(4096)}

	if _, err := gemini.NewTextAdapter(http.DefaultClient).GenerateLyricsStyle(context.Background(), prompt, cfg); err != nil {
		t.Fatal(err)
	}
	gc := api.body["generationConfig"].(map[string]any)
	if gc["temperature"] != 0.7 || gc["maxOutputTokens"] != float64(4096) {
		t.Fatalf("params not applied: %v", gc)
	}
}

func TestGenerateLyricsStyle_PromptBlocked(t *testing.T) {
	t.Parallel()
	api := &fakeAPI{status: 200, reply: `{"promptFeedback":{"blockReason":"SAFETY"}}`}
	cfg := api.start(t)

	_, err := gemini.NewTextAdapter(http.DefaultClient).GenerateLyricsStyle(context.Background(), prompt, cfg)
	assertKind(t, err, aiprovider.KindContentFlagged)
}

func TestGenerateLyricsStyle_NoText(t *testing.T) {
	t.Parallel()
	api := &fakeAPI{status: 200, reply: `{"candidates":[{"content":{"parts":[]},"finishReason":"MAX_TOKENS"}]}`}
	cfg := api.start(t)

	_, err := gemini.NewTextAdapter(http.DefaultClient).GenerateLyricsStyle(context.Background(), prompt, cfg)
	assertKind(t, err, aiprovider.KindInvalidOutput)
}

func TestGenerateLyricsStyle_BadJSONIsInvalidOutput(t *testing.T) {
	t.Parallel()
	api := &fakeAPI{status: 200, reply: reply("maaf, saya tidak bisa menulis lagu ini")}
	cfg := api.start(t)

	_, err := gemini.NewTextAdapter(http.DefaultClient).GenerateLyricsStyle(context.Background(), prompt, cfg)
	assertKind(t, err, aiprovider.KindInvalidOutput)
}

func TestGenerateLyricsStyle_HTTPErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		status int
		body   string
		want   aiprovider.ErrorKind
	}{
		{"bad key", 400, `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT"}}`, aiprovider.KindAuth},
		{"forbidden", 403, `{"error":{"code":403,"message":"denied","status":"PERMISSION_DENIED"}}`, aiprovider.KindAuth},
		{"rate limit", 429, `{"error":{"code":429,"message":"quota","status":"RESOURCE_EXHAUSTED"}}`, aiprovider.KindRateLimited},
		{"no billing", 400, `{"error":{"code":400,"message":"Billing account not enabled","status":"FAILED_PRECONDITION"}}`, aiprovider.KindInsufficientBalance},
		{"server down", 503, `{"error":{"code":503,"message":"overloaded","status":"UNAVAILABLE"}}`, aiprovider.KindUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api := &fakeAPI{status: tc.status, reply: tc.body}
			cfg := api.start(t)
			_, err := gemini.NewTextAdapter(http.DefaultClient).GenerateLyricsStyle(context.Background(), prompt, cfg)
			assertKind(t, err, tc.want)
		})
	}
}

func assertKind(t *testing.T, err error, want aiprovider.ErrorKind) {
	t.Helper()
	if err == nil {
		t.Fatalf("want error kind %s, got nil", want)
	}
	var pe *aiprovider.Error
	if !errors.As(err, &pe) {
		t.Fatalf("want *aiprovider.Error, got %T: %v", err, err)
	}
	if pe.Kind != want {
		t.Fatalf("want kind %s, got %s (%v)", want, pe.Kind, err)
	}
}
