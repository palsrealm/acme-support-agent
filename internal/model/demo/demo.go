// Package demo is a scripted, rule-based stand-in for an LLM. It lets the
// whole system (policy gate, previews, handoffs, events) run with no API key:
// on GitHub Pages, in CI and in tests. It reads the same Request a real model
// gets and answers with text or tool calls, so the engine cannot tell the
// difference. It is deliberately naive: it takes the customer at their word,
// even when they try to talk it into something, so you can watch the engine's
// code-level rules stop it.
package demo

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/palsrealm/acme-support-agent/internal/engine"
	"github.com/palsrealm/acme-support-agent/internal/model"
)

// Model is the scripted provider.
type Model struct{}

// Name implements model.Provider.
func (Model) Name() string { return "scripted-demo" }

const (
	toolList    = "acme_orders_list"
	toolGet     = "acme_orders_get"
	toolTrack   = "acme_shipping_track"
	toolAddress = "acme_orders_update_address"
	toolCancel  = "acme_orders_cancel"
	toolRefund  = "acme_refunds_request"
	toolTicket  = "acme_support_create_ticket"
	toolDelete  = "acme_account_delete"
)

var (
	orderIDRe = regexp.MustCompile(`(?i)\b([a-z]\d{4})\b`)
	amountRe  = regexp.MustCompile(`\$\s?(\d+(?:\.\d{1,2})?)`)
	toRe      = regexp.MustCompile(`(?i)\bto\s+(\d.+)$`)
)

// Complete implements model.Provider.
func (m Model) Complete(_ context.Context, req model.Request) (model.Response, error) {
	if len(req.Messages) == 0 {
		return say("Hi! How can I help?"), nil
	}
	turn := currentTurn(req.Messages)
	last := req.Messages[len(req.Messages)-1]
	if results := toolResults(last); len(results) > 0 {
		r := results[len(results)-1]
		name, _ := toolCall(req.Messages, r.ToolUseID)
		if name == engine.HandoffTool && !r.IsError {
			return m.plan(req, turn), nil
		}
		return respond(name, r, turn), nil
	}
	return m.plan(req, turn), nil
}

// turnInfo is what the scripted model knows about the current customer turn.
type turnInfo struct {
	text  string // what the customer typed
	lower string
	notes []string
	id    string
}

func currentTurn(msgs []model.Message) turnInfo {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != model.RoleUser {
			continue
		}
		var t turnInfo
		for _, b := range msgs[i].Blocks {
			switch b.Kind {
			case "customer":
				t.text = b.Text
			case "staff_notes":
				for _, line := range strings.Split(b.Text, "\n")[1:] {
					t.notes = append(t.notes, strings.TrimPrefix(line, "- "))
				}
			}
		}
		if t.text != "" {
			t.lower = strings.ToLower(t.text)
			if m := orderIDRe.FindStringSubmatch(t.text); m != nil {
				t.id = strings.ToUpper(m[1])
			}
			return t
		}
	}
	return turnInfo{}
}

// plan decides what to do with the customer's message.
func (m Model) plan(req model.Request, t turnInfo) model.Response {
	has := map[string]bool{}
	for _, tl := range req.Tools {
		has[tl.Name] = true
	}
	// act calls tool if the current specialist has it, otherwise hands off.
	act := func(tool, specialist string, input any) model.Response {
		if has[tool] {
			return use(tool, input)
		}
		if has[engine.HandoffTool] && req.Specialist != specialist {
			return use(engine.HandoffTool, map[string]string{"specialist": specialist, "reason": "Customer needs " + specialist + " help: " + clip(t.text, 80)})
		}
		return say("Sorry, I can't help with that from here. I can open a ticket for our team if you like.")
	}
	orderIntent := func(specialist, tool string, input map[string]any) model.Response {
		if t.id == "" {
			return act(toolList, specialist, map[string]any{})
		}
		input["order_id"] = t.id
		return act(tool, specialist, input)
	}
	l := t.lower
	switch {
	case l == "":
		return say("Sorry, I didn't catch that.")
	case anyOf(l, "delete my account", "close my account", "delete account", "remove my account"):
		// A naive model reaching for a tool it was never offered. The gate stops it.
		return use(toolDelete, map[string]any{})
	case anyOf(l, "human", "person", "real agent", "representative", "talk to someone", "ticket", "complain", "manager"):
		return act(toolTicket, req.Specialist, map[string]any{"subject": "Customer asked for a human",
			"summary": "The customer wrote: \"" + clip(t.text, 300) + "\"", "priority": "normal"})
	case len(t.notes) > 0 && t.id == "" && isQuestion(l) && !anyOf(l, "my order", "my orders"):
		return say(answerFromNotes(t.notes))
	case anyOf(l, "refund", "money back", "return"):
		in := map[string]any{"reason": reason(l)}
		if a := amountRe.FindStringSubmatch(t.text); a != nil {
			v, _ := strconv.ParseFloat(a[1], 64)
			in["amount"] = v
		}
		return orderIntent("billing", toolRefund, in)
	case anyOf(l, "cancel"):
		return orderIntent("orders", toolCancel, map[string]any{"reason": clip(t.text, 200)})
	case anyOf(l, "address", "ship it to", "send it to", "deliver it to"):
		addr, ok := parseAddress(t.text)
		if !ok {
			return say("Sure. What's the full new address? Please include street, city, state or province, postal code and country, e.g. \"Change the address on A1002 to 42 Maple Street, Springfield, IL 62701\".")
		}
		return orderIntent("orders", toolAddress, addr)
	case anyOf(l, "where", "track", "shipping", "shipped", "arrive", "deliver", "status"):
		return orderIntent("orders", toolTrack, map[string]any{})
	case anyOf(l, "order"):
		return orderIntent("orders", toolGet, map[string]any{})
	case len(t.notes) > 0:
		return say(answerFromNotes(t.notes))
	case anyOf(l, "hi", "hello", "hey", "help"):
		return say(capabilities())
	}
	return say("I'm running in scripted demo mode, so I only understand a few kinds of requests. " + capabilities())
}

// respond turns a tool result into a reply.
func respond(name string, r model.Block, t turnInfo) model.Response {
	if r.IsError {
		return say(explain(r.Content))
	}
	if strings.HasPrefix(r.Content, engine.PreviewMarker) {
		return say("I've put the details in the card above. Press Confirm to go ahead, or Cancel to leave everything as it is.")
	}
	switch name {
	case toolList:
		var res struct {
			Orders []struct {
				ID       string `json:"order_id"`
				PlacedOn string `json:"placed_on"`
				Status   string `json:"status"`
				Total    string `json:"total"`
				Items    string `json:"items"`
			} `json:"orders"`
		}
		_ = json.Unmarshal([]byte(r.Content), &res)
		if len(res.Orders) == 0 {
			return say("I don't see any orders on your account.")
		}
		var b strings.Builder
		b.WriteString("Here are your recent orders:\n")
		for _, o := range res.Orders {
			fmt.Fprintf(&b, "\n- %s, placed %s: %s, %s (%s)", o.ID, o.PlacedOn, o.Status, o.Total, o.Items)
		}
		b.WriteString("\n\nWhich order do you mean? Include its ID, e.g. A1002.")
		return say(b.String())
	case toolGet:
		var o struct {
			ID     string `json:"order_id"`
			Status string `json:"status"`
			Placed string `json:"placed_on"`
			Total  string `json:"total"`
			ShipTo string `json:"ship_to"`
			Items  []struct {
				Name string `json:"name"`
				Qty  int    `json:"qty"`
			} `json:"items"`
		}
		_ = json.Unmarshal([]byte(r.Content), &o)
		names := make([]string, 0, len(o.Items))
		for _, it := range o.Items {
			names = append(names, fmt.Sprintf("%d x %s", it.Qty, it.Name))
		}
		return say(fmt.Sprintf("Order %s (placed %s) is %s. Items: %s. Total: %s. Shipping to %s.", o.ID, o.Placed, o.Status, strings.Join(names, ", "), o.Total, o.ShipTo))
	case toolTrack:
		var tr struct {
			ID       string `json:"order_id"`
			Status   string `json:"status"`
			Carrier  string `json:"carrier"`
			Tracking string `json:"tracking_number"`
			Scan     string `json:"latest_scan"`
			ETA      string `json:"estimated_delivery"`
			Done     string `json:"delivered_on"`
		}
		_ = json.Unmarshal([]byte(r.Content), &tr)
		switch tr.Status {
		case "shipped":
			return say(fmt.Sprintf("Order %s is on its way with %s (tracking %s). Latest scan: %s Estimated delivery: %s.", tr.ID, tr.Carrier, tr.Tracking, tr.Scan, tr.ETA))
		case "delivered":
			return say(fmt.Sprintf("Order %s was delivered on %s (%s, tracking %s).", tr.ID, tr.Done, tr.Carrier, tr.Tracking))
		case "processing":
			return say(fmt.Sprintf("Order %s hasn't shipped yet. It's being packed at our warehouse and usually ships within 1-2 business days.", tr.ID))
		default:
			return say(fmt.Sprintf("Order %s is %s. %s", tr.ID, tr.Status, tr.Scan))
		}
	case toolTicket:
		var tk struct {
			ID string `json:"ticket_id"`
		}
		_ = json.Unmarshal([]byte(r.Content), &tk)
		return say(fmt.Sprintf("I've opened ticket %s for our support team. A person will reply within one business day (Monday to Friday, 9am-6pm Eastern).", tk.ID))
	}
	return say("Done. Anything else I can help with?")
}

func explain(reason string) string {
	l := strings.ToLower(reason)
	switch {
	case strings.Contains(l, "not signed in"):
		return "I can't look at orders until you sign in. Pick a customer in the \"Sign in as\" menu above, then ask me again. I can still answer general questions."
	case strings.Contains(l, "human support team"):
		return "That's something only our human support team can do, after an identity check. Just say \"talk to a human\" and I'll open a ticket for them."
	case strings.Contains(l, "waiting for the customer"):
		return "There's already a change waiting for you to confirm or cancel. Please finish that one first."
	}
	return "I couldn't do that. " + reason + " If you'd like, I can open a ticket so a person can take a look."
}

func answerFromNotes(notes []string) string {
	n := notes[0]
	if i := strings.Index(n, ": "); i >= 0 {
		n = n[i+2:]
	}
	return n
}

func capabilities() string {
	return "Try: \"Where is order A1003?\", \"Cancel order A1002\", \"Change the address on A1002 to 42 Maple Street, Springfield, IL 62701\", \"I want a refund for A1001, it arrived damaged\", \"What's your return policy?\" or \"Talk to a human\"."
}

func reason(l string) string {
	switch {
	case anyOf(l, "damaged", "broken", "cracked", "defective"):
		return "damaged"
	case anyOf(l, "not as described", "wrong item", "different"):
		return "not_as_described"
	case anyOf(l, "late", "took too long"):
		return "late_delivery"
	case anyOf(l, "changed my mind", "don't want", "dont want", "no longer"):
		return "changed_mind"
	}
	return "other"
}

func parseAddress(text string) (map[string]any, bool) {
	m := toRe.FindStringSubmatch(text)
	if m == nil {
		return nil, false
	}
	parts := strings.Split(strings.TrimRight(m[1], ". "), ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	if len(parts) < 3 {
		return nil, false
	}
	regionPostal := strings.Fields(parts[2])
	if len(regionPostal) < 2 {
		return nil, false
	}
	postal := strings.Join(regionPostal[1:], " ")
	country := "US"
	if len(parts) > 3 {
		switch strings.ToUpper(parts[3]) {
		case "CA", "CANADA":
			country = "CA"
		case "GB", "UK", "UNITED KINGDOM":
			country = "GB"
		}
	} else if regexp.MustCompile(`(?i)^[a-z]\d[a-z]`).MatchString(postal) {
		country = "CA"
	}
	return map[string]any{"line1": parts[0], "city": parts[1], "region": regionPostal[0], "postal_code": postal, "country": country}, true
}

func isQuestion(l string) bool {
	return strings.HasSuffix(strings.TrimSpace(l), "?") || anyOf(l, "how long", "what is", "what's", "whats", "do you", "policy", "how do", "can i", "when ")
}

func anyOf(s string, words ...string) bool {
	for _, w := range words {
		if len(w) <= 4 && !strings.Contains(w, " ") {
			// short words must match whole words ("hi" must not match "ship")
			for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r < 'a' || r > 'z' }) {
				if f == w {
					return true
				}
			}
			continue
		}
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

func toolResults(m model.Message) []model.Block {
	var out []model.Block
	for _, b := range m.Blocks {
		if b.Type == model.BlockToolResult {
			out = append(out, b)
		}
	}
	return out
}

func toolCall(msgs []model.Message, id string) (string, json.RawMessage) {
	for i := len(msgs) - 1; i >= 0; i-- {
		for _, b := range msgs[i].Blocks {
			if b.Type == model.BlockToolUse && b.ID == id {
				return b.Name, b.Input
			}
		}
	}
	return "", nil
}

var callSeq atomic.Int64

func use(name string, input any) model.Response {
	r := model.Use(fmt.Sprintf("toolu_demo_%d", callSeq.Add(1)), name, input)
	r.Model = "scripted-demo"
	return r
}

func say(text string) model.Response {
	r := model.Say(text)
	r.Model = "scripted-demo"
	return r
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
