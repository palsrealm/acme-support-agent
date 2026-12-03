// Package httpapi exposes the engine over HTTP. The same handler serves the Go
// server and, compiled to WebAssembly, the in-browser demo on GitHub Pages.
//
// Public routes (customer-facing):
//
//	GET  /v1/health
//	GET  /v1/demo                                   demo page bootstrap
//	POST /v1/conversations                          start
//	POST /v1/conversations/{id}/messages            send a message
//	POST /v1/conversations/{id}/actions/{aid}/confirm
//	POST /v1/conversations/{id}/actions/{aid}/cancel
//	GET  /v1/conversations/{id}/inspector           only with Options.PublicInspector
//
// Admin routes (Bearer token):
//
//	GET  /admin/conversations
//	GET  /admin/conversations/{id}
//	GET  /admin/tickets
//	GET  /admin/memory
package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strings"

	"github.com/palsrealm/acme-support-agent/internal/app"
	"github.com/palsrealm/acme-support-agent/internal/engine"
)

// SessionHeader carries the demo customer session.
const SessionHeader = "X-Acme-Session"

// Options configure the handler.
type Options struct {
	App *app.App
	// AdminToken guards /admin routes. Empty disables them.
	AdminToken string
	// PublicInspector exposes a conversation's internal events to its own
	// customer. Demo only: in production this belongs behind admin auth.
	PublicInspector bool
	// Web, if set, is served at /.
	Web fs.FS
	// Mode is shown on the demo page ("scripted" or "claude").
	Mode string
}

// New returns the HTTP handler.
func New(o Options) http.Handler {
	s := &server{o: o}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "provider": o.App.Engine.ProviderName()})
	})
	mux.HandleFunc("GET /v1/demo", s.demo)
	mux.HandleFunc("POST /v1/conversations", s.start)
	mux.HandleFunc("POST /v1/conversations/{id}/messages", s.message)
	mux.HandleFunc("POST /v1/conversations/{id}/actions/{aid}/confirm", s.confirm)
	mux.HandleFunc("POST /v1/conversations/{id}/actions/{aid}/cancel", s.cancel)
	mux.HandleFunc("GET /v1/conversations/{id}/inspector", s.inspector)
	mux.HandleFunc("GET /admin/conversations", s.admin(s.adminList))
	mux.HandleFunc("GET /admin/conversations/{id}", s.admin(s.adminConversation))
	mux.HandleFunc("GET /admin/tickets", s.admin(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"tickets": o.App.API.Tickets()})
	}))
	mux.HandleFunc("GET /admin/memory", s.admin(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"notes": o.App.Memory.Notes()})
	}))
	if o.Web != nil {
		mux.Handle("GET /", http.FileServerFS(o.Web))
	}
	return securityHeaders(mux)
}

type server struct{ o Options }

func (s *server) who(r *http.Request) engine.Identity {
	return s.o.App.Identity(r.Header.Get(SessionHeader))
}

func (s *server) demo(w http.ResponseWriter, _ *http.Request) {
	b := s.o.App.Config.Brand
	type customer struct {
		Name    string `json:"name"`
		Session string `json:"session"`
	}
	var customers []customer
	for _, c := range s.o.App.API.Customers() {
		customers = append(customers, customer{c.Name, c.Session})
	}
	writeJSON(w, 200, map[string]any{
		"company": b.CompanyName, "bot_name": b.BotName, "mode": s.o.Mode,
		"provider": s.o.App.Engine.ProviderName(), "personalities": b.Personalities,
		"customers": customers, "inspector": s.o.PublicInspector,
	})
}

func (s *server) start(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Personality string `json:"personality"`
	}
	if !readJSON(w, r, &in, true) {
		return
	}
	writeJSON(w, 201, s.o.App.Engine.Start(s.who(r), in.Personality))
}

func (s *server) message(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	if !readJSON(w, r, &in, false) {
		return
	}
	reply, err := s.o.App.Engine.SendMessage(r.Context(), r.PathValue("id"), s.who(r), in.Text)
	respond(w, reply, err)
}

func (s *server) confirm(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hash string `json:"hash"`
	}
	if !readJSON(w, r, &in, false) {
		return
	}
	reply, err := s.o.App.Engine.ConfirmAction(r.Context(), r.PathValue("id"), s.who(r), r.PathValue("aid"), in.Hash)
	respond(w, reply, err)
}

func (s *server) cancel(w http.ResponseWriter, r *http.Request) {
	reply, err := s.o.App.Engine.CancelAction(r.Context(), r.PathValue("id"), s.who(r), r.PathValue("aid"))
	respond(w, reply, err)
}

func (s *server) inspector(w http.ResponseWriter, r *http.Request) {
	if !s.o.PublicInspector {
		writeError(w, 404, "not_found", "inspector is disabled")
		return
	}
	who := s.who(r)
	c, err := s.o.App.Engine.Snapshot(r.PathValue("id"), &who)
	if err != nil {
		respond(w, nil, err)
		return
	}
	writeJSON(w, 200, map[string]any{"status": c.Status, "specialist": c.Specialist, "handoffs": c.Handoffs, "events": c.Events, "actions": c.Actions})
}

func (s *server) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if s.o.AdminToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.o.AdminToken)) != 1 {
			writeError(w, 401, "unauthorized", "admin token required")
			return
		}
		next(w, r)
	}
}

func (s *server) adminList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"conversations": s.o.App.Engine.List()})
}

func (s *server) adminConversation(w http.ResponseWriter, r *http.Request) {
	c, err := s.o.App.Engine.Snapshot(r.PathValue("id"), nil)
	if err != nil {
		respond(w, nil, err)
		return
	}
	writeJSON(w, 200, c)
}

// --- helpers ---

func respond(w http.ResponseWriter, v any, err error) {
	if err != nil {
		var ee *engine.Error
		if errors.As(err, &ee) {
			writeError(w, ee.Status, ee.Code, ee.Msg)
			return
		}
		writeError(w, 500, "internal", "internal error")
		return
	}
	writeJSON(w, 200, v)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any, optional bool) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		writeError(w, 413, "too_large", "request body too large")
		return false
	}
	if optional && len(strings.TrimSpace(string(body))) == 0 {
		return true
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, 400, "bad_json", "invalid JSON body")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}
