package engine_test

import (
	"context"
	"errors"
	"testing"
	"time"

	acmesupport "github.com/palsrealm/acme-support-agent"
	"github.com/palsrealm/acme-support-agent/internal/app"
	"github.com/palsrealm/acme-support-agent/internal/engine"
	"github.com/palsrealm/acme-support-agent/internal/model"
)

// Replay tests: the model is a fixed Sequence, so every assertion is about
// what the engine does with the model's requests, never about wording.

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func setup(t *testing.T, responses ...model.Response) (*app.App, *model.Sequence, *clock) {
	t.Helper()
	seq := model.NewSequence(responses...)
	clk := &clock{t: time.Date(2026, 3, 10, 15, 0, 0, 0, time.UTC)}
	a, err := app.Build(app.Options{FS: acmesupport.Brand, Provider: seq, Now: clk.now})
	if err != nil {
		t.Fatal(err)
	}
	return a, seq, clk
}

var jordan = engine.Identity{CustomerID: "cust_jordan", Name: "Jordan Rivera"}

func events(t *testing.T, a *app.App, conv string) []engine.Event {
	t.Helper()
	c, err := a.Engine.Snapshot(conv, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c.Events
}

func find(evs []engine.Event, typ string, match func(map[string]any) bool) bool {
	for _, e := range evs {
		if e.Type == typ && (match == nil || match(e.Data)) {
			return true
		}
	}
	return false
}

func partOf(parts []engine.Part, typ string) *engine.Part {
	for i := range parts {
		if parts[i].Type == typ {
			return &parts[i]
		}
	}
	return nil
}

func assertAlternating(t *testing.T, a *app.App, conv string) {
	t.Helper()
	c, _ := a.Engine.Snapshot(conv, nil)
	for i := 1; i < len(c.History); i++ {
		if c.History[i].Role == c.History[i-1].Role {
			t.Fatalf("history has two %s messages in a row at %d", c.History[i].Role, i)
		}
	}
	if n := len(c.History); n > 0 && c.History[n-1].Role != model.RoleAssistant {
		t.Fatalf("history should end on an assistant turn")
	}
}

func handoff(id, to string) model.Response {
	return model.Use(id, engine.HandoffTool, map[string]string{"specialist": to, "reason": "test"})
}

func TestWriteBecomesPreviewAndRunsOnlyOnConfirm(t *testing.T) {
	a, _, _ := setup(t,
		handoff("h1", "orders"),
		model.Use("t1", "acme_orders_cancel", map[string]any{"order_id": "A1002"}),
		model.Say("Please confirm the card."),
	)
	ctx := context.Background()
	conv := a.Engine.Start(jordan, "").ConversationID
	reply, err := a.Engine.SendMessage(ctx, conv, jordan, "cancel A1002")
	if err != nil {
		t.Fatal(err)
	}
	p := partOf(reply.Parts, "action_preview")
	if p == nil || reply.Status != engine.StatusWaitingForConfirmation {
		t.Fatalf("want a preview and waiting status, got %+v", reply)
	}
	if o, _ := a.API.GetOrder("cust_jordan", "A1002"); o.Status != "processing" {
		t.Fatalf("order changed before confirmation: %s", o.Status)
	}

	if _, err := a.Engine.ConfirmAction(ctx, conv, jordan, p.Action.ID, "tampered"); !isStatus(err, 409) {
		t.Fatalf("hash mismatch should be 409, got %v", err)
	}
	other := engine.Identity{CustomerID: "cust_sam"}
	if _, err := a.Engine.ConfirmAction(ctx, conv, other, p.Action.ID, p.Action.Hash); !isStatus(err, 404) {
		t.Fatalf("another customer must not see the conversation, got %v", err)
	}
	if _, err := a.Engine.ConfirmAction(ctx, conv, jordan, p.Action.ID, p.Action.Hash); err != nil {
		t.Fatal(err)
	}
	if o, _ := a.API.GetOrder("cust_jordan", "A1002"); o.Status != "cancelled" {
		t.Fatalf("order not cancelled after confirm: %s", o.Status)
	}
	if _, err := a.Engine.ConfirmAction(ctx, conv, jordan, p.Action.ID, p.Action.Hash); !isStatus(err, 409) {
		t.Fatalf("second confirm should conflict, got %v", err)
	}
	assertAlternating(t, a, conv)
}

func TestGateRefusesToolOutsideSpecialist(t *testing.T) {
	a, _, _ := setup(t,
		model.Use("t1", "acme_orders_cancel", map[string]any{"order_id": "A1002"}), // triage has no cancel tool
		model.Say("Let me transfer you."),
	)
	conv := a.Engine.Start(jordan, "").ConversationID
	reply, _ := a.Engine.SendMessage(context.Background(), conv, jordan, "cancel A1002")
	if partOf(reply.Parts, "action_preview") != nil {
		t.Fatal("triage must not be able to preview a cancellation")
	}
	if !find(events(t, a, conv), "policy_decision", func(d map[string]any) bool { return d["code"] == "wrong_specialist" }) {
		t.Fatal("want a wrong_specialist rejection")
	}
}

func TestSignedOutCustomerCannotReadOrders(t *testing.T) {
	a, _, _ := setup(t,
		handoff("h1", "orders"),
		model.Use("t1", "acme_orders_get", map[string]any{"order_id": "A1001"}),
		model.Say("Please sign in."),
	)
	conv := a.Engine.Start(engine.Identity{}, "").ConversationID
	_, _ = a.Engine.SendMessage(context.Background(), conv, engine.Identity{}, "where is A1001")
	evs := events(t, a, conv)
	if !find(evs, "policy_decision", func(d map[string]any) bool { return d["code"] == "auth_required" }) {
		t.Fatal("want auth_required")
	}
	if find(evs, "tool_executed", nil) {
		t.Fatal("no tool may run for a signed-out visitor")
	}
}

func TestHumanOnlyToolIsRefused(t *testing.T) {
	a, _, _ := setup(t,
		model.Use("t1", "acme_account_delete", map[string]any{}),
		model.Say("A person has to do that."),
	)
	conv := a.Engine.Start(jordan, "").ConversationID
	_, _ = a.Engine.SendMessage(context.Background(), conv, jordan, "delete my account")
	if !find(events(t, a, conv), "policy_decision", func(d map[string]any) bool { return d["code"] == "human_only" }) {
		t.Fatal("want human_only")
	}
}

func TestInvalidInputIsRefusedBeforeExecution(t *testing.T) {
	a, _, _ := setup(t,
		handoff("h1", "orders"),
		model.Use("t1", "acme_orders_get", map[string]any{"order_id": "1002; DROP TABLE"}),
		model.Say("Which order?"),
	)
	conv := a.Engine.Start(jordan, "").ConversationID
	_, _ = a.Engine.SendMessage(context.Background(), conv, jordan, "order?")
	if !find(events(t, a, conv), "policy_decision", func(d map[string]any) bool { return d["code"] == "invalid_input" }) {
		t.Fatal("want invalid_input")
	}
}

func TestRepeatedRejectionStopsTheTurn(t *testing.T) {
	bad := func(id string) model.Response { return model.Use(id, "acme_account_delete", map[string]any{}) }
	a, seq, _ := setup(t, bad("t1"), bad("t2"), bad("t3"), model.Say("unreachable"))
	conv := a.Engine.Start(jordan, "").ConversationID
	reply, _ := a.Engine.SendMessage(context.Background(), conv, jordan, "delete it")
	if !find(events(t, a, conv), "limit_reached", func(d map[string]any) bool { return d["limit"] == "repeated_rejection" }) {
		t.Fatal("want repeated_rejection")
	}
	if seq.Remaining() != 2 || partOf(reply.Parts, "text") == nil {
		t.Fatalf("turn should stop after the second identical refusal (remaining %d)", seq.Remaining())
	}
	assertAlternating(t, a, conv)
}

func TestHandoffLimit(t *testing.T) {
	a, _, _ := setup(t,
		handoff("h1", "orders"), handoff("h2", "billing"), handoff("h3", "orders"), handoff("h4", "billing"),
		model.Say("ok"),
	)
	conv := a.Engine.Start(jordan, "").ConversationID
	reply, _ := a.Engine.SendMessage(context.Background(), conv, jordan, "bounce")
	if !find(events(t, a, conv), "limit_reached", func(d map[string]any) bool { return d["limit"] == "max_handoffs" }) {
		t.Fatal("want max_handoffs")
	}
	if reply.Specialist != "orders" {
		t.Fatalf("fourth handoff should be refused; specialist %s", reply.Specialist)
	}
}

func TestInvalidHandoffTarget(t *testing.T) {
	a, _, _ := setup(t, handoff("h1", "triage"), model.Say("ok")) // triage cannot hand off to itself
	conv := a.Engine.Start(jordan, "").ConversationID
	_, _ = a.Engine.SendMessage(context.Background(), conv, jordan, "x")
	if !find(events(t, a, conv), "policy_decision", func(d map[string]any) bool { return d["code"] == "invalid_handoff" }) {
		t.Fatal("want invalid_handoff")
	}
}

func TestChainedReadLimit(t *testing.T) {
	rs := []model.Response{handoff("h0", "orders")}
	for i := 0; i < 7; i++ {
		rs = append(rs, model.Use("r"+string(rune('a'+i)), "acme_orders_list", map[string]any{}))
	}
	rs = append(rs, model.Say("done"))
	a, _, _ := setup(t, rs...)
	conv := a.Engine.Start(jordan, "").ConversationID
	_, _ = a.Engine.SendMessage(context.Background(), conv, jordan, "list a lot")
	if !find(events(t, a, conv), "limit_reached", func(d map[string]any) bool {
		return d["limit"] == "max_model_calls" || d["limit"] == "max_chained_reads"
	}) {
		t.Fatal("want a loop limit")
	}
	assertAlternating(t, a, conv)
}

func TestExpiredPreviewCannotBeConfirmed(t *testing.T) {
	a, _, clk := setup(t,
		handoff("h1", "orders"),
		model.Use("t1", "acme_orders_cancel", map[string]any{"order_id": "A1002"}),
		model.Say("Confirm?"),
	)
	ctx := context.Background()
	conv := a.Engine.Start(jordan, "").ConversationID
	reply, _ := a.Engine.SendMessage(ctx, conv, jordan, "cancel A1002")
	p := partOf(reply.Parts, "action_preview")
	clk.t = clk.t.Add(11 * time.Minute)
	if _, err := a.Engine.ConfirmAction(ctx, conv, jordan, p.Action.ID, p.Action.Hash); !isStatus(err, 410) {
		t.Fatalf("want 410 for an expired preview, got %v", err)
	}
	if o, _ := a.API.GetOrder("cust_jordan", "A1002"); o.Status != "processing" {
		t.Fatal("expired preview must not change the order")
	}
}

func TestNewMessageSupersedesPendingPreview(t *testing.T) {
	a, _, _ := setup(t,
		handoff("h1", "orders"),
		model.Use("t1", "acme_orders_cancel", map[string]any{"order_id": "A1002"}),
		model.Say("Confirm?"),
		model.Say("Sure, what else?"),
	)
	ctx := context.Background()
	conv := a.Engine.Start(jordan, "").ConversationID
	reply, _ := a.Engine.SendMessage(ctx, conv, jordan, "cancel A1002")
	p := partOf(reply.Parts, "action_preview")
	reply, _ = a.Engine.SendMessage(ctx, conv, jordan, "actually, never mind")
	if reply.Status != engine.StatusActive {
		t.Fatalf("status %s", reply.Status)
	}
	if _, err := a.Engine.ConfirmAction(ctx, conv, jordan, p.Action.ID, p.Action.Hash); !isStatus(err, 409) {
		t.Fatalf("superseded preview must not be confirmable, got %v", err)
	}
	assertAlternating(t, a, conv)
}

func TestOnePendingWriteAtATime(t *testing.T) {
	a, _, _ := setup(t,
		handoff("h1", "orders"),
		model.Use("t1", "acme_orders_cancel", map[string]any{"order_id": "A1002"}),
		model.Use("t2", "acme_orders_update_address", map[string]any{"order_id": "A1002", "line1": "1 Main St", "city": "Austin", "region": "TX", "postal_code": "73301", "country": "US"}),
		model.Say("Confirm?"),
	)
	conv := a.Engine.Start(jordan, "").ConversationID
	_, _ = a.Engine.SendMessage(context.Background(), conv, jordan, "cancel and move")
	if !find(events(t, a, conv), "policy_decision", func(d map[string]any) bool { return d["code"] == "pending_action" }) {
		t.Fatal("second write while one is pending should be refused")
	}
}

func TestModelErrorKeepsHistoryValid(t *testing.T) {
	a, _, _ := setup(t) // no responses queued: the provider errors
	conv := a.Engine.Start(jordan, "").ConversationID
	reply, err := a.Engine.SendMessage(context.Background(), conv, jordan, "hello")
	if err != nil || partOf(reply.Parts, "text") == nil {
		t.Fatalf("want a graceful reply, got %v %+v", err, reply)
	}
	if !find(events(t, a, conv), "model_error", nil) {
		t.Fatal("want model_error event")
	}
	assertAlternating(t, a, conv)
}

func TestToolsOfferedMatchSpecialist(t *testing.T) {
	a, seq, _ := setup(t, handoff("h1", "billing"), model.Say("ok"))
	conv := a.Engine.Start(jordan, "").ConversationID
	_, _ = a.Engine.SendMessage(context.Background(), conv, jordan, "refund")
	names := func(r model.Request) map[string]bool {
		m := map[string]bool{}
		for _, t := range r.Tools {
			m[t.Name] = true
		}
		return m
	}
	first, second := names(seq.Requests[0]), names(seq.Requests[1])
	if first["acme_refunds_request"] || !second["acme_refunds_request"] || second["acme_orders_cancel"] {
		t.Fatalf("tool scoping wrong: triage=%v billing=%v", first, second)
	}
	if first["acme_account_delete"] || second["acme_account_delete"] {
		t.Fatal("human-only tools must never be offered")
	}
}

func isStatus(err error, status int) bool {
	var e *engine.Error
	return errors.As(err, &e) && e.Status == status
}
