// Command acme-agent runs the Acme support agent server.
//
//	go run ./cmd/acme-agent                       # Claude if a key is available, else scripted
//	go run ./cmd/acme-agent -provider scripted    # never call a model API
//
// Environment: ANTHROPIC_API_KEY (or an `ant auth login` profile) for Claude,
// ACME_ADMIN_TOKEN to enable /admin routes.
package main

import (
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"time"

	acmesupport "github.com/palsrealm/acme-support-agent"
	"github.com/palsrealm/acme-support-agent/internal/app"
	"github.com/palsrealm/acme-support-agent/internal/httpapi"
	"github.com/palsrealm/acme-support-agent/internal/model"
	"github.com/palsrealm/acme-support-agent/internal/model/claude"
	"github.com/palsrealm/acme-support-agent/internal/model/demo"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	provider := flag.String("provider", "auto", "model provider: auto | claude | scripted")
	modelID := flag.String("model", claude.DefaultModel, "Claude model ID")
	effort := flag.String("effort", "medium", "Claude effort: low | medium | high")
	inspector := flag.Bool("inspector", true, "expose each conversation's events to its own customer (demo only)")
	brandDir := flag.String("brand-dir", "", "read configs/, prompts/ and data/ from this directory instead of the embedded copy (prompt edits apply live)")
	flag.Parse()

	var brand fs.FS = acmesupport.Brand
	if *brandDir != "" {
		brand = os.DirFS(*brandDir)
	}
	web, _ := fs.Sub(acmesupport.Web, "web")

	var p model.Provider
	mode := "scripted"
	switch *provider {
	case "scripted":
		p = demo.Model{}
	case "claude":
		p, mode = claude.New(*modelID, *effort), "claude"
	case "auto":
		if os.Getenv("ANTHROPIC_API_KEY") != "" {
			p, mode = claude.New(*modelID, *effort), "claude"
		} else {
			log.Print("ANTHROPIC_API_KEY not set: using the scripted demo model (pass -provider claude to use an `ant auth login` profile)")
			p = demo.Model{}
		}
	default:
		log.Fatalf("unknown -provider %q", *provider)
	}

	a, err := app.Build(app.Options{FS: brand, Provider: p})
	if err != nil {
		log.Fatalf("startup: %v", err)
	}
	h := httpapi.New(httpapi.Options{App: a, AdminToken: os.Getenv("ACME_ADMIN_TOKEN"), PublicInspector: *inspector, Web: web, Mode: mode})
	srv := &http.Server{Addr: *addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("%s support agent (%s) on http://%s", a.Config.Brand.CompanyName, p.Name(), *addr)
	log.Fatal(srv.ListenAndServe())
}
