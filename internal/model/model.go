// Package model defines the provider-neutral conversation types and the
// Provider interface. The engine speaks only these types; providers translate
// them to a model API (Claude) or answer from rules (the scripted demo model).
package model

import (
	"context"
	"encoding/json"
)

// Role is a message author.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Block types.
const (
	BlockText       = "text"
	BlockToolUse    = "tool_use"
	BlockToolResult = "tool_result"
)

// Block is one content block.
type Block struct {
	Type string `json:"type"`

	// text
	Text string `json:"text,omitempty"`
	// Kind labels engine-added text so it can be told apart from what the
	// customer typed: "customer", "staff_notes" or "system_note".
	Kind string `json:"kind,omitempty"`

	// tool_use
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`

	// tool_result
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
}

// Message is one turn in the history.
type Message struct {
	Role   Role    `json:"role"`
	Blocks []Block `json:"blocks"`
	// Native is the provider's own encoding of an assistant message (for
	// Claude, the response content array). Providers replay it unchanged so
	// blocks they need back verbatim, such as thinking, survive the round trip.
	Native json.RawMessage `json:"native,omitempty"`
	// Provider names who wrote Native.
	Provider string `json:"provider,omitempty"`
}

// ToolSpec is a tool as offered to the model.
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// Request is one model call.
type Request struct {
	SystemStable   string
	SystemVolatile string
	Messages       []Message
	Tools          []ToolSpec
	// Specialist is informational: real models learn it from the prompt; the
	// scripted model uses it directly.
	Specialist string
}

// Usage is token accounting for one call.
type Usage struct {
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int64 `json:"cache_write_tokens,omitempty"`
}

// Response is the model's answer.
type Response struct {
	Message    Message
	StopReason string // "end_turn", "tool_use", "max_tokens", "refusal", ...
	Model      string
	Usage      Usage
}

// Provider answers model calls.
type Provider interface {
	Name() string
	Complete(ctx context.Context, req Request) (Response, error)
}

// Text returns the concatenated text blocks of a message.
func (m Message) Text() string {
	var s string
	for _, b := range m.Blocks {
		if b.Type == BlockText {
			if s != "" {
				s += "\n\n"
			}
			s += b.Text
		}
	}
	return s
}

// ToolUses returns the tool_use blocks of a message.
func (m Message) ToolUses() []Block {
	var out []Block
	for _, b := range m.Blocks {
		if b.Type == BlockToolUse {
			out = append(out, b)
		}
	}
	return out
}
