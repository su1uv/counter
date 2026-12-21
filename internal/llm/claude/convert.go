// Package claude implements llm.Provider over the Claude Messages API.
//
// The caller rules of llm.Provider matter here for two reasons. Claude ties each
// thinking block to the system prompt, tools and messages before it; if any of
// them changes, the next call can fail, or Claude reasons from outdated thinking.
// And a cut-off reply can end with a thinking block, which Claude accepts back
// only when a user message follows it.
//
// A cut-off reply never holds tool calls: they may be incomplete, so this
// package drops them.
//
// If a reply that ends with end_turn or stop_sequence holds a tool call, the
// stop reason is llm.StopEnd and the call stays in the message. Anthropic does
// not document such a reply. The Gemini adapter returns llm.StopToolUse instead.
package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"

	"github.com/su1uv/counter/internal/llm"
)

// providerName tags the Opaque parts this package writes.
const providerName = "claude"

// toMessages translates the conversation history into Claude messages.
func toMessages(msgs []llm.Message) ([]anthropic.MessageParam, error) {
	out := make([]anthropic.MessageParam, 0, len(msgs))
	for i, m := range msgs {
		var (
			blocks     []anthropic.ContentBlockParamUnion
			newMessage func(...anthropic.ContentBlockParamUnion) anthropic.MessageParam
			err        error
		)
		switch m.Role {
		case llm.RoleUser:
			blocks, err = userBlocks(m.Parts)
			newMessage = anthropic.NewUserMessage
		case llm.RoleAssistant:
			blocks, err = assistantBlocks(m.Parts)
			newMessage = anthropic.NewAssistantMessage
		default:
			err = fmt.Errorf("unknown role %q", m.Role)
		}
		if err != nil {
			return nil, fmt.Errorf("claude: message %d: %w", i, err)
		}
		if len(blocks) > 0 { // the API rejects a message without content
			out = append(out, newMessage(blocks...))
		}
	}
	return out, nil
}

// userBlocks puts tool results before text, because the API requires it.
func userBlocks(parts []llm.Part) ([]anthropic.ContentBlockParamUnion, error) {
	var results, texts []anthropic.ContentBlockParamUnion
	for _, part := range parts {
		switch p := part.(type) {
		case llm.Text:
			if !isBlank(p.Text) {
				texts = append(texts, anthropic.NewTextBlock(p.Text))
			}
		case llm.ToolResult:
			results = append(results, toolResultBlock(p))
		default:
			return nil, fmt.Errorf("%s in user message", partName(part))
		}
	}
	return append(results, texts...), nil
}

func assistantBlocks(parts []llm.Part) ([]anthropic.ContentBlockParamUnion, error) {
	var blocks []anthropic.ContentBlockParamUnion
	for _, part := range parts {
		switch p := part.(type) {
		case llm.Text:
			if !isBlank(p.Text) {
				blocks = append(blocks, anthropic.NewTextBlock(p.Text))
			}
		case llm.ToolCall:
			args := argsOrEmpty(p.Args)
			if !json.Valid(args) {
				return nil, fmt.Errorf("tool call %s: arguments are not valid JSON", p.ID)
			}
			blocks = append(blocks, anthropic.NewToolUseBlock(p.ID, args, p.Name))
		case llm.Opaque:
			if p.Provider != providerName {
				continue
			}
			if !json.Valid(p.Data) {
				return nil, errors.New("opaque part is not valid JSON")
			}
			blocks = append(blocks, param.Override[anthropic.ContentBlockParamUnion](p.Data))
		default:
			return nil, fmt.Errorf("%s in assistant message", partName(part))
		}
	}
	return blocks, nil
}

func toolResultBlock(r llm.ToolResult) anthropic.ContentBlockParamUnion {
	block := anthropic.ToolResultBlockParam{ToolUseID: r.CallID}
	if !isBlank(r.Content) {
		block.Content = []anthropic.ToolResultBlockParamContentUnion{
			{OfText: &anthropic.TextBlockParam{Text: r.Content}},
		}
	}
	if r.IsError {
		block.IsError = anthropic.Bool(true)
	}
	return anthropic.ContentBlockParamUnion{OfToolResult: &block}
}

// argsOrEmpty returns an empty object for missing arguments, because the API requires an object.
func argsOrEmpty(args json.RawMessage) json.RawMessage {
	if len(args) == 0 || bytes.Equal(args, []byte("null")) {
		return json.RawMessage(`{}`)
	}
	return args
}

// isBlank reports whether the API would reject text as an empty text block.
func isBlank(text string) bool {
	return strings.TrimSpace(text) == ""
}

func partName(part llm.Part) string {
	switch part.(type) {
	case llm.ToolCall:
		return "tool call"
	case llm.ToolResult:
		return "tool result"
	case llm.Opaque:
		return "opaque part"
	default:
		return fmt.Sprintf("part %T", part) // a nil part prints as <nil>
	}
}

// toTools declares the tools, sending each JSON Schema unchanged.
func toTools(tools []llm.Tool) ([]anthropic.ToolUnionParam, error) {
	var out []anthropic.ToolUnionParam
	for _, t := range tools {
		schema := t.Parameters
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`) // the API requires a schema
		}
		if !json.Valid(schema) {
			return nil, fmt.Errorf("claude: tool %s: parameters are not valid JSON", t.Name)
		}
		tool := anthropic.ToolParam{
			Name:        t.Name,
			InputSchema: param.Override[anthropic.ToolInputSchemaParam](schema),
		}
		if t.Description != "" {
			tool.Description = anthropic.String(t.Description)
		}
		out = append(out, anthropic.ToolUnionParam{OfTool: &tool})
	}
	return out, nil
}

// fromMessage translates a Claude reply into a neutral response.
func fromMessage(m *anthropic.Message) (llm.Response, error) {
	if m == nil {
		return llm.Response{}, errors.New("claude: empty response")
	}
	stop, err := stopReason(m)
	if err != nil {
		return llm.Response{}, err
	}
	msg := llm.Message{Role: llm.RoleAssistant}
	for _, block := range m.Content {
		switch block.Type {
		case "text":
			if block.Text != "" {
				msg.Parts = append(msg.Parts, llm.Text{Text: block.Text})
			}
		case "tool_use":
			// In a cut-off reply the call may be incomplete, and the API rejects
			// a history that holds a call without a result.
			if stop != llm.StopMaxTokens {
				msg.Parts = append(msg.Parts, llm.ToolCall{ID: block.ID, Name: block.Name, Args: argsOrEmpty(block.Input)})
			}
		default:
			msg.Parts = append(msg.Parts, llm.Opaque{Provider: providerName, Data: json.RawMessage(block.RawJSON())})
		}
	}
	if stop == llm.StopToolUse && len(msg.ToolCalls()) == 0 {
		return llm.Response{}, errors.New("claude: stop reason tool_use without tool calls")
	}
	return llm.Response{Message: msg, StopReason: stop, Usage: fromUsage(m.Usage)}, nil
}

func stopReason(m *anthropic.Message) (llm.StopReason, error) {
	switch m.StopReason {
	case anthropic.StopReasonEndTurn, anthropic.StopReasonStopSequence:
		return llm.StopEnd, nil
	case anthropic.StopReasonToolUse:
		return llm.StopToolUse, nil
	case anthropic.StopReasonMaxTokens, anthropic.StopReasonModelContextWindowExceeded:
		return llm.StopMaxTokens, nil
	case anthropic.StopReasonRefusal:
		return "", fmt.Errorf("claude: refused: category %q, explanation %q", m.StopDetails.Category, m.StopDetails.Explanation)
	default:
		return "", fmt.Errorf("claude: unexpected stop reason %q", m.StopReason)
	}
}

// fromUsage adds up the whole prompt, because Claude's input_tokens leaves out cached tokens.
func fromUsage(u anthropic.Usage) llm.Usage {
	return llm.Usage{
		InputTokens:  int(u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens),
		OutputTokens: int(u.OutputTokens),
	}
}
