// Package gemini implements llm.Provider over the Gemini Interactions API.
package gemini

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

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

// fromInteraction translates an Interactions reply into a neutral response.
func fromInteraction(in *interactions.Interaction) (llm.Response, error) {
	if in == nil {
		return llm.Response{}, errors.New("gemini: empty response")
	}
	msg := llm.Message{Role: llm.RoleAssistant}
	for _, step := range in.Steps {
		part, ok, err := fromStep(step)
		if err != nil {
			return llm.Response{}, err
		}
		if ok {
			msg.Parts = append(msg.Parts, part)
		}
	}

	var stop llm.StopReason
	switch in.Status {
	case interactions.InteractionStatusCompleted, interactions.InteractionStatusRequiresAction:
		stop = llm.StopEnd
		if len(msg.ToolCalls()) > 0 {
			stop = llm.StopToolUse
		} else if in.Status == interactions.InteractionStatusRequiresAction {
			return llm.Response{}, errors.New("gemini: interaction requires_action without function calls")
		}
	case interactions.InteractionStatusIncomplete:
		stop = llm.StopMaxTokens
	default:
		return llm.Response{}, statusError(in)
	}

	return llm.Response{Message: msg, StopReason: stop, Usage: fromUsage(in.Usage)}, nil
}

// fromStep returns ok false for a step that adds no part.
func fromStep(step interactions.Step) (llm.Part, bool, error) {
	switch {
	case step.ModelOutputStep != nil:
		out := step.ModelOutputStep
		if out.Error != nil {
			return nil, false, fmt.Errorf("gemini: model output error: %d: %s", deref(out.Error.Code), deref(out.Error.Message))
		}
		var b strings.Builder
		for _, c := range out.Content {
			if c.TextContent != nil {
				b.WriteString(c.TextContent.Text)
			}
		}
		if b.Len() == 0 {
			return nil, false, nil
		}
		return llm.Text{Text: b.String()}, true, nil
	case step.FunctionCallStep != nil:
		call := step.FunctionCallStep
		args := call.Arguments
		if args == nil {
			args = map[string]any{}
		}
		data, err := json.Marshal(args)
		if err != nil {
			return nil, false, fmt.Errorf("gemini: function call %s arguments: %w", call.ID, err)
		}
		return llm.ToolCall{ID: call.ID, Name: call.Name, Args: data}, true, nil
	default:
		data, err := json.Marshal(step)
		if err != nil {
			return nil, false, fmt.Errorf("gemini: %s step: %w", step.Type, err)
		}
		return llm.Opaque{Provider: providerName, Data: data}, true, nil
	}
}

func statusError(in *interactions.Interaction) error {
	if len(in.Errors) == 0 {
		return fmt.Errorf("gemini: interaction %s", in.Status)
	}
	e := in.Errors[0]
	return fmt.Errorf("gemini: interaction %s: %s: %s", in.Status, deref(e.Code), deref(e.Message))
}

func fromUsage(u *interactions.Usage) llm.Usage {
	if u == nil {
		return llm.Usage{}
	}
	return llm.Usage{
		InputTokens:  deref(u.TotalInputTokens),
		OutputTokens: deref(u.TotalOutputTokens) + deref(u.TotalThoughtTokens),
	}
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
