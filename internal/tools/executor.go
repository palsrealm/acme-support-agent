package tools

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/palsrealm/acme-support-agent/internal/acmeapi"
)

// Call is an allowed tool request, ready to run. CustomerID comes from the
// session, never from model input, so the model cannot act on another account.
type Call struct {
	ToolID     string
	Input      map[string]any
	CustomerID string
}

// Result is what a tool produced.
type Result struct {
	Data    any             // returned to the model as the tool_result
	Summary string          // one customer-facing line, used after confirmations
	Ticket  *acmeapi.Ticket // set when a ticket was opened
}

// Executor runs tool calls. Writes that need confirmation run in two steps:
// Preview (no side effects) when the model asks, Execute after the customer confirms.
type Executor interface {
	Preview(ctx context.Context, call Call) (acmeapi.Preview, error)
	Execute(ctx context.Context, call Call, idempotencyKey string) (Result, error)
}

// AcmeExecutor runs tools against the fake Acme backend. It translates
// semantic inputs (dollars, reason names) into backend values in code.
type AcmeExecutor struct{ API *acmeapi.API }

// Preview implements Executor.
func (e AcmeExecutor) Preview(_ context.Context, c Call) (acmeapi.Preview, error) {
	switch c.ToolID {
	case "acme.orders.update_address":
		return e.API.PreviewAddressChange(c.CustomerID, str(c.Input, "order_id"), address(c.Input))
	case "acme.orders.cancel":
		return e.API.PreviewCancel(c.CustomerID, str(c.Input, "order_id"))
	case "acme.refunds.request":
		return e.API.PreviewRefund(c.CustomerID, str(c.Input, "order_id"), cents(c.Input, "amount"), str(c.Input, "reason"))
	}
	return acmeapi.Preview{}, fmt.Errorf("tool %s has no preview", c.ToolID)
}

// Execute implements Executor.
func (e AcmeExecutor) Execute(_ context.Context, c Call, key string) (Result, error) {
	id := str(c.Input, "order_id")
	switch c.ToolID {
	case "acme.orders.list":
		orders := e.API.ListOrders(c.CustomerID)
		return Result{Data: map[string]any{"orders": orders, "count": len(orders)}}, nil
	case "acme.orders.get":
		v, err := e.API.GetOrder(c.CustomerID, id)
		return Result{Data: v}, err
	case "acme.shipping.track":
		t, err := e.API.Track(c.CustomerID, id)
		return Result{Data: t}, err
	case "acme.orders.update_address":
		v, err := e.API.ChangeAddress(c.CustomerID, id, address(c.Input), key)
		return Result{Data: v, Summary: fmt.Sprintf("Order %s will now ship to %s.", v.ID, v.ShipTo)}, err
	case "acme.orders.cancel":
		v, err := e.API.Cancel(c.CustomerID, id, key)
		return Result{Data: v, Summary: fmt.Sprintf("Order %s is cancelled. %s goes back to the original payment method within 5-7 business days.", v.ID, v.Total)}, err
	case "acme.refunds.request":
		r, err := e.API.Refund(c.CustomerID, id, cents(c.Input, "amount"), str(c.Input, "reason"), key)
		return Result{Data: r, Summary: fmt.Sprintf("Refund %s of %s for order %s is on its way. It shows up within 5-7 business days.", r.ID, r.Amount, strings.ToUpper(id))}, err
	case "acme.support.create_ticket":
		t := e.API.CreateTicket(c.CustomerID, str(c.Input, "subject"), str(c.Input, "summary"), str(c.Input, "priority"), key)
		return Result{Data: map[string]any{"ticket_id": t.ID, "status": "open", "response_time": "within one business day"}, Summary: "Ticket " + t.ID + " is open.", Ticket: &t}, nil
	}
	return Result{}, fmt.Errorf("no executor for tool %s", c.ToolID)
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return strings.TrimSpace(s)
}

func cents(m map[string]any, k string) int64 {
	f, ok := m[k].(float64)
	if !ok {
		return 0
	}
	return int64(math.Round(f * 100))
}

func address(m map[string]any) acmeapi.Address {
	return acmeapi.Address{Line1: str(m, "line1"), Line2: str(m, "line2"), City: str(m, "city"),
		Region: str(m, "region"), PostalCode: str(m, "postal_code"), Country: str(m, "country")}
}
