// Package prompts assembles the system prompt from layered markdown files:
// MAIN (identity, safety, shared rules) + personality (voice only) +
// specialist (domain runbook), then CONTEXT (templated per-turn facts).
// Stable layers come first so the prefix stays cacheable; volatile facts last.
package prompts

import (
	"fmt"
	"io/fs"
	"strings"

	"github.com/palsrealm/acme-support-agent/internal/config"
)

// Manager reads prompt files from a filesystem on every lookup, so edits to
// the markdown apply without a restart when the server reads from disk.
type Manager struct {
	fsys fs.FS
	cfg  *config.Config
}

// New returns a Manager.
func New(fsys fs.FS, cfg *config.Config) *Manager { return &Manager{fsys: fsys, cfg: cfg} }

// Vars are the per-turn facts substituted into CONTEXT.md.
type Vars map[string]string

// System is an assembled system prompt, split at the cache boundary.
type System struct {
	Stable   string // MAIN + personality + specialist
	Volatile string // CONTEXT with today's facts
}

// Build assembles the system prompt for one model call.
func (m *Manager) Build(specialistID, personalityID string, vars Vars) (System, error) {
	spec, ok := m.cfg.Specialist(specialistID)
	if !ok {
		return System{}, fmt.Errorf("unknown specialist %q", specialistID)
	}
	pers, ok := m.cfg.Personality(personalityID)
	if !ok {
		pers, _ = m.cfg.Personality(m.cfg.Brand.DefaultPersonality)
	}
	var parts []string
	for _, p := range []string{m.cfg.Brand.Prompts.Main, pers.Path, spec.PromptPath} {
		b, err := fs.ReadFile(m.fsys, p)
		if err != nil {
			return System{}, err
		}
		parts = append(parts, strings.TrimSpace(string(b)))
	}
	ctx, err := fs.ReadFile(m.fsys, m.cfg.Brand.Prompts.Context)
	if err != nil {
		return System{}, err
	}
	base := Vars{"bot_name": m.cfg.Brand.BotName, "company_name": m.cfg.Brand.CompanyName,
		"specialist.name": spec.Name, "specialist.description": spec.Description,
		"specialist.handoffs": strings.Join(spec.Handoffs, ", ")}
	for k, v := range vars {
		base[k] = v
	}
	return System{
		Stable:   render(strings.Join(parts, "\n\n"), base),
		Volatile: render(strings.TrimSpace(string(ctx)), base),
	}, nil
}

func render(s string, vars Vars) string {
	for k, v := range vars {
		s = strings.ReplaceAll(s, "{{"+k+"}}", v)
	}
	return s
}
