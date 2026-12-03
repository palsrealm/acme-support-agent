// Package app wires the brand package, fake backend, memory, prompts, policy
// and a model provider into an Engine. The server, the WebAssembly build,
// tests and evals all start the system the same way.
package app

import (
	"io/fs"
	"time"

	"github.com/palsrealm/acme-support-agent/internal/acmeapi"
	"github.com/palsrealm/acme-support-agent/internal/config"
	"github.com/palsrealm/acme-support-agent/internal/engine"
	"github.com/palsrealm/acme-support-agent/internal/memory"
	"github.com/palsrealm/acme-support-agent/internal/model"
	"github.com/palsrealm/acme-support-agent/internal/prompts"
	"github.com/palsrealm/acme-support-agent/internal/tools"
)

// Default file locations inside the brand filesystem.
const (
	ConfigPath = "configs/acme.json"
	SeedPath   = "data/seed.json"
	MemoryPath = "data/memory.json"
)

// App is a wired system.
type App struct {
	Config *config.Config
	API    *acmeapi.API
	Engine *engine.Engine
	Memory *memory.Index
}

// Options configure Build.
type Options struct {
	FS       fs.FS // brand files: configs/, prompts/, data/
	Provider model.Provider
	Now      func() time.Time
}

// Build loads and validates everything, failing fast on a bad config.
func Build(o Options) (*App, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	cfg, err := config.Load(o.FS, ConfigPath)
	if err != nil {
		return nil, err
	}
	reg, err := tools.NewRegistry(cfg.Tools, cfg.SpecialistIDs())
	if err != nil {
		return nil, err
	}
	api, err := acmeapi.LoadSeed(o.FS, SeedPath, o.Now)
	if err != nil {
		return nil, err
	}
	mem, err := memory.Load(o.FS, MemoryPath)
	if err != nil {
		return nil, err
	}
	eng := engine.New(engine.Deps{Config: cfg, Registry: reg, Executor: tools.AcmeExecutor{API: api},
		Provider: o.Provider, Prompts: prompts.New(o.FS, cfg), Memory: mem, Now: o.Now})
	return &App{Config: cfg, API: api, Engine: eng, Memory: mem}, nil
}

// Identity resolves a demo session token to an engine identity.
func (a *App) Identity(session string) engine.Identity {
	if c, ok := a.API.CustomerBySession(session); ok {
		return engine.Identity{CustomerID: c.ID, Name: c.Name}
	}
	return engine.Identity{}
}
