package engine

import (
	"sync"
	"time"

	"github.com/palsrealm/acme-support-agent/internal/model"
)

// Conversation status.
const (
	StatusActive                 = "active"
	StatusWaitingForConfirmation = "waiting_for_confirmation"
)

// Action status.
const (
	ActionPending    = "pending"
	ActionConfirmed  = "confirmed"
	ActionCancelled  = "cancelled"
	ActionExpired    = "expired"
	ActionFailed     = "failed"
	ActionSuperseded = "superseded"
)

// Identity is who is talking, resolved from the session by the caller. An
// empty CustomerID means a signed-out visitor.
type Identity struct {
	CustomerID string
	Name       string
}

// Event is one entry in a conversation's audit log. The inspector and evals
// read events, never the prose of replies.
type Event struct {
	Seq  int            `json:"seq"`
	At   time.Time      `json:"at"`
	Type string         `json:"type"`
	Data map[string]any `json:"data,omitempty"`
}

// Action is a write waiting for, or past, the customer's decision.
type Action struct {
	ID             string         `json:"id"`
	ToolID         string         `json:"tool_id"`
	Risk           string         `json:"risk"`
	Title          string         `json:"title"`
	Lines          []string       `json:"lines"`
	Input          map[string]any `json:"input"`
	Target         map[string]any `json:"target"`
	Hash           string         `json:"hash"`
	IdempotencyKey string         `json:"idempotency_key"`
	Status         string         `json:"status"`
	CreatedAt      time.Time      `json:"created_at"`
	ExpiresAt      time.Time      `json:"expires_at"`
	Result         any            `json:"result,omitempty"`
	Error          string         `json:"error,omitempty"`
}

// Conversation is the full server-side state of one chat.
type Conversation struct {
	mu sync.Mutex

	ID           string          `json:"id"`
	CustomerID   string          `json:"customer_id,omitempty"`
	CustomerName string          `json:"customer_name,omitempty"`
	Personality  string          `json:"personality"`
	Specialist   string          `json:"specialist"`
	Status       string          `json:"status"`
	Handoffs     int             `json:"handoffs"`
	History      []model.Message `json:"history"`
	Events       []Event         `json:"events"`
	Actions      []*Action       `json:"actions"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

func (c *Conversation) pending() *Action {
	for _, a := range c.Actions {
		if a.Status == ActionPending {
			return a
		}
	}
	return nil
}

func (c *Conversation) action(id string) *Action {
	for _, a := range c.Actions {
		if a.ID == id {
			return a
		}
	}
	return nil
}

// Part is one piece of a public reply. Internal blocks (tool calls, tool
// results, staff notes) never appear here.
type Part struct {
	Type       string      `json:"type"` // text | action_preview | action_result | ticket | handoff | notice
	Text       string      `json:"text,omitempty"`
	Action     *ActionView `json:"action,omitempty"`
	Ticket     *TicketView `json:"ticket,omitempty"`
	Specialist string      `json:"specialist,omitempty"`
}

// ActionView is the customer-facing shape of an Action.
type ActionView struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Lines     []string  `json:"lines"`
	Risk      string    `json:"risk"`
	Hash      string    `json:"hash"`
	Status    string    `json:"status"`
	ExpiresAt time.Time `json:"expires_at"`
}

// TicketView is the customer-facing shape of a ticket.
type TicketView struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
}

// Reply is the public response to a turn.
type Reply struct {
	ConversationID string `json:"conversation_id"`
	Status         string `json:"status"`
	Specialist     string `json:"specialist"`
	Parts          []Part `json:"parts"`
}

func viewOf(a *Action) *ActionView {
	return &ActionView{ID: a.ID, Title: a.Title, Lines: a.Lines, Risk: a.Risk, Hash: a.Hash, Status: a.Status, ExpiresAt: a.ExpiresAt}
}

// Error is an engine error with an HTTP-ish status.
type Error struct {
	Status int
	Code   string
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

var (
	errNotFound = &Error{404, "not_found", "conversation or action not found"}
)

func errConflict(msg string) error { return &Error{409, "conflict", msg} }
func errGone(msg string) error     { return &Error{410, "expired", msg} }
func errBad(msg string) error      { return &Error{400, "bad_request", msg} }
