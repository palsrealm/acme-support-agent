package acmeapi_test

import (
	"testing"
	"time"

	acmesupport "github.com/palsrealm/acme-support-agent"
	"github.com/palsrealm/acme-support-agent/internal/acmeapi"
)

func load(t *testing.T) *acmeapi.API {
	t.Helper()
	now := time.Date(2026, 3, 10, 15, 0, 0, 0, time.UTC)
	a, err := acmeapi.LoadSeed(acmesupport.Brand, "data/seed.json", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func code(err error) string {
	if e, ok := err.(*acmeapi.Error); ok {
		return e.Code
	}
	return ""
}

func TestOrdersAreScopedToTheirOwner(t *testing.T) {
	a := load(t)
	if _, err := a.GetOrder("cust_sam", "A1001"); code(err) != "order_not_found" {
		t.Fatalf("another customer's order must look missing, got %v", err)
	}
	if _, err := a.GetOrder("", "A1001"); code(err) != "order_not_found" {
		t.Fatal("no customer, no order")
	}
}

func TestRefundRules(t *testing.T) {
	a := load(t)
	if _, err := a.PreviewRefund("cust_sam", "A2001", 0, "other"); code(err) != "outside_window" {
		t.Fatalf("A2001 is past 30 days: %v", err)
	}
	if _, err := a.PreviewRefund("cust_jordan", "A1002", 0, "other"); code(err) != "not_delivered" {
		t.Fatalf("A1002 is not delivered: %v", err)
	}
	if _, err := a.PreviewRefund("cust_jordan", "A1001", 500000, "other"); code(err) != "amount_too_high" {
		t.Fatalf("refund above the total must fail: %v", err)
	}
	if _, err := a.Refund("cust_jordan", "A1001", 2900, "damaged", "k1"); err != nil {
		t.Fatal(err)
	}
	pv, err := a.PreviewRefund("cust_jordan", "A1001", 0, "damaged")
	if err != nil || pv.Target["amount_cents"] != int64(10000) {
		t.Fatalf("full refund should be the remaining $100.00, got %v %v", pv.Target, err)
	}
}

func TestWritesAreIdempotent(t *testing.T) {
	a := load(t)
	r1, err := a.Refund("cust_jordan", "A1001", 1000, "damaged", "same-key")
	if err != nil {
		t.Fatal(err)
	}
	r2, _ := a.Refund("cust_jordan", "A1001", 1000, "damaged", "same-key")
	if r1.ID != r2.ID {
		t.Fatal("a retried refund with the same key must not refund twice")
	}
	o, _ := a.GetOrder("cust_jordan", "A1001")
	if o.Refunded != "$10.00" {
		t.Fatalf("refunded %s, want $10.00", o.Refunded)
	}
}

func TestShippedOrdersCannotBeCancelledOrRedirected(t *testing.T) {
	a := load(t)
	if _, err := a.PreviewCancel("cust_jordan", "A1003"); code(err) != "already_shipped" {
		t.Fatalf("got %v", err)
	}
	if _, err := a.PreviewAddressChange("cust_jordan", "A1003", acmeapi.Address{}); code(err) != "already_shipped" {
		t.Fatalf("got %v", err)
	}
}
