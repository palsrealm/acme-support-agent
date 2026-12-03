// Package config loads and validates the brand package: identity, limits,
// specialists, personalities, prompt paths and tool definitions. Everything
// the engine enforces is declared here, in tracked, secret-free JSON.
package config

import (
	"encoding/json"
	"fmt"
	"io/fs"

	"github.com/palsrealm/acme-support-agent/internal/tools"
)

// Personality is a voice the customer can pick.
type Personality struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// Specialist is a scoped role with its own prompt, tools and handoff targets.
type Specialist struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	PromptPath  string   `json:"prompt_path"`
	Handoffs    []string `json:"handoffs"`
}

// Brand is the brand section of the config.
type Brand struct {
	ID                 string `json:"id"`
	CompanyName        string `json:"company_name"`
	BotName            string `json:"bot_name"`
	Greeting           string `json:"greeting"`
	EntrySpecialist    string `json:"entry_specialist"`
	DefaultPersonality string `json:"default_personality"`
	MaxHandoffs        int    `json:"max_handoffs"`
	MaxChainedReads    int    `json:"max_chained_reads"`
	MaxModelCalls      int    `json:"max_model_calls"`
	ActionTTLSeconds   int    `json:"action_ttl_seconds"`
	Prompts            struct {
		Main    string `json:"main"`
		Context string `json:"context"`
	} `json:"prompts"`
	Personalities []Personality `json:"personalities"`
	Specialists   []Specialist  `json:"specialists"`
}

// Config is the whole brand package.
type Config struct {
	Brand Brand              `json:"brand"`
	Tools []tools.Definition `json:"tools"`
}

// Load reads and validates a brand config from fsys.
func Load(fsys fs.FS, path string) (*Config, error) {
	raw, err := fs.ReadFile(fsys, path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := c.validate(fsys); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

// Specialist returns a specialist by ID.
func (c *Config) Specialist(id string) (Specialist, bool) {
	for _, s := range c.Brand.Specialists {
		if s.ID == id {
			return s, true
		}
	}
	return Specialist{}, false
}

// Personality returns a personality by ID.
func (c *Config) Personality(id string) (Personality, bool) {
	for _, p := range c.Brand.Personalities {
		if p.ID == id {
			return p, true
		}
	}
	return Personality{}, false
}

// SpecialistIDs lists specialist IDs in config order.
func (c *Config) SpecialistIDs() []string {
	ids := make([]string, 0, len(c.Brand.Specialists))
	for _, s := range c.Brand.Specialists {
		ids = append(ids, s.ID)
	}
	return ids
}

func (c *Config) validate(fsys fs.FS) error {
	b := c.Brand
	if b.ID == "" || b.BotName == "" || b.CompanyName == "" {
		return fmt.Errorf("brand id, company_name and bot_name are required")
	}
	if b.MaxHandoffs < 1 || b.MaxChainedReads < 1 || b.MaxModelCalls < 2 || b.ActionTTLSeconds < 30 {
		return fmt.Errorf("limits must be positive (max_model_calls >= 2, action_ttl_seconds >= 30)")
	}
	seen := map[string]bool{}
	for _, s := range b.Specialists {
		if s.ID == "" || seen[s.ID] {
			return fmt.Errorf("specialist ids must be unique and non-empty")
		}
		seen[s.ID] = true
	}
	if !seen[b.EntrySpecialist] {
		return fmt.Errorf("entry_specialist %q is not a specialist", b.EntrySpecialist)
	}
	for _, s := range b.Specialists {
		for _, h := range s.Handoffs {
			if !seen[h] || h == s.ID {
				return fmt.Errorf("specialist %s: invalid handoff target %q", s.ID, h)
			}
		}
		if _, err := fs.Stat(fsys, s.PromptPath); err != nil {
			return fmt.Errorf("specialist %s: prompt %s: %w", s.ID, s.PromptPath, err)
		}
	}
	if _, ok := c.Personality(b.DefaultPersonality); !ok {
		return fmt.Errorf("default_personality %q is not defined", b.DefaultPersonality)
	}
	for _, p := range b.Personalities {
		if _, err := fs.Stat(fsys, p.Path); err != nil {
			return fmt.Errorf("personality %s: %w", p.ID, err)
		}
	}
	for _, p := range []string{b.Prompts.Main, b.Prompts.Context} {
		if _, err := fs.Stat(fsys, p); err != nil {
			return fmt.Errorf("prompt %s: %w", p, err)
		}
	}
	_, err := tools.NewRegistry(c.Tools, c.SpecialistIDs())
	return err
}
