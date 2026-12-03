// Package claude is the Claude provider, built on the official Anthropic Go SDK.
// It is not compiled into the WebAssembly build: the browser demo never holds a key.
package claude

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/palsrealm/acme-support-agent/internal/model"
)

// DefaultModel is the Claude model used unless configured otherwise.
const DefaultModel = "claude-opus-5-5"

// Provider calls the Claude Messages API.
type Provider struct {
	client anthropic.Client
	model  string
	effort anthropic.BetaOutputConfigEffort
}

// New returns a Provider. The SDK resolves credentials itself
// (ANTHROPIC_API_KEY, or a profile from `ant auth login`).
func New(modelID, effort string, opts ...option.RequestOption) *Provider {
	if modelID == "" {
		modelID = DefaultModel
	}
	if effort == "" {
		effort = "medium"
	}
	return &Provider{client: anthropic.NewClient(opts...), model: modelID, effort: anthropic.BetaOutputConfigEffort(effort)}
}

// Name implements model.Provider.
func (p *Provider) Name() string { return "claude:" + p.model }

// Complete implements model.Provider.
func (p *Provider) Complete(ctx context.Context, req model.Request) (model.Response, error) {
	msgs, err := encodeMessages(req.Messages)
	if err != nil {
		return model.Response{}, err
	}
	tools := make([]anthropic.BetaToolUnionParam, 0, len(req.Tools))
	for _, t := range req.Tools {
		var schema struct {
			Properties map[string]any `json:"properties"`
			Required   []string       `json:"required"`
		}
		if err := json.Unmarshal(t.InputSchema, &schema); err != nil {
			return model.Response{}, fmt.Errorf("tool %s schema: %w", t.Name, err)
		}
		tool := anthropic.BetaToolParam{
			Name:        t.Name,
			Description: anthropic.String(t.Description),
			InputSchema: anthropic.BetaToolInputSchemaParam{
				Properties:  schema.Properties,
				Required:    schema.Required,
				ExtraFields: map[string]any{"additionalProperties": false},
			},
		}
		tools = append(tools, anthropic.BetaToolUnionParam{OfTool: &tool})
	}

	params := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(p.model),
		MaxTokens: 16000,
		// Stable layers first with a cache breakpoint; per-turn context after it.
		System: []anthropic.BetaTextBlockParam{
			{Text: req.SystemStable, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()},
			{Text: req.SystemVolatile},
		},
		Tools:        tools,
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: p.effort},
		// If a safety classifier declines, let the API retry on its
		// recommended fallback model instead of failing the turn.
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
	}
	// History is sent as raw JSON so assistant turns are replayed byte for
	// byte (thinking and fallback blocks included).
	resp, err := p.client.Beta.Messages.New(ctx, params, option.WithJSONSet("messages", msgs))
	if err != nil {
		return model.Response{}, err
	}

	out := model.Response{StopReason: string(resp.StopReason), Model: string(resp.Model), Usage: model.Usage{
		InputTokens: resp.Usage.InputTokens, OutputTokens: resp.Usage.OutputTokens,
		CacheReadTokens: resp.Usage.CacheReadInputTokens, CacheWriteTokens: resp.Usage.CacheCreationInputTokens,
	}}
	var raw struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal([]byte(resp.RawJSON()), &raw); err != nil {
		return model.Response{}, fmt.Errorf("decode response: %w", err)
	}
	msg := model.Message{Role: model.RoleAssistant, Provider: p.Name()}
	if len(resp.Content) > 0 {
		msg.Native = raw.Content
	}
	for _, block := range resp.Content {
		switch b := block.AsAny().(type) {
		case anthropic.BetaTextBlock:
			msg.Blocks = append(msg.Blocks, model.Block{Type: model.BlockText, Text: b.Text})
		case anthropic.BetaToolUseBlock:
			msg.Blocks = append(msg.Blocks, model.Block{Type: model.BlockToolUse, ID: b.ID, Name: b.Name, Input: json.RawMessage(b.JSON.Input.Raw())})
		}
	}
	out.Message = msg
	return out, nil
}

// encodeMessages converts history to Messages API JSON, merging adjacent
// same-role turns as a safety net (the engine keeps them alternating).
func encodeMessages(history []model.Message) ([]map[string]any, error) {
	var out []map[string]any
	for _, m := range history {
		var content []json.RawMessage
		if len(m.Native) > 0 && m.Role == model.RoleAssistant {
			if err := json.Unmarshal(m.Native, &content); err != nil {
				return nil, fmt.Errorf("native content: %w", err)
			}
		} else {
			for _, b := range m.Blocks {
				var v any
				switch b.Type {
				case model.BlockText:
					v = map[string]any{"type": "text", "text": b.Text}
				case model.BlockToolUse:
					input := b.Input
					if len(input) == 0 {
						input = json.RawMessage("{}")
					}
					v = map[string]any{"type": "tool_use", "id": b.ID, "name": b.Name, "input": input}
				case model.BlockToolResult:
					v = map[string]any{"type": "tool_result", "tool_use_id": b.ToolUseID, "content": b.Content, "is_error": b.IsError}
				default:
					continue
				}
				raw, err := json.Marshal(v)
				if err != nil {
					return nil, err
				}
				content = append(content, raw)
			}
		}
		if len(content) == 0 {
			continue
		}
		if n := len(out); n > 0 && out[n-1]["role"] == string(m.Role) {
			out[n-1]["content"] = append(out[n-1]["content"].([]json.RawMessage), content...)
			continue
		}
		out = append(out, map[string]any{"role": string(m.Role), "content": content})
	}
	return out, nil
}
