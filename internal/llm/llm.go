// Package llm defines a provider-neutral interface to chat models that call tools.
package llm

import (
	"context"
	"encoding/json"
	"strings"
)

// Provider sends one turn of a conversation to a model and returns its reply.
// It is stateless: every call carries the full history.
//
// Callers must follow these rules, whichever provider they use:
//   - Within one conversation, keep Request.System and Request.Tools fixed and
//     only append to Request.Messages. A provider may tie Opaque parts to
//     everything that was sent before them. Values that change, such as today's
//     date, belong in a user message, not in the system prompt.
//   - After StopMaxTokens, append a user message before calling Generate again.
type Provider interface {
	Generate(ctx context.Context, req Request) (Response, error)
}

type Request struct {
	System   string    // system instruction; empty means none
	Messages []Message // full history, oldest first; must not be empty
	Tools    []Tool    // tools the model may call; empty means none
}

// Tool declares a function the model may call.
type Tool struct {
	Name        string
	Description string
	Parameters  json.RawMessage // JSON Schema of the arguments object; nil means no arguments
}

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message is one turn. User messages hold Text and ToolResult parts.
// Assistant messages hold Text, ToolCall and Opaque parts, in the order the model produced them.
type Message struct {
	Role  Role
	Parts []Part
}

// Part is one of Text, ToolCall, ToolResult or Opaque.
type Part interface{ isPart() }

type Text struct{ Text string }

// ToolCall is a request from the model to run a tool.
type ToolCall struct {
	ID   string
	Name string
	Args json.RawMessage // JSON object
}

// ToolResult answers the ToolCall with the same ID. Put all results for one
// assistant turn in a single user message.
type ToolResult struct {
	CallID  string
	Name    string
	Content string // usually JSON text
	IsError bool
}

// Opaque is provider state that must be sent back unchanged, such as Gemini
// thought signatures or Claude thinking blocks. A provider skips Opaque parts
// written by another provider.
type Opaque struct {
	Provider string
	Data     json.RawMessage
}

func (Text) isPart()       {}
func (ToolCall) isPart()   {}
func (ToolResult) isPart() {}
func (Opaque) isPart()     {}

type StopReason string

const (
	StopEnd       StopReason = "end"        // the model finished its answer
	StopToolUse   StopReason = "tool_use"   // the reply holds tool calls to run
	StopMaxTokens StopReason = "max_tokens" // the reply was cut off
)

type Usage struct {
	InputTokens  int
	OutputTokens int // includes thinking tokens
}

type Response struct {
	Message    Message // assistant reply; append it to the history unchanged
	StopReason StopReason
	Usage      Usage
}

// Text joins the message's Text parts.
func (m Message) Text() string {
	var b strings.Builder
	for _, p := range m.Parts {
		if t, ok := p.(Text); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

// ToolCalls returns the message's ToolCall parts in order.
func (m Message) ToolCalls() []ToolCall {
	var calls []ToolCall
	for _, p := range m.Parts {
		if c, ok := p.(ToolCall); ok {
			calls = append(calls, c)
		}
	}
	return calls
}
