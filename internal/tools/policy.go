package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Request is a model's tool call plus the facts the gate needs about the
// conversation. Every fact comes from engine state, never from the prompt.
type Request struct {
	Name          string // model-facing name or tool ID
	Input         json.RawMessage
	Specialist    string
	Authenticated bool
	PendingAction bool
}

// Decision codes, stable for tests, the inspector and evals.
const (
	CodeAllowed         = "allowed"
	CodeUnknownTool     = "unknown_tool"
	CodeHumanOnly       = "human_only"
	CodeWrongSpecialist = "wrong_specialist"
	CodeAuthRequired    = "auth_required"
	CodeInvalidInput    = "invalid_input"
	CodePendingAction   = "pending_action"
)

// Decision is the gate's verdict on one request.
type Decision struct {
	Allowed bool
	Code    string
	Reason  string // returned to the model as an error tool_result when refused
	Tool    Definition
	Input   map[string]any
}

// Evaluate is the policy gate. It fails closed on the first problem, running
// the structural checks (does it exist, who may run it, is the customer signed
// in) before it parses and validates the model's input.
func (r *Registry) Evaluate(req Request) Decision {
	id, ok := r.ResolveName(req.Name)
	if !ok {
		return Decision{Code: CodeUnknownTool, Reason: fmt.Sprintf("There is no tool named %q. Use only the tools you were given.", req.Name)}
	}
	def := r.byID[id]
	deny := func(code, reason string) Decision { return Decision{Code: code, Reason: reason, Tool: def} }

	if len(def.AllowedSpecialists) == 0 {
		return deny(CodeHumanOnly, "This action is handled only by the human support team. Do not attempt it; offer to open a ticket instead.")
	}
	if !def.AllowedFor(req.Specialist) {
		return deny(CodeWrongSpecialist, fmt.Sprintf("This tool is not available to the %s specialist. Hand off to a specialist that has it.", req.Specialist))
	}
	if def.AuthMode == "user" && !req.Authenticated {
		return deny(CodeAuthRequired, "The customer is not signed in, so their account cannot be accessed. Ask them to sign in on the Acme website first.")
	}

	input := map[string]any{}
	raw := bytes.TrimSpace(req.Input)
	if len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if err := json.Unmarshal(raw, &input); err != nil {
			return deny(CodeInvalidInput, "Tool input was not a JSON object.")
		}
	}
	if err := def.InputSchema.Validate(input); err != nil {
		return deny(CodeInvalidInput, "Invalid input: "+err.Error()+".")
	}
	if def.NeedsConfirmation() && req.PendingAction {
		return deny(CodePendingAction, "Another change is waiting for the customer to confirm or cancel. Ask them to finish that first.")
	}
	return Decision{Allowed: true, Code: CodeAllowed, Tool: def, Input: input}
}
