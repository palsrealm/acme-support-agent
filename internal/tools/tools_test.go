package tools

import (
	"encoding/json"
	"strings"
	"testing"
)

func f(v float64) *float64 { return &v }
func n(v int) *int         { return &v }
func no() *bool            { b := false; return &b }

func obj(props map[string]*Schema, required ...string) *Schema {
	return &Schema{Type: "object", Properties: props, Required: required, AdditionalProperties: no()}
}

func TestSchemaValidation(t *testing.T) {
	s := obj(map[string]*Schema{
		"order_id": {Type: "string", Pattern: "^[A-Z][0-9]{4}$"},
		"amount":   {Type: "number", Minimum: f(0.01)},
		"reason":   {Type: "string", Enum: []string{"damaged", "other"}},
		"note":     {Type: "string", MaxLength: n(5)},
	}, "order_id")
	cases := []struct {
		in   string
		want string // substring of the error, "" for valid
	}{
		{`{"order_id":"A1001"}`, ""},
		{`{}`, "required"},
		{`{"order_id":"a1001"}`, "invalid format"},
		{`{"order_id":"A1001","amount":0}`, "at least"},
		{`{"order_id":"A1001","amount":"5"}`, "must be a number"},
		{`{"order_id":"A1001","reason":"because"}`, "one of"},
		{`{"order_id":"A1001","note":"too long"}`, "at most"},
		{`{"order_id":"A1001","customer_id":"cust_sam"}`, "not an accepted field"},
	}
	for _, c := range cases {
		var v map[string]any
		_ = json.Unmarshal([]byte(c.in), &v)
		err := s.Validate(v)
		if c.want == "" && err != nil {
			t.Errorf("%s: unexpected %v", c.in, err)
		}
		if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: want error containing %q, got %v", c.in, c.want, err)
		}
	}
}

func TestRegistryEnforcesTheRiskLadder(t *testing.T) {
	base := func() Definition {
		return Definition{ID: "x.y.z", Description: "d", RiskLevel: RiskSensitiveWrite, Confirmation: "required",
			AuthMode: "user", AllowedSpecialists: []string{"a"}, InputSchema: obj(nil)}
	}
	mutations := map[string]func(*Definition){
		"sensitive write without confirmation": func(d *Definition) { d.Confirmation = "none" },
		"read with confirmation":               func(d *Definition) { d.RiskLevel = RiskRead },
		"unknown specialist":                   func(d *Definition) { d.AllowedSpecialists = []string{"nobody"} },
		"open schema":                          func(d *Definition) { d.InputSchema.AdditionalProperties = nil },
		"bad auth mode":                        func(d *Definition) { d.AuthMode = "admin" },
	}
	if _, err := NewRegistry([]Definition{base()}, []string{"a"}); err != nil {
		t.Fatalf("base should be valid: %v", err)
	}
	for name, mutate := range mutations {
		d := base()
		mutate(&d)
		if _, err := NewRegistry([]Definition{d}, []string{"a"}); err == nil {
			t.Errorf("%s: want a config error", name)
		}
	}
}

func TestAPINameRoundTrip(t *testing.T) {
	r, err := NewRegistry([]Definition{{ID: "acme.orders.get", Description: "d", RiskLevel: RiskRead, Confirmation: "none",
		AuthMode: "user", AllowedSpecialists: []string{"a"}, InputSchema: obj(nil)}}, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := r.ResolveName(APIName("acme.orders.get")); !ok || id != "acme.orders.get" {
		t.Fatalf("got %q %v", id, ok)
	}
}
