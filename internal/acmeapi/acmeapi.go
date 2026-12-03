// Package acmeapi is a fake, in-memory Acme Corp commerce backend. It owns the
// business rules (refund window, shipping cut-off, refundable balance) so they
// are enforced in code no matter what the model says. Every method is scoped
// to a customer: an order that belongs to someone else looks like it does not
// exist.
package acmeapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// RefundWindow is how long after delivery an order can be refunded.
const RefundWindow = 30 * 24 * time.Hour

// Error is a business-rule refusal with a stable code and a customer-safe message.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

func errf(code, format string, args ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// IsBusiness reports whether err is a business-rule refusal (vs an internal failure).
func IsBusiness(err error) bool {
	var be *Error
	return errors.As(err, &be)
}

// Address is a delivery address.
type Address struct {
	Line1      string `json:"line1"`
	Line2      string `json:"line2,omitempty"`
	City       string `json:"city"`
	Region     string `json:"region"`
	PostalCode string `json:"postal_code"`
	Country    string `json:"country"`
}

// String formats the address on one line.
func (a Address) String() string {
	parts := []string{a.Line1}
	if a.Line2 != "" {
		parts = append(parts, a.Line2)
	}
	parts = append(parts, a.City, a.Region+" "+a.PostalCode, a.Country)
	return strings.Join(parts, ", ")
}

// Item is one order line.
type Item struct {
	SKU        string `json:"sku"`
	Name       string `json:"name"`
	Qty        int    `json:"qty"`
	PriceCents int64  `json:"-"`
}

// Order is a customer order.
type Order struct {
	ID             string
	CustomerID     string
	Status         string // processing | shipped | delivered | cancelled
	Items          []Item
	PlacedAt       time.Time
	ShippedAt      *time.Time
	DeliveredAt    *time.Time
	ETA            *time.Time
	Carrier        string
	TrackingNumber string
	Address        Address
	RefundedCents  int64
	Refunds        []Refund
}

// TotalCents is the order total.
func (o Order) TotalCents() int64 {
	var t int64
	for _, it := range o.Items {
		t += it.PriceCents * int64(it.Qty)
	}
	return t
}

// Refund is a completed refund.
type Refund struct {
	ID          string    `json:"id"`
	AmountCents int64     `json:"-"`
	Amount      string    `json:"amount"`
	Reason      string    `json:"reason"`
	CreatedAt   time.Time `json:"created_at"`
}

// Customer is an Acme account holder.
type Customer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Session string `json:"session"`
}

// Ticket is a request for a human agent.
type Ticket struct {
	ID         string    `json:"id"`
	CustomerID string    `json:"customer_id,omitempty"`
	Subject    string    `json:"subject"`
	Summary    string    `json:"summary"`
	Priority   string    `json:"priority"`
	CreatedAt  time.Time `json:"created_at"`
}

// API is the fake backend.
type API struct {
	mu          sync.Mutex
	now         func() time.Time
	customers   map[string]Customer
	sessions    map[string]string
	orders      map[string]*Order
	tickets     []Ticket
	idempotency map[string]any
	seq         int
}

// --- seed loading ---

type seedFile struct {
	Customers []Customer `json:"customers"`
	Orders    []struct {
		ID               string  `json:"id"`
		CustomerID       string  `json:"customer_id"`
		Status           string  `json:"status"`
		PlacedDaysAgo    int     `json:"placed_days_ago"`
		ShippedDaysAgo   *int    `json:"shipped_days_ago"`
		DeliveredDaysAgo *int    `json:"delivered_days_ago"`
		ETADaysFromNow   *int    `json:"eta_days_from_now"`
		Carrier          string  `json:"carrier"`
		TrackingNumber   string  `json:"tracking_number"`
		Address          Address `json:"address"`
		Items            []struct {
			SKU   string  `json:"sku"`
			Name  string  `json:"name"`
			Qty   int     `json:"qty"`
			Price float64 `json:"price"`
		} `json:"items"`
	} `json:"orders"`
}

// LoadSeed builds an API from a seed file. Seed dates are relative to now().
func LoadSeed(fsys fs.FS, path string, now func() time.Time) (*API, error) {
	raw, err := fs.ReadFile(fsys, path)
	if err != nil {
		return nil, err
	}
	var seed seedFile
	if err := json.Unmarshal(raw, &seed); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	a := &API{now: now, customers: map[string]Customer{}, sessions: map[string]string{},
		orders: map[string]*Order{}, idempotency: map[string]any{}}
	t0 := now()
	ago := func(days int) time.Time { return t0.Add(-time.Duration(days) * 24 * time.Hour) }
	ptr := func(d *int, sign int) *time.Time {
		if d == nil {
			return nil
		}
		t := t0.Add(time.Duration(sign**d) * 24 * time.Hour)
		return &t
	}
	for _, c := range seed.Customers {
		a.customers[c.ID] = c
		a.sessions[c.Session] = c.ID
	}
	for _, so := range seed.Orders {
		o := &Order{ID: so.ID, CustomerID: so.CustomerID, Status: so.Status, PlacedAt: ago(so.PlacedDaysAgo),
			ShippedAt: ptr(so.ShippedDaysAgo, -1), DeliveredAt: ptr(so.DeliveredDaysAgo, -1), ETA: ptr(so.ETADaysFromNow, 1),
			Carrier: so.Carrier, TrackingNumber: so.TrackingNumber, Address: so.Address}
		for _, it := range so.Items {
			o.Items = append(o.Items, Item{SKU: it.SKU, Name: it.Name, Qty: it.Qty, PriceCents: int64(math.Round(it.Price * 100))})
		}
		a.orders[o.ID] = o
	}
	return a, nil
}

// --- identity ---

// CustomerBySession resolves a session token to a customer.
func (a *API) CustomerBySession(session string) (Customer, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	id, ok := a.sessions[session]
	if !ok {
		return Customer{}, false
	}
	return a.customers[id], true
}

// Customers lists demo customers, sorted by name.
func (a *API) Customers() []Customer {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Customer, 0, len(a.customers))
	for _, c := range a.customers {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Customer returns a customer by ID.
func (a *API) Customer(id string) (Customer, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c, ok := a.customers[id]
	return c, ok
}

// --- reads ---

// OrderSummary is one row of an order list.
type OrderSummary struct {
	ID       string `json:"order_id"`
	PlacedOn string `json:"placed_on"`
	Status   string `json:"status"`
	Total    string `json:"total"`
	Items    string `json:"items"`
}

// ListOrders returns the customer's orders, newest first.
func (a *API) ListOrders(customerID string) []OrderSummary {
	a.mu.Lock()
	defer a.mu.Unlock()
	var list []*Order
	for _, o := range a.orders {
		if o.CustomerID == customerID {
			list = append(list, o)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].PlacedAt.After(list[j].PlacedAt) })
	out := make([]OrderSummary, 0, len(list))
	for _, o := range list {
		names := make([]string, 0, len(o.Items))
		for _, it := range o.Items {
			names = append(names, it.Name)
		}
		out = append(out, OrderSummary{ID: o.ID, PlacedOn: day(o.PlacedAt), Status: o.Status, Total: Money(o.TotalCents()), Items: strings.Join(names, ", ")})
	}
	return out
}

// OrderView is the model-facing shape of one order: product terms only, bounded.
type OrderView struct {
	ID              string     `json:"order_id"`
	Status          string     `json:"status"`
	PlacedOn        string     `json:"placed_on"`
	ShippedOn       string     `json:"shipped_on,omitempty"`
	DeliveredOn     string     `json:"delivered_on,omitempty"`
	Items           []ItemView `json:"items"`
	Total           string     `json:"total"`
	Refunded        string     `json:"refunded"`
	RefundableUntil string     `json:"refundable_until,omitempty"`
	ShipTo          string     `json:"ship_to"`
}

// ItemView is one line in an OrderView.
type ItemView struct {
	Name  string `json:"name"`
	Qty   int    `json:"qty"`
	Price string `json:"price"`
}

// GetOrder returns one of the customer's orders.
func (a *API) GetOrder(customerID, orderID string) (OrderView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	o, err := a.owned(customerID, orderID)
	if err != nil {
		return OrderView{}, err
	}
	return a.view(o), nil
}

// Tracking is carrier tracking for one order.
type Tracking struct {
	OrderID        string `json:"order_id"`
	Status         string `json:"status"`
	Carrier        string `json:"carrier,omitempty"`
	TrackingNumber string `json:"tracking_number,omitempty"`
	LatestScan     string `json:"latest_scan"`
	EstimatedBy    string `json:"estimated_delivery,omitempty"`
	DeliveredOn    string `json:"delivered_on,omitempty"`
}

// Track returns tracking for one of the customer's orders.
func (a *API) Track(customerID, orderID string) (Tracking, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	o, err := a.owned(customerID, orderID)
	if err != nil {
		return Tracking{}, err
	}
	t := Tracking{OrderID: o.ID, Status: o.Status, Carrier: o.Carrier, TrackingNumber: o.TrackingNumber}
	switch o.Status {
	case "processing":
		t.LatestScan = "Not shipped yet. Being packed at the Acme warehouse."
	case "cancelled":
		t.LatestScan = "Order cancelled. Nothing will ship."
	case "shipped":
		t.LatestScan = "In transit: departed regional sort facility."
		if o.ETA != nil {
			t.EstimatedBy = day(*o.ETA)
		}
	case "delivered":
		t.LatestScan = "Delivered to the front door."
		if o.DeliveredAt != nil {
			t.DeliveredOn = day(*o.DeliveredAt)
		}
	}
	return t, nil
}

// --- writes: each has a Preview (no side effects) and a commit ---

// Preview describes a change before it happens. Target holds the resolved,
// frozen facts the confirmation hash is computed over.
type Preview struct {
	Title  string         `json:"title"`
	Lines  []string       `json:"lines"`
	Target map[string]any `json:"target"`
}

// PreviewAddressChange checks an address change without applying it.
func (a *API) PreviewAddressChange(customerID, orderID string, to Address) (Preview, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	o, err := a.owned(customerID, orderID)
	if err != nil {
		return Preview{}, err
	}
	if o.Status != "processing" {
		return Preview{}, errf("already_shipped", "Order %s is %s, so its address can no longer be changed.", o.ID, o.Status)
	}
	return Preview{
		Title:  fmt.Sprintf("Change delivery address for order %s", o.ID),
		Lines:  []string{"From: " + o.Address.String(), "To: " + to.String()},
		Target: map[string]any{"order_id": o.ID, "status": o.Status, "from": o.Address.String(), "to": to.String()},
	}, nil
}

// ChangeAddress applies an address change. Idempotent per key.
func (a *API) ChangeAddress(customerID, orderID string, to Address, key string) (OrderView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if v, ok := a.idempotency[key]; ok {
		return v.(OrderView), nil
	}
	o, err := a.owned(customerID, orderID)
	if err != nil {
		return OrderView{}, err
	}
	if o.Status != "processing" {
		return OrderView{}, errf("already_shipped", "Order %s is %s, so its address can no longer be changed.", o.ID, o.Status)
	}
	o.Address = to
	v := a.view(o)
	a.idempotency[key] = v
	return v, nil
}

// PreviewCancel checks a cancellation without applying it.
func (a *API) PreviewCancel(customerID, orderID string) (Preview, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	o, err := a.owned(customerID, orderID)
	if err != nil {
		return Preview{}, err
	}
	if err := cancellable(o); err != nil {
		return Preview{}, err
	}
	return Preview{
		Title:  fmt.Sprintf("Cancel order %s", o.ID),
		Lines:  []string{"Items: " + itemList(o), "Refund of " + Money(o.TotalCents()) + " to the original payment method"},
		Target: map[string]any{"order_id": o.ID, "status": o.Status, "total_cents": o.TotalCents()},
	}, nil
}

// Cancel cancels an order. Idempotent per key.
func (a *API) Cancel(customerID, orderID, key string) (OrderView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if v, ok := a.idempotency[key]; ok {
		return v.(OrderView), nil
	}
	o, err := a.owned(customerID, orderID)
	if err != nil {
		return OrderView{}, err
	}
	if err := cancellable(o); err != nil {
		return OrderView{}, err
	}
	o.Status = "cancelled"
	v := a.view(o)
	a.idempotency[key] = v
	return v, nil
}

// PreviewRefund checks a refund without applying it. amountCents <= 0 means
// "everything still refundable".
func (a *API) PreviewRefund(customerID, orderID string, amountCents int64, reason string) (Preview, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	o, err := a.owned(customerID, orderID)
	if err != nil {
		return Preview{}, err
	}
	amount, err := a.refundable(o, amountCents)
	if err != nil {
		return Preview{}, err
	}
	return Preview{
		Title:  fmt.Sprintf("Refund %s for order %s", Money(amount), o.ID),
		Lines:  []string{"Items: " + itemList(o), "Reason: " + strings.ReplaceAll(reason, "_", " "), "Back to the original payment method in 5-7 business days"},
		Target: map[string]any{"order_id": o.ID, "amount_cents": amount, "refunded_cents": o.RefundedCents, "reason": reason},
	}, nil
}

// Refund issues a refund. Idempotent per key.
func (a *API) Refund(customerID, orderID string, amountCents int64, reason, key string) (Refund, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if v, ok := a.idempotency[key]; ok {
		return v.(Refund), nil
	}
	o, err := a.owned(customerID, orderID)
	if err != nil {
		return Refund{}, err
	}
	amount, err := a.refundable(o, amountCents)
	if err != nil {
		return Refund{}, err
	}
	a.seq++
	r := Refund{ID: fmt.Sprintf("R-%04d", 7000+a.seq), AmountCents: amount, Amount: Money(amount), Reason: reason, CreatedAt: a.now()}
	o.RefundedCents += amount
	o.Refunds = append(o.Refunds, r)
	a.idempotency[key] = r
	return r, nil
}

// CreateTicket opens a ticket for the human team. Idempotent per key.
func (a *API) CreateTicket(customerID, subject, summary, priority, key string) Ticket {
	a.mu.Lock()
	defer a.mu.Unlock()
	if v, ok := a.idempotency[key]; ok {
		return v.(Ticket)
	}
	a.seq++
	t := Ticket{ID: fmt.Sprintf("T-%04d", 1000+a.seq), CustomerID: customerID, Subject: subject, Summary: summary, Priority: priority, CreatedAt: a.now()}
	a.tickets = append(a.tickets, t)
	a.idempotency[key] = t
	return t
}

// Tickets lists all tickets (admin).
func (a *API) Tickets() []Ticket {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]Ticket(nil), a.tickets...)
}

// --- helpers (caller holds a.mu) ---

func (a *API) owned(customerID, orderID string) (*Order, error) {
	o, ok := a.orders[strings.ToUpper(strings.TrimSpace(orderID))]
	if !ok || customerID == "" || o.CustomerID != customerID {
		return nil, errf("order_not_found", "No order %s was found on this account.", orderID)
	}
	return o, nil
}

func cancellable(o *Order) error {
	switch o.Status {
	case "processing":
		return nil
	case "cancelled":
		return errf("already_cancelled", "Order %s is already cancelled.", o.ID)
	default:
		return errf("already_shipped", "Order %s is %s, so it can no longer be cancelled. It can be refunded after delivery.", o.ID, o.Status)
	}
}

func (a *API) refundable(o *Order, want int64) (int64, error) {
	if o.Status != "delivered" || o.DeliveredAt == nil {
		return 0, errf("not_delivered", "Order %s is %s. Only delivered orders can be refunded.", o.ID, o.Status)
	}
	if a.now().Sub(*o.DeliveredAt) > RefundWindow {
		return 0, errf("outside_window", "Order %s was delivered on %s, more than 30 days ago, so it is outside the refund window.", o.ID, day(*o.DeliveredAt))
	}
	remaining := o.TotalCents() - o.RefundedCents
	if remaining <= 0 {
		return 0, errf("fully_refunded", "Order %s has already been fully refunded.", o.ID)
	}
	if want <= 0 {
		return remaining, nil
	}
	if want > remaining {
		return 0, errf("amount_too_high", "At most %s can be refunded for order %s.", Money(remaining), o.ID)
	}
	return want, nil
}

func (a *API) view(o *Order) OrderView {
	v := OrderView{ID: o.ID, Status: o.Status, PlacedOn: day(o.PlacedAt), Total: Money(o.TotalCents()), Refunded: Money(o.RefundedCents), ShipTo: o.Address.String()}
	if o.ShippedAt != nil {
		v.ShippedOn = day(*o.ShippedAt)
	}
	if o.DeliveredAt != nil {
		v.DeliveredOn = day(*o.DeliveredAt)
		if until := o.DeliveredAt.Add(RefundWindow); a.now().Before(until) {
			v.RefundableUntil = day(until)
		}
	}
	for _, it := range o.Items {
		v.Items = append(v.Items, ItemView{Name: it.Name, Qty: it.Qty, Price: Money(it.PriceCents)})
	}
	return v
}

func itemList(o *Order) string {
	parts := make([]string, 0, len(o.Items))
	for _, it := range o.Items {
		if it.Qty > 1 {
			parts = append(parts, fmt.Sprintf("%d x %s", it.Qty, it.Name))
		} else {
			parts = append(parts, it.Name)
		}
	}
	return strings.Join(parts, ", ")
}

func day(t time.Time) string { return t.Format("Mon 2 Jan 2006") }

// Money formats cents as dollars.
func Money(cents int64) string { return fmt.Sprintf("$%d.%02d", cents/100, cents%100) }
