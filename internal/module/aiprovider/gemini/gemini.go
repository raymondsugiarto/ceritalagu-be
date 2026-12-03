// Package gemini holds the Gemini text adapter for lyrics & style. It calls the Gemini API
// generateContent endpoint (POST /v1beta/models/{model}:generateContent) with a JSON response
// mime type, then parses the reply with the same contract the MiniMax text adapter uses.
// Shapes follow ai.google.dev/gemini-api/docs (see docs/superpowers/specs/2026-12-04-gemini-text-lyrics-design.md).
package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yourorg/music-api/internal/module/aiprovider"
)

const (
	providerName = "gemini"
	// DefaultBaseURL is the Gemini API host. Admins can override it per provider.
	DefaultBaseURL = "https://generativelanguage.googleapis.com"
	// DefaultModel is used when the admin leaves the model empty.
	DefaultModel = "gemini-2.5-flash"
	// defaultMaxOutputTokens leaves room for thinking tokens, which Gemini 2.5 counts in this budget.
	defaultMaxOutputTokens = 8192

	apiVersion     = "/v1beta"
	defaultTimeout = 2 * time.Minute
	maxBodyBytes   = 4 << 20
	logMaxString   = 8000
	logMaxTotal    = 32000
)

// Register adds the Gemini text adapter to r.
func Register(r *aiprovider.Registry) {
	r.RegisterLyricsStyle(aiprovider.AdapterGeminiText, NewTextAdapter(&http.Client{}))
}

// Catalog describes the Gemini text adapter for the admin provider form.
func Catalog() []aiprovider.AdapterInfo {
	return []aiprovider.AdapterInfo{
		{Type: aiprovider.AdapterGeminiText, Category: aiprovider.CategoryLyricsStyle, Label: "Google Gemini Text",
			Help:           "Pakai API key Gemini dengan billing aktif (pay-as-you-go). Langganan Gemini app tidak berlaku.",
			DefaultBaseURL: DefaultBaseURL, DefaultModel: DefaultModel, Models: []string{DefaultModel},
			Params: []aiprovider.ParamSpec{
				{Key: "temperature", Label: "Temperature", Kind: aiprovider.ParamFloat, Min: aiprovider.Bound(0),
					Max: aiprovider.Bound(2), Placeholder: "default model"},
				{Key: "max_output_tokens", Label: "Maks. token output", Kind: aiprovider.ParamInt,
					Min: aiprovider.Bound(1024), Max: aiprovider.Bound(65536), Placeholder: fmt.Sprint(defaultMaxOutputTokens)},
			}},
	}
}

type part struct {
	Text    string `json:"text,omitempty"`
	Thought bool   `json:"thought,omitempty"`
}

type content struct {
	Role  string `json:"role,omitempty"`
	Parts []part `json:"parts"`
}

type generationConfig struct {
	ResponseMimeType string   `json:"responseMimeType"`
	Temperature      *float64 `json:"temperature,omitempty"`
	MaxOutputTokens  int      `json:"maxOutputTokens"`
}

type generateRequest struct {
	SystemInstruction *content         `json:"systemInstruction,omitempty"`
	Contents          []content        `json:"contents"`
	GenerationConfig  generationConfig `json:"generationConfig"`
}

type generateResponse struct {
	Candidates []struct {
		Content      content `json:"content"`
		FinishReason string  `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
}

// apiError is Google's error envelope: {"error":{"code":400,"message":"...","status":"INVALID_ARGUMENT"}}.
type apiError struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

// TextAdapter generates lyrics & style through Gemini generateContent.
// Params (ai_provider.params): temperature (float), max_output_tokens (int).
type TextAdapter struct {
	http *http.Client
}

// NewTextAdapter returns the Gemini lyrics & style adapter.
func NewTextAdapter(h *http.Client) *TextAdapter { return &TextAdapter{http: h} }

var _ aiprovider.LyricsStyleProvider = (*TextAdapter)(nil)

// GenerateLyricsStyle sends the rendered prompt and parses the JSON reply.
func (a *TextAdapter) GenerateLyricsStyle(ctx context.Context, req aiprovider.LyricsStyleRequest, cfg aiprovider.Config) (aiprovider.LyricsStyleResult, error) {
	in := generateRequest{
		Contents: []content{{Role: "user", Parts: []part{{Text: req.UserPrompt}}}},
		GenerationConfig: generationConfig{
			ResponseMimeType: "application/json",
			MaxOutputTokens:  intParam(cfg.Params, "max_output_tokens", defaultMaxOutputTokens),
		},
	}
	if req.SystemPrompt != "" {
		in.SystemInstruction = &content{Parts: []part{{Text: req.SystemPrompt}}}
	}
	if t, ok := floatParam(cfg.Params, "temperature"); ok {
		in.GenerationConfig.Temperature = &t
	}

	var out generateResponse
	if err := a.do(ctx, cfg, http.MethodPost, "/models/"+url.PathEscape(modelOr(cfg.Model))+":generateContent", in, &out); err != nil {
		return aiprovider.LyricsStyleResult{}, err
	}
	if r := out.PromptFeedback.BlockReason; r != "" {
		return aiprovider.LyricsStyleResult{}, &aiprovider.Error{Kind: aiprovider.KindContentFlagged, Provider: providerName, Message: "prompt blocked: " + r}
	}
	if len(out.Candidates) == 0 {
		return aiprovider.LyricsStyleResult{}, &aiprovider.Error{Kind: aiprovider.KindInvalidOutput, Provider: providerName, Message: "no candidates"}
	}
	cand := out.Candidates[0]
	if isSafetyFinish(cand.FinishReason) {
		return aiprovider.LyricsStyleResult{}, &aiprovider.Error{Kind: aiprovider.KindContentFlagged, Provider: providerName, Message: "output blocked: " + cand.FinishReason}
	}
	text := replyText(cand.Content.Parts)
	if text == "" {
		return aiprovider.LyricsStyleResult{}, &aiprovider.Error{Kind: aiprovider.KindInvalidOutput, Provider: providerName,
			Message: fmt.Sprintf("no text in reply (finishReason %q)", cand.FinishReason)}
	}
	return aiprovider.ParseLyricsStyle(providerName, text)
}

// TestConnection checks the key and model with GET /v1beta/models/{model}, which generates nothing.
func (a *TextAdapter) TestConnection(ctx context.Context, cfg aiprovider.Config) error {
	var out struct {
		Name string `json:"name"`
	}
	return a.do(ctx, cfg, http.MethodGet, "/models/"+url.PathEscape(modelOr(cfg.Model)), nil, &out)
}

// replyText joins the text parts of the answer, skipping the thinking parts.
func replyText(parts []part) string {
	var b strings.Builder
	for _, p := range parts {
		if p.Thought {
			continue
		}
		b.WriteString(p.Text)
	}
	return strings.TrimSpace(b.String())
}

func (a *TextAdapter) do(ctx context.Context, cfg aiprovider.Config, method, path string, in, out any) error {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return fmt.Errorf("encode gemini request: %w", err)
		}
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	endpoint := base + apiVersion + path
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build gemini request: %w", err)
	}
	req.Header.Set("x-goog-api-key", cfg.APIKey)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	// Debug level: bodies hold the customer's lyrics. The API key is masked.
	slog.DebugContext(ctx, "ai provider request", "provider", providerName, "method", method,
		"url", endpoint, "api_key", aiprovider.MaskKey(cfg.APIKey), "model", cfg.Model,
		"timeout", timeout.String(), "body", aiprovider.LogBody(body, logMaxString, logMaxTotal))
	started := time.Now()

	resp, err := a.http.Do(req)
	if err != nil {
		slog.WarnContext(ctx, "ai provider request failed", "provider", providerName, "url", endpoint,
			"api_key", aiprovider.MaskKey(cfg.APIKey), "duration_ms", time.Since(started).Milliseconds(), "error", err)
		kind := aiprovider.KindUnavailable
		if errors.Is(err, context.DeadlineExceeded) {
			kind = aiprovider.KindTimeout
		}
		return &aiprovider.Error{Kind: kind, Provider: providerName, Message: "request failed", Err: err}
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	slog.DebugContext(ctx, "ai provider response", "provider", providerName, "url", endpoint,
		"api_key", aiprovider.MaskKey(cfg.APIKey), "status", resp.StatusCode,
		"duration_ms", time.Since(started).Milliseconds(), "bytes", len(raw),
		"body", aiprovider.LogBody(raw, logMaxString, logMaxTotal))
	if err != nil {
		return &aiprovider.Error{Kind: aiprovider.KindUnavailable, Provider: providerName, HTTPStatus: resp.StatusCode, Message: "read response", Err: err}
	}
	if resp.StatusCode != http.StatusOK {
		return httpError(resp.StatusCode, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return &aiprovider.Error{Kind: aiprovider.KindInvalidOutput, Provider: providerName, HTTPStatus: resp.StatusCode, Message: "decode response", Err: err}
		}
	}
	return nil
}

// httpError maps a Google API error (HTTP status + canonical status string) to an *aiprovider.Error.
func httpError(status int, raw []byte) error {
	var e apiError
	_ = json.Unmarshal(raw, &e)
	msg := e.Error.Message
	if msg == "" {
		msg = snippet(raw)
	}
	if e.Error.Status != "" {
		msg = e.Error.Status + ": " + msg
	}
	return &aiprovider.Error{Kind: kindFromHTTP(status, e.Error.Status, e.Error.Message), Provider: providerName,
		HTTPStatus: status, Message: msg}
}

func kindFromHTTP(status int, code, msg string) aiprovider.ErrorKind {
	lower := strings.ToLower(msg)
	switch {
	case status == http.StatusTooManyRequests || code == "RESOURCE_EXHAUSTED":
		return aiprovider.KindRateLimited
	case status == http.StatusUnauthorized || status == http.StatusForbidden || code == "UNAUTHENTICATED" ||
		code == "PERMISSION_DENIED" || strings.Contains(lower, "api key not valid") || strings.Contains(lower, "api_key_invalid"):
		return aiprovider.KindAuth
	case code == "FAILED_PRECONDITION" && strings.Contains(lower, "billing"):
		return aiprovider.KindInsufficientBalance
	case status == http.StatusGatewayTimeout || code == "DEADLINE_EXCEEDED":
		return aiprovider.KindTimeout
	case status >= 500:
		return aiprovider.KindUnavailable
	default:
		return aiprovider.KindInvalidRequest
	}
}

func isSafetyFinish(reason string) bool {
	switch reason {
	case "SAFETY", "PROHIBITED_CONTENT", "BLOCKLIST", "RECITATION", "SPII":
		return true
	default:
		return false
	}
}

func modelOr(m string) string {
	if m = strings.TrimSpace(m); m != "" {
		return m
	}
	return DefaultModel
}

func intParam(params map[string]any, key string, fallback int) int {
	switch v := params[key].(type) {
	case float64:
		if v >= 1 {
			return int(v)
		}
	case int:
		if v >= 1 {
			return v
		}
	}
	return fallback
}

func floatParam(params map[string]any, key string) (float64, bool) {
	v, ok := params[key].(float64)
	return v, ok
}

func snippet(b []byte) string {
	const limit = 300
	s := strings.TrimSpace(string(b))
	if len(s) > limit {
		return s[:limit] + "…"
	}
	return s
}
