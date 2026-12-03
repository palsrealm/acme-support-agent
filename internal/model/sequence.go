package model

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
)

// Sequence is a scripted provider for replay tests: it returns queued
// responses in order and records every request it received.
type Sequence struct {
	mu        sync.Mutex
	responses []Response
	Requests  []Request
}

// NewSequence queues responses.
func NewSequence(responses ...Response) *Sequence { return &Sequence{responses: responses} }

// Name implements Provider.
func (s *Sequence) Name() string { return "sequence" }

// Complete implements Provider.
func (s *Sequence) Complete(_ context.Context, req Request) (Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Requests = append(s.Requests, req)
	if len(s.responses) == 0 {
		return Response{}, fmt.Errorf("sequence: no response queued for call %d", len(s.Requests))
	}
	r := s.responses[0]
	s.responses = s.responses[1:]
	return r, nil
}

// Remaining reports how many responses are still queued.
func (s *Sequence) Remaining() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.responses)
}

// Say is a text-only assistant response.
func Say(text string) Response {
	return Response{StopReason: "end_turn", Message: Message{Role: RoleAssistant, Blocks: []Block{{Type: BlockText, Text: text}}}}
}

// Use is an assistant response that calls one tool.
func Use(id, name string, input any) Response {
	raw, _ := json.Marshal(input)
	return Response{StopReason: "tool_use", Message: Message{Role: RoleAssistant, Blocks: []Block{{Type: BlockToolUse, ID: id, Name: name, Input: raw}}}}
}
