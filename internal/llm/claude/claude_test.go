package claude

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/su1uv/counter/internal/llm"
)

const testKey = "test-key"

// request is what the test server saw in one request.
type request struct {
	method string
	path   string
	auth   string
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
		got.last = request{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization"), body: decoded}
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
	p, err := New(Config{APIKey: testKey, Model: model, BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p
}

var question = llm.Request{Messages: []llm.Message{user(llm.Text{Text: "¿Cuál es el margen de Centro?"})}}

const toolCallReply = `{"id":"m1","type":"message","role":"assistant","stop_reason":"tool_use","content":[
	{"type":"thinking","thinking":"","signature":"c2ln"},
	{"type":"tool_use","id":"c1","name":"branch_margin","input":{"branch":"Centro"}}],
	"usage":{"input_tokens":20,"output_tokens":10}}`

func TestNewErrors(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("want error for empty api key")
	}
}

// TestNewIgnoresEnv checks that no ANTHROPIC_* variable changes where requests
// go or what they carry. A middleware stops the request before the network.
func TestNewIgnoresEnv(t *testing.T) {
	for k, v := range map[string]string{
		"ANTHROPIC_API_KEY":            "env-key",
		"ANTHROPIC_AUTH_TOKEN":         "env-token",
		"ANTHROPIC_BASE_URL":           "http://example.invalid/",
		"ANTHROPIC_CUSTOM_HEADERS":     "X-Leak: 1",
		"ANTHROPIC_PROFILE":            "env-profile",
		"ANTHROPIC_CONFIG_DIR":         t.TempDir(),
		"ANTHROPIC_FEDERATION_RULE_ID": "env-rule",
		"ANTHROPIC_ORGANIZATION_ID":    "env-org",
		"ANTHROPIC_IDENTITY_TOKEN":     "env-identity",
	} {
		t.Setenv(k, v)
	}
	p, err := New(Config{APIKey: testKey})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	var got *http.Request
	errStop := errors.New("stop")
	err = p.client.Get(context.Background(), "v1/models", nil, nil, option.WithMaxRetries(0),
		option.WithMiddleware(func(r *http.Request, _ option.MiddlewareNext) (*http.Response, error) {
			got = r
			return nil, errStop
		}))
	if !errors.Is(err, errStop) || got == nil {
		t.Fatalf("err = %v, want the middleware to stop the request", err)
	}
	if want := defaultBaseURL + "v1/models"; got.URL.String() != want {
		t.Fatalf("url = %s, want %s", got.URL, want)
	}
	if got.Header.Get("Authorization") != "Bearer "+testKey || got.Header.Get("X-Api-Key") != "" {
		t.Fatalf("credentials do not come from Config: %v", got.Header)
	}
	if got.Header.Get("X-Leak") != "" {
		t.Fatal("ANTHROPIC_CUSTOM_HEADERS was applied")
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
	if got.method != http.MethodPost || got.path != "/v1/messages" || got.auth != "Bearer "+testKey {
		t.Fatalf("request = %s %s auth %q", got.method, got.path, got.auth)
	}
	assertJSON(t, got.body, `{
		"model":"claude-haiku-5-5",
		"max_tokens":16000,
		"output_config":{"effort":"medium"},
		"cache_control":{"type":"ephemeral"},
		"system":[{"type":"text","text":"Responde en español."}],
		"tools":[{"name":"branch_margin","description":"Margin of a branch.","input_schema":{"type":"object"}}],
		"messages":[{"role":"user","content":[{"type":"text","text":"¿Cuál es el margen de Centro?"}]}]
	}`)

	want := llm.Response{
		Message: assistant(
			opaque(`{"type":"thinking","thinking":"","signature":"c2ln"}`),
			llm.ToolCall{ID: "c1", Name: "branch_margin", Args: json.RawMessage(`{"branch":"Centro"}`)}),
		StopReason: llm.StopToolUse,
		Usage:      llm.Usage{InputTokens: 20, OutputTokens: 10},
	}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("got %+v, want %+v", res, want)
	}
}

func TestGenerateOmitsEmptySystem(t *testing.T) {
	srv, captured := newTestServer(t, http.StatusOK, toolCallReply)
	p := newTestProvider(t, srv, "claude-opus-5-5")

	if _, err := p.Generate(context.Background(), question); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	got := captured.Last()
	if _, ok := got.body["system"]; ok {
		t.Fatalf("body has system: %v", got.body)
	}
	if got.body["model"] != "claude-opus-5-5" {
		t.Fatalf("model = %v", got.body["model"])
	}
}

func TestGenerateErrors(t *testing.T) {
	invalidTool := question
	invalidTool.Tools = []llm.Tool{{Name: "f", Parameters: json.RawMessage(`{`)}}
	tests := []struct {
		name       string
		status     int
		body       string
		req        llm.Request
		wantHits   int
		wantStatus int // status code of the *anthropic.Error; 0 means another error
	}{
		{name: "no messages", req: llm.Request{}},
		{name: "invalid message", req: llm.Request{Messages: []llm.Message{user(llm.ToolCall{ID: "a"})}}},
		{name: "invalid tool schema", req: invalidTool},
		{
			name:       "client error",
			status:     http.StatusBadRequest,
			body:       `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`,
			req:        question,
			wantHits:   1,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:     "refusal",
			status:   http.StatusOK,
			body:     `{"stop_reason":"refusal","content":[],"stop_details":{"type":"refusal","category":"cyber"}}`,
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
			if !strings.HasPrefix(err.Error(), "claude: ") {
				t.Fatalf("err = %v, want claude: prefix", err)
			}
			if strings.Contains(err.Error(), "last status") {
				t.Fatalf("err = %v, want no last status: the call did not time out", err)
			}
			if got.Hits() != tt.wantHits {
				t.Fatalf("hits = %d, want %d", got.Hits(), tt.wantHits)
			}
			gotStatus := 0
			var apiErr *anthropic.Error
			if errors.As(err, &apiErr) {
				gotStatus = apiErr.StatusCode
			}
			if gotStatus != tt.wantStatus {
				t.Fatalf("status = %d, want %d (err = %v)", gotStatus, tt.wantStatus, err)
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

// TestGenerateTimeout checks that the limit also covers the SDK's wait between
// retries, and that the error then names the status that caused the wait. The
// server answers the first request with a 429 and never answers the second.
func TestGenerateTimeout(t *testing.T) {
	tests := []struct {
		name       string
		retryAfter string
		cancel     bool // the caller cancels before the limit
		wantHits   int32
		wantIs     error
		wantErr    string
	}{
		{
			name:       "limit ends the wait",
			retryAfter: "60",
			wantHits:   1,
			wantIs:     context.DeadlineExceeded,
			wantErr:    "claude: create message (last status 429): context deadline exceeded",
		},
		{
			name:       "caller cancels the wait",
			retryAfter: "60",
			cancel:     true,
			wantHits:   1,
			wantIs:     context.Canceled,
			wantErr:    "claude: create message (last status 429): context canceled",
		},
		{
			name:       "retry gets no response",
			retryAfter: "0",
			wantHits:   2,
			wantIs:     context.DeadlineExceeded,
			wantErr:    "claude: create message: context deadline exceeded",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body) // the server notices a closed connection only after this
				if hits.Add(1) > 1 {
					<-r.Context().Done()
					return
				}
				w.Header().Set("Retry-After", tt.retryAfter)
				w.WriteHeader(http.StatusTooManyRequests)
			}))
			t.Cleanup(srv.Close)
			p := newTestProvider(t, srv, "")
			p.timeout = 100 * time.Millisecond
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancel {
				time.AfterFunc(p.timeout/2, cancel)
			}

			_, err := p.Generate(ctx, question)
			if !errors.Is(err, tt.wantIs) || err.Error() != tt.wantErr {
				t.Fatalf("err = %v, want %s", err, tt.wantErr)
			}
			if hits.Load() != tt.wantHits {
				t.Fatalf("hits = %d, want %d", hits.Load(), tt.wantHits)
			}
		})
	}
}
