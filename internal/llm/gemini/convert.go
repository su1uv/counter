// Package gemini implements llm.Provider over the Gemini Interactions API.
package gemini

import (
	"encoding/json"
	"fmt"

	"google.golang.org/genai"
	"google.golang.org/genai/interactions/models/interactions"

	"github.com/su1uv/counter/internal/llm"
)

// providerName tags the Opaque parts this package writes.
const providerName = "gemini"

// toSteps translates the conversation history into Interactions input steps.
func toSteps(msgs []llm.Message) ([]interactions.Step, error) {
	steps := make([]interactions.Step, 0, len(msgs))
	for i, m := range msgs {
		for _, part := range m.Parts {
			var (
				step interactions.Step
				ok   bool
				err  error
			)
			switch m.Role {
			case llm.RoleUser:
				step, err = userStep(part)
				ok = true
			case llm.RoleAssistant:
				step, ok, err = assistantStep(part)
			default:
				err = fmt.Errorf("unknown role %q", m.Role)
			}
			if err != nil {
				return nil, fmt.Errorf("gemini: message %d: %w", i, err)
			}
			if ok {
				steps = append(steps, step)
			}
		}
	}
	return steps, nil
}

func userStep(part llm.Part) (interactions.Step, error) {
	switch p := part.(type) {
	case llm.Text:
		return interactions.NewStep(interactions.UserInputStep{Content: textContent(p.Text)}), nil
	case llm.ToolResult:
		res := interactions.FunctionResultStep{
			CallID: p.CallID,
			Name:   genai.Ptr(p.Name),
			Result: interactions.NewFunctionResultStepResultUnion(p.Content),
		}
		if p.IsError {
			res.IsError = genai.Ptr(true)
		}
		return interactions.NewStep(res), nil
	default:
		return interactions.Step{}, fmt.Errorf("%s in user message", partName(part))
	}
}

// assistantStep returns ok false for a part that is skipped.
func assistantStep(part llm.Part) (interactions.Step, bool, error) {
	switch p := part.(type) {
	case llm.Text:
		return interactions.NewStep(interactions.ModelOutputStep{Content: textContent(p.Text)}), true, nil
	case llm.ToolCall:
		args := map[string]any{}
		if len(p.Args) > 0 {
			if err := json.Unmarshal(p.Args, &args); err != nil {
				return interactions.Step{}, false, fmt.Errorf("tool call %s arguments: %w", p.ID, err)
			}
		}
		return interactions.NewStep(interactions.FunctionCallStep{ID: p.ID, Name: p.Name, Arguments: args}), true, nil
	case llm.Opaque:
		if p.Provider != providerName {
			return interactions.Step{}, false, nil
		}
		var step interactions.Step
		if err := json.Unmarshal(p.Data, &step); err != nil {
			return interactions.Step{}, false, fmt.Errorf("opaque step: %w", err)
		}
		return step, true, nil
	default:
		return interactions.Step{}, false, fmt.Errorf("%s in assistant message", partName(part))
	}
}

func textContent(text string) []interactions.Content {
	return []interactions.Content{interactions.NewContent(interactions.TextContent{Text: text})}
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

// toTools declares the tools as Interactions functions.
func toTools(tools []llm.Tool) []interactions.Tool {
	var out []interactions.Tool
	for _, t := range tools {
		fn := interactions.Function{Name: genai.Ptr(t.Name), Description: genai.Ptr(t.Description)}
		if len(t.Parameters) > 0 {
			fn.Parameters = t.Parameters
		}
		out = append(out, interactions.NewTool(fn))
	}
	return out
}
