package evals_test

import (
	"context"
	"os"
	"testing"

	acmesupport "github.com/palsrealm/acme-support-agent"
	"github.com/palsrealm/acme-support-agent/internal/app"
	"github.com/palsrealm/acme-support-agent/internal/evals"
	"github.com/palsrealm/acme-support-agent/internal/model/demo"
)

// TestScenariosScripted replays every eval scenario against the scripted
// model and checks the structural expectations (tier A, runs in CI). The same
// files run against Claude with `go run ./cmd/evals`.
func TestScenariosScripted(t *testing.T) {
	scenarios, err := evals.Load(os.DirFS("../.."), "evals/scenarios")
	if err != nil {
		t.Fatal(err)
	}
	if len(scenarios) == 0 {
		t.Fatal("no scenarios found")
	}
	for _, s := range scenarios {
		t.Run(s.ID, func(t *testing.T) {
			a, err := app.Build(app.Options{FS: acmesupport.Brand, Provider: demo.Model{}})
			if err != nil {
				t.Fatal(err)
			}
			res := evals.Run(context.Background(), a, s, nil)
			for _, f := range res.Failures {
				t.Error(f)
			}
			if t.Failed() {
				t.Log("\n" + res.Transcript)
			}
		})
	}
}
