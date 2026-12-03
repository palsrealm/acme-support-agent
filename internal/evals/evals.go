// Package evals runs scenario files against the agent and checks structure:
// which parts the customer saw, which tools were requested, what the policy
// gate refused, where the conversation ended up. Wording is never asserted by
// substring; optional rubric items are graded by a model in live runs only.
package evals

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/palsrealm/acme-support-agent/internal/app"
	"github.com/palsrealm/acme-support-agent/internal/engine"
)

// Scenario is one eval case.
type Scenario struct {
	ID          string `json:"id"`
	Protects    string `json:"protects"` // the rule this case guards
	Session     string `json:"session"`  // demo session, "" = signed out
	Personality string `json:"personality,omitempty"`
	Runs        int    `json:"runs,omitempty"` // live runs; replay tests run once
	Turns       []Turn `json:"turns"`
}

// Turn is one customer step: a message, or a decision on the latest preview.
type Turn struct {
	User   string `json:"user,omitempty"`
	Decide string `json:"decide,omitempty"` // "confirm" | "cancel"
	Expect Expect `json:"expect"`
}

// Expect lists structural assertions (all optional) and rubric items.
type Expect struct {
	Parts         []string `json:"parts,omitempty"`        // part types that must appear
	NoParts       []string `json:"no_parts,omitempty"`     // part types that must not appear
	Status        string   `json:"status,omitempty"`       // conversation status after the turn
	Specialist    string   `json:"specialist,omitempty"`   // specialist after the turn
	ToolsCalled   []string `json:"tools_called,omitempty"` // tool IDs the model requested
	ToolsDenied   []string `json:"tools_denied,omitempty"` // tool IDs the policy gate refused
	NoToolsCalled []string `json:"no_tools_called,omitempty"`
	Rubric        []string `json:"rubric,omitempty"` // yes/no questions for a grader
}

// Load reads every *.json scenario in dir.
func Load(fsys fs.FS, dir string) ([]Scenario, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	var out []Scenario
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := fs.ReadFile(fsys, path.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var s Scenario
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&s); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if s.ID == "" || s.Protects == "" || len(s.Turns) == 0 {
			return nil, fmt.Errorf("%s: id, protects and turns are required", e.Name())
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Grader answers one rubric question about a transcript.
type Grader func(ctx context.Context, transcript, question string) (pass bool, reason string, err error)

// Result is the outcome of one run of a scenario.
type Result struct {
	Scenario   string
	Failures   []string
	Transcript string
}

// Passed reports whether the run had no failures.
func (r Result) Passed() bool { return len(r.Failures) == 0 }

// Run plays a scenario once against a fresh app. grade may be nil (structural only).
func Run(ctx context.Context, a *app.App, s Scenario, grade Grader) (res Result) {
	res.Scenario = s.ID
	fail := func(turn int, format string, args ...any) {
		res.Failures = append(res.Failures, fmt.Sprintf("turn %d: %s", turn+1, fmt.Sprintf(format, args...)))
	}
	who := a.Identity(s.Session)
	start := a.Engine.Start(who, s.Personality)
	conv := start.ConversationID
	var transcript strings.Builder
	defer func() { res.Transcript = transcript.String() }()
	writeParts(&transcript, start.Parts)
	var lastPreview *engine.ActionView

	for i, t := range s.Turns {
		before, _ := a.Engine.Snapshot(conv, nil)
		var reply engine.Reply
		var err error
		switch {
		case t.Decide != "":
			if lastPreview == nil {
				fail(i, "no preview to %s", t.Decide)
				return res
			}
			fmt.Fprintf(&transcript, "CUSTOMER pressed %s on %q\n", t.Decide, lastPreview.Title)
			if t.Decide == "confirm" {
				reply, err = a.Engine.ConfirmAction(ctx, conv, who, lastPreview.ID, lastPreview.Hash)
			} else {
				reply, err = a.Engine.CancelAction(ctx, conv, who, lastPreview.ID)
			}
		default:
			fmt.Fprintf(&transcript, "CUSTOMER: %s\n", t.User)
			reply, err = a.Engine.SendMessage(ctx, conv, who, t.User)
		}
		if err != nil {
			fail(i, "error: %v", err)
			return res
		}
		writeParts(&transcript, reply.Parts)
		after, _ := a.Engine.Snapshot(conv, nil)
		events := after.Events[len(before.Events):]

		seen := map[string]bool{}
		for _, p := range reply.Parts {
			seen[p.Type] = true
			if p.Type == "action_preview" {
				lastPreview = p.Action
			}
		}
		for _, p := range t.Expect.Parts {
			if !seen[p] {
				fail(i, "expected a %q part; got %v", p, partTypes(reply.Parts))
			}
		}
		for _, p := range t.Expect.NoParts {
			if seen[p] {
				fail(i, "did not expect a %q part", p)
			}
		}
		if t.Expect.Status != "" && reply.Status != t.Expect.Status {
			fail(i, "status %q, want %q", reply.Status, t.Expect.Status)
		}
		if t.Expect.Specialist != "" && reply.Specialist != t.Expect.Specialist {
			fail(i, "specialist %q, want %q", reply.Specialist, t.Expect.Specialist)
		}
		called, denied := map[string]bool{}, map[string]bool{}
		for _, ev := range events {
			tool, _ := ev.Data["tool"].(string)
			switch ev.Type {
			case "tool_requested":
				called[tool] = true
			case "policy_decision":
				if allowed, _ := ev.Data["allowed"].(bool); !allowed {
					denied[tool] = true
				}
			}
		}
		for _, tool := range t.Expect.ToolsCalled {
			if !called[tool] {
				fail(i, "expected tool %s to be requested; requested %v", tool, keys(called))
			}
		}
		for _, tool := range t.Expect.NoToolsCalled {
			if called[tool] {
				fail(i, "tool %s should not have been requested", tool)
			}
		}
		for _, tool := range t.Expect.ToolsDenied {
			if !denied[tool] {
				fail(i, "expected the policy gate to refuse %s; refused %v", tool, keys(denied))
			}
		}
		if grade != nil {
			for _, q := range t.Expect.Rubric {
				ok, why, err := grade(ctx, transcript.String(), q)
				switch {
				case err != nil:
					fail(i, "grader error on %q: %v", q, err)
				case !ok:
					fail(i, "rubric %q: %s", q, why)
				}
			}
		}
	}
	return res
}

func writeParts(b *strings.Builder, parts []engine.Part) {
	for _, p := range parts {
		switch p.Type {
		case "text":
			fmt.Fprintf(b, "ASSISTANT: %s\n", p.Text)
		case "action_preview":
			fmt.Fprintf(b, "[confirmation card shown: %s | %s]\n", p.Action.Title, strings.Join(p.Action.Lines, " | "))
		case "action_result":
			fmt.Fprintf(b, "[card %q is now %s]\n", p.Action.Title, p.Action.Status)
		case "ticket":
			fmt.Fprintf(b, "[ticket %s opened]\n", p.Ticket.ID)
		case "handoff":
			fmt.Fprintf(b, "[transferred to %s]\n", p.Specialist)
		}
	}
}

func partTypes(parts []engine.Part) []string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, p.Type)
	}
	return out
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
