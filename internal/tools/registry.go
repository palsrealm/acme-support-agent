// Package tools holds tool definitions, the policy gate that decides whether a
// model's tool request may run, and the executor that runs it against the Acme
// backend. The model only ever asks; this package decides.
package tools

import (
	"fmt"
	"strings"
)

// Risk is a tool's place on the risk ladder.
type Risk string

const (
	RiskRead           Risk = "read"
	RiskSafeWrite      Risk = "safe_write"
	RiskSensitiveWrite Risk = "sensitive_write"
	RiskDestructive    Risk = "destructive"
)

// IsWrite reports whether the tool changes state.
func (r Risk) IsWrite() bool { return r != RiskRead }

// Definition is one tool as declared in the brand config.
type Definition struct {
	ID                 string   `json:"id"`
	Description        string   `json:"description"`
	RiskLevel          Risk     `json:"risk_level"`
	Confirmation       string   `json:"confirmation"` // "none" | "required"
	AuthMode           string   `json:"auth_mode"`    // "anonymous" | "user"
	AllowedSpecialists []string `json:"allowed_specialists"`
	InputSchema        *Schema  `json:"input_schema"`
}

// NeedsConfirmation reports whether a customer must confirm a preview first.
func (d Definition) NeedsConfirmation() bool { return d.Confirmation == "required" }

// AllowedFor reports whether the specialist may run this tool.
func (d Definition) AllowedFor(specialist string) bool {
	return contains(d.AllowedSpecialists, specialist)
}

// APIName is the model-facing tool name. Model APIs restrict tool names to
// [a-zA-Z0-9_-], so the namespaced ID's dots become underscores.
func APIName(id string) string { return strings.ReplaceAll(id, ".", "_") }

// Registry indexes tool definitions by ID and by model-facing name.
type Registry struct {
	byID   map[string]Definition
	byName map[string]string
	order  []string
}

// NewRegistry validates the definitions against the risk-ladder rules and
// indexes them. A config that breaks a rule fails startup, not a conversation.
func NewRegistry(defs []Definition, specialists []string) (*Registry, error) {
	r := &Registry{byID: map[string]Definition{}, byName: map[string]string{}}
	for _, d := range defs {
		if d.ID == "" {
			return nil, fmt.Errorf("tool with empty id")
		}
		if _, dup := r.byID[d.ID]; dup {
			return nil, fmt.Errorf("tool %s: duplicate id", d.ID)
		}
		switch d.RiskLevel {
		case RiskRead, RiskSafeWrite, RiskSensitiveWrite, RiskDestructive:
		default:
			return nil, fmt.Errorf("tool %s: unknown risk_level %q", d.ID, d.RiskLevel)
		}
		if d.Confirmation != "none" && d.Confirmation != "required" {
			return nil, fmt.Errorf("tool %s: confirmation must be none or required", d.ID)
		}
		if (d.RiskLevel == RiskSensitiveWrite || d.RiskLevel == RiskDestructive) && !d.NeedsConfirmation() {
			return nil, fmt.Errorf("tool %s: %s tools must require confirmation", d.ID, d.RiskLevel)
		}
		if d.RiskLevel == RiskRead && d.NeedsConfirmation() {
			return nil, fmt.Errorf("tool %s: read tools cannot require confirmation", d.ID)
		}
		if d.AuthMode != "anonymous" && d.AuthMode != "user" {
			return nil, fmt.Errorf("tool %s: auth_mode must be anonymous or user", d.ID)
		}
		for _, s := range d.AllowedSpecialists {
			if !contains(specialists, s) {
				return nil, fmt.Errorf("tool %s: unknown specialist %q", d.ID, s)
			}
		}
		if d.InputSchema == nil || d.InputSchema.Type != "object" {
			return nil, fmt.Errorf("tool %s: input_schema must be an object schema", d.ID)
		}
		if d.InputSchema.AdditionalProperties == nil || *d.InputSchema.AdditionalProperties {
			return nil, fmt.Errorf("tool %s: input_schema must set additionalProperties: false", d.ID)
		}
		if len(d.Description) > 700 {
			return nil, fmt.Errorf("tool %s: description over 700 characters", d.ID)
		}
		r.byID[d.ID] = d
		r.byName[APIName(d.ID)] = d.ID
		r.order = append(r.order, d.ID)
	}
	return r, nil
}

// Get returns a definition by ID.
func (r *Registry) Get(id string) (Definition, bool) {
	d, ok := r.byID[id]
	return d, ok
}

// ResolveName maps a model-facing name (or an ID) back to a tool ID.
func (r *Registry) ResolveName(name string) (string, bool) {
	if id, ok := r.byName[name]; ok {
		return id, true
	}
	if _, ok := r.byID[name]; ok {
		return name, true
	}
	return "", false
}

// ForSpecialist lists the tools a specialist may use, in config order.
func (r *Registry) ForSpecialist(specialist string) []Definition {
	var out []Definition
	for _, id := range r.order {
		if d := r.byID[id]; d.AllowedFor(specialist) {
			out = append(out, d)
		}
	}
	return out
}
