package gemini

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/genai"
	"google.golang.org/genai/interactions/models/interactions"
	"google.golang.org/genai/interactions/models/operations"

	"github.com/su1uv/counter/internal/llm"
)

// DefaultModel is used when Config.Model is empty.
const DefaultModel = "gemini-4-hydrogen"

// defaultBaseURL is set explicitly, so that GOOGLE_GEMINI_BASE_URL cannot change it.
const defaultBaseURL = "https://generativelanguage.googleapis.com/"

type Config struct {
	APIKey  string // required
	Model   string // default DefaultModel
	BaseURL string // optional; tests point it at an httptest server
}

// Provider calls the Interactions API without server-side state: every call
// sends the full history with store=false.
type Provider struct {
	client *genai.Client
	model  string
}

var _ llm.Provider = (*Provider)(nil)

func New(ctx context.Context, cfg Config) (*Provider, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("gemini: api key is required")
	}
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	// Every field is set so that no GOOGLE_* or GEMINI_* variable changes the client.
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:      cfg.APIKey,
		Backend:     genai.BackendGeminiAPI,
		HTTPOptions: genai.HTTPOptions{BaseURL: baseURL, APIVersion: "v1"},
	})
	if err != nil { // genai v1.82.0 never fails with this config; kept for later versions
		return nil, fmt.Errorf("gemini: new client: %w", err)
	}
	model := cfg.Model
	if model == "" {
		model = DefaultModel
	}
	return &Provider{client: client, model: model}, nil
}

func (p *Provider) Generate(ctx context.Context, req llm.Request) (llm.Response, error) {
	if len(req.Messages) == 0 {
		return llm.Response{}, errors.New("gemini: request has no messages")
	}
	steps, err := toSteps(req.Messages)
	if err != nil {
		return llm.Response{}, err
	}
	body := interactions.CreateModelInteraction{
		Model: interactions.Model(p.model),
		Input: genai.Ptr(interactions.NewInteractionsInput(steps)),
		Tools: toTools(req.Tools),
		Store: genai.Ptr(false),
	}
	if req.System != "" {
		body.SystemInstruction = genai.Ptr(req.System)
	}
	res, err := p.client.Interactions.Create(ctx, operations.CreateInteractionRequest{
		Body: operations.NewCreateInteractionRequestBody(body),
	})
	if err != nil {
		return llm.Response{}, fmt.Errorf("gemini: create interaction: %w", err)
	}
	return fromInteraction(res.GetInteraction())
}
