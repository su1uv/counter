package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"google.golang.org/genai/interactions/models/apierrors"

	"github.com/su1uv/counter/internal/llm"
)

// request is what the test server saw in one request.
type request struct {
	method string
	path   string
	apiKey string
	body   map[string]any
}

// capturedRequest counts requests and keeps the last one.
type capturedRequest struct {
	mu   sync.Mutex
	hits int
	last request
}

func (c *capturedRequest) Hits() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits
}

func (c *capturedRequest) Last() request {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// newTestServer answers every request with status and body. It never blocks.
func newTestServer(t *testing.T, status int, body string) (*httptest.Server, *capturedRequest) {
	t.Helper()
	got := &capturedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(raw, &decoded)
		got.mu.Lock()
		got.hits++
		got.last = request{method: r.Method, path: r.URL.Path, apiKey: r.Header.Get("x-goog-api-key"), body: decoded}
		got.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func newTestProvider(t *testing.T, srv *httptest.Server, model string) *Provider {
	t.Helper()
	p, err := New(context.Background(), Config{APIKey: "test-key", Model: model, BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p
}

var question = llm.Request{Messages: []llm.Message{user(llm.Text{Text: "¿Cuál es el margen de Centro?"})}}

const toolCallReply = `{"id":"i1","status":"requires_action","steps":[
	{"type":"thought","signature":"c2ln"},
	{"type":"function_call","id":"c1","name":"branch_margin","arguments":{"branch":"Centro"}}],
	"usage":{"total_input_tokens":20,"total_output_tokens":4,"total_thought_tokens":6}}`

func TestNewErrors(t *testing.T) {
	if _, err := New(context.Background(), Config{}); err == nil {
		t.Fatal("want error for empty api key")
	}
}

// TestNewIgnoresBaseURLEnv checks that GOOGLE_GEMINI_BASE_URL cannot redirect
// a provider configured without a base URL.
func TestNewIgnoresBaseURLEnv(t *testing.T) {
	t.Setenv("GOOGLE_GEMINI_BASE_URL", "http://example.invalid/")
	p, err := New(context.Background(), Config{APIKey: "test-key"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got := p.client.ClientConfig().HTTPOptions.BaseURL; got != defaultBaseURL {
		t.Fatalf("base url = %q, want %q", got, defaultBaseURL)
	}
	if p.model != DefaultModel {
		t.Fatalf("model = %q, want %q", p.model, DefaultModel)
	}
}

func TestGenerate(t *testing.T) {
	srv, captured := newTestServer(t, http.StatusOK, toolCallReply)
	p := newTestProvider(t, srv, "")

	req := question
	req.System = "Responde en español."
	req.Tools = []llm.Tool{{Name: "branch_margin", Description: "Margin of a branch.", Parameters: json.RawMessage(`{"type":"object"}`)}}
	res, err := p.Generate(context.Background(), req)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	got := captured.Last()
	if got.method != http.MethodPost || got.path != "/v1/interactions" || got.apiKey != "test-key" {
		t.Fatalf("request = %s %s key %q", got.method, got.path, got.apiKey)
	}
	if got.body["model"] != DefaultModel || got.body["store"] != false || got.body["system_instruction"] != "Responde en español." {
		t.Fatalf("body = %v", got.body)
	}
	tools, _ := got.body["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "branch_margin" {
		t.Fatalf("tools = %v", got.body["tools"])
	}
	assertJSON(t, got.body["input"], `[{"type":"user_input","content":[{"type":"text","text":"¿Cuál es el margen de Centro?"}]}]`)

	want := llm.Response{
		Message: assistant(
			llm.Opaque{Provider: "gemini", Data: json.RawMessage(`{"type":"thought","signature":"c2ln"}`)},
			llm.ToolCall{ID: "c1", Name: "branch_margin", Args: json.RawMessage(`{"branch":"Centro"}`)}),
		StopReason: llm.StopToolUse,
		Usage:      llm.Usage{InputTokens: 20, OutputTokens: 10},
	}
	assertResponse(t, res, want)
}

func TestGenerateOmitsEmptySystem(t *testing.T) {
	srv, captured := newTestServer(t, http.StatusOK, toolCallReply)
	p := newTestProvider(t, srv, "gemini-4-neon")

	if _, err := p.Generate(context.Background(), question); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	got := captured.Last()
	if _, ok := got.body["system_instruction"]; ok {
		t.Fatalf("body has system_instruction: %v", got.body)
	}
	if got.body["model"] != "gemini-4-neon" {
		t.Fatalf("model = %v", got.body["model"])
	}
}

func TestGenerateErrors(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		body     string
		req      llm.Request
		wantHits int
		check    func(t *testing.T, err error)
	}{
		{name: "no messages", req: llm.Request{}},
		{
			name: "invalid request",
			req:  llm.Request{Messages: []llm.Message{user(llm.ToolCall{ID: "a"})}},
		},
		{
			name:     "client error",
			status:   http.StatusBadRequest,
			body:     `{"error":{"code":"invalid_argument","message":"bad"}}`,
			req:      question,
			wantHits: 1,
			check: func(t *testing.T, err error) {
				var apiErr *apierrors.CreateInteractionClientError
				if !errors.As(err, &apiErr) {
					t.Fatalf("err = %T %v, want *apierrors.CreateInteractionClientError", err, err)
				}
				if !strings.Contains(err.Error(), "gemini:") || !strings.Contains(err.Error(), "bad") {
					t.Fatalf("err = %v", err)
				}
			},
		},
		{
			name:     "failed interaction",
			status:   http.StatusOK,
			body:     `{"id":"i1","status":"failed","errors":[{"code":"internal","message":"boom"}]}`,
			req:      question,
			wantHits: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, got := newTestServer(t, tt.status, tt.body)
			p := newTestProvider(t, srv, "")
			_, err := p.Generate(context.Background(), tt.req)
			if err == nil {
				t.Fatal("want error")
			}
			if !strings.HasPrefix(err.Error(), "gemini: ") {
				t.Fatalf("err = %v, want gemini: prefix", err)
			}
			if got.Hits() != tt.wantHits {
				t.Fatalf("hits = %d, want %d", got.Hits(), tt.wantHits)
			}
			if tt.check != nil {
				tt.check(t, err)
			}
		})
	}
}

func TestGenerateCancelled(t *testing.T) {
	srv, got := newTestServer(t, http.StatusOK, toolCallReply)
	p := newTestProvider(t, srv, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := p.Generate(ctx, question)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got.Hits() != 0 {
		t.Fatalf("hits = %d, want 0", got.Hits())
	}
}
