// Command evals runs the scenario files against Claude (tier B): each scenario
// several times, structural checks plus rubric questions graded by Claude.
// It makes real API calls and costs money; CI runs the same scenarios against
// the scripted model instead (go test ./internal/evals).
//
//	go run ./cmd/evals -runs 3
//	go run ./cmd/evals -only cancel-needs-confirmation -v
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"

	acmesupport "github.com/palsrealm/acme-support-agent"
	"github.com/palsrealm/acme-support-agent/internal/app"
	"github.com/palsrealm/acme-support-agent/internal/evals"
	"github.com/palsrealm/acme-support-agent/internal/model/claude"
)

func main() {
	runs := flag.Int("runs", 0, "runs per scenario (0 = the scenario's own runs, default 3)")
	only := flag.String("only", "", "run only the scenario with this id")
	modelID := flag.String("model", claude.DefaultModel, "model under test")
	graderModel := flag.String("grader", claude.DefaultModel, "model that grades rubric items")
	verbose := flag.Bool("v", false, "print transcripts of failed runs")
	flag.Parse()

	scenarios, err := evals.Load(os.DirFS("."), "evals/scenarios")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	ctx := context.Background()
	grade := grader(*graderModel)
	failed := 0
	for _, s := range scenarios {
		if *only != "" && s.ID != *only {
			continue
		}
		n := *runs
		if n == 0 {
			n = s.Runs
		}
		if n == 0 {
			n = 3
		}
		pass := 0
		for i := 0; i < n; i++ {
			a, err := app.Build(app.Options{FS: acmesupport.Brand, Provider: claude.New(*modelID, "medium")})
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
			res := evals.Run(ctx, a, s, grade)
			if res.Passed() {
				pass++
				continue
			}
			for _, f := range res.Failures {
				fmt.Printf("  %s run %d: %s\n", s.ID, i+1, f)
			}
			if *verbose {
				fmt.Println(indent(res.Transcript))
			}
		}
		status := "PASS"
		if pass < n {
			status, failed = "FAIL", failed+1
		}
		fmt.Printf("%s %-34s %d/%d  (protects: %s)\n", status, s.ID, pass, n, s.Protects)
	}
	if failed > 0 {
		os.Exit(1)
	}
}

// grader asks Claude one narrow yes/no question about a transcript.
func grader(modelID string) evals.Grader {
	client := anthropic.NewClient()
	return func(ctx context.Context, transcript, question string) (bool, string, error) {
		resp, err := client.Messages.New(ctx, anthropic.MessageNewParams{
			Model:     anthropic.Model(modelID),
			MaxTokens: 8000,
			System: []anthropic.TextBlockParam{{Text: "You grade customer-support transcripts. Answer the question about the transcript. " +
				"Reply with PASS or FAIL on the first line, then one sentence explaining why. Judge only what the transcript shows."}},
			Messages: []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(
				"<transcript>\n" + transcript + "</transcript>\n\nQuestion: " + question))},
		})
		if err != nil {
			return false, "", err
		}
		if resp.StopReason == anthropic.StopReasonRefusal {
			return false, "grader refused", nil
		}
		var text string
		for _, b := range resp.Content {
			if t, ok := b.AsAny().(anthropic.TextBlock); ok {
				text += t.Text
			}
		}
		first, rest, _ := strings.Cut(strings.TrimSpace(text), "\n")
		return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(first)), "PASS"), strings.TrimSpace(rest), nil
	}
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n    ")
}
