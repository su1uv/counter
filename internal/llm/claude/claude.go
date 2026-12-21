package claude

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/su1uv/counter/internal/llm"
)

// DefaultModel is used when Config.Model is empty.
const DefaultModel = "claude-haiku-5-5"

const (
	// defaultBaseURL is set explicitly, so that the target never depends on SDK defaults.
	defaultBaseURL = "https://api.anthropic.com/"

	// maxTokens covers thinking plus the answer. The SDK refuses a non-streaming
	// call above about 21,000.
	maxTokens = 16000

	// generateTimeout limits all attempts and the waits between them. The SDK
	// waits for Retry-After with no cap, so without a limit a call could block
	// for a very long time.
	generateTimeout = 5 * time.Minute
)

type Config struct {
	APIKey  string // required
	Model   string // default DefaultModel; must support the effort setting
	BaseURL string // optional; tests point it at an httptest server
}

// Provider calls the Messages API, which keeps no state: every call sends the full history.
type Provider struct {
	client  anthropic.Client
	model   string
	timeout time.Duration // generateTimeout; tests shorten it
}

var _ llm.Provider = (*Provider)(nil)

func New(cfg Config) (*Provider, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("claude: api key is required")
	}
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	model := cfg.Model
	if model == "" {
		model = DefaultModel
	}
	// The first two options stop ANTHROPIC_* variables and profile files from changing the client.
	client := anthropic.NewClient(
		option.WithoutEnvironmentDefaults(),
		option.WithoutOpenTelemetry(),
		option.WithBaseURL(baseURL),
		option.WithAPIKey(cfg.APIKey),
	)
	return &Provider{client: client, model: model, timeout: generateTimeout}, nil
}

func (p *Provider) Generate(ctx context.Context, req llm.Request) (llm.Response, error) {
	if len(req.Messages) == 0 {
		return llm.Response{}, errors.New("claude: request has no messages")
	}
	messages, err := toMessages(req.Messages)
	if err != nil {
		return llm.Response{}, err
	}
	tools, err := toTools(req.Tools)
	if err != nil {
		return llm.Response{}, err
	}
	params := anthropic.MessageNewParams{
		Model:     p.model,
		MaxTokens: maxTokens,
		Messages:  messages,
		Tools:     tools,
		// Set explicitly, because the default effort differs between models.
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffortMedium},
		// Each call in a tool loop repeats everything sent before; caching makes that cheap.
		CacheControl: anthropic.NewCacheControlEphemeralParam(),
	}
	if req.System != "" {
		params.System = []anthropic.TextBlockParam{{Text: req.System}}
	}

	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	// If ctx ends while the SDK waits to retry, the SDK returns only the context
	// error. Keep the status of the last attempt, to show why it was waiting.
	var lastStatus int // 0 if the last attempt got no response
	keepStatus := func(r *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		lastStatus = 0
		res, err := next(r)
		if res != nil {
			lastStatus = res.StatusCode
		}
		return res, err
	}
	msg, err := p.client.Messages.New(ctx, params, option.WithMiddleware(keepStatus))
	if err != nil {
		if ctx.Err() != nil && lastStatus != 0 {
			return llm.Response{}, fmt.Errorf("claude: create message (last status %d): %w", lastStatus, err)
		}
		return llm.Response{}, fmt.Errorf("claude: create message: %w", err)
	}
	return fromMessage(msg)
}
