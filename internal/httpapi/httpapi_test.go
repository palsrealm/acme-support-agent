package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	acmesupport "github.com/palsrealm/acme-support-agent"
	"github.com/palsrealm/acme-support-agent/internal/app"
	"github.com/palsrealm/acme-support-agent/internal/httpapi"
	"github.com/palsrealm/acme-support-agent/internal/model/demo"
)

func server(t *testing.T, inspector bool) http.Handler {
	t.Helper()
	a, err := app.Build(app.Options{FS: acmesupport.Brand, Provider: demo.Model{}})
	if err != nil {
		t.Fatal(err)
	}
	return httpapi.New(httpapi.Options{App: a, AdminToken: "test-admin-token", PublicInspector: inspector, Mode: "scripted"})
}

func call(t *testing.T, h http.Handler, method, path, session, body string, hdr ...string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set(httpapi.SessionHeader, session)
	if len(hdr) == 2 {
		req.Header.Set(hdr[0], hdr[1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestConfirmFlowOverHTTP(t *testing.T) {
	h := server(t, true)
	code, start := call(t, h, "POST", "/v1/conversations", "demo-jordan", `{}`)
	if code != 201 {
		t.Fatalf("start: %d", code)
	}
	conv := start["conversation_id"].(string)
	_, reply := call(t, h, "POST", "/v1/conversations/"+conv+"/messages", "demo-jordan", `{"text":"Cancel order A1002"}`)
	var action map[string]any
	for _, p := range reply["parts"].([]any) {
		if pm := p.(map[string]any); pm["type"] == "action_preview" {
			action = pm["action"].(map[string]any)
		}
	}
	if action == nil {
		t.Fatalf("no preview: %v", reply)
	}
	confirm := "/v1/conversations/" + conv + "/actions/" + action["id"].(string) + "/confirm"
	if code, _ := call(t, h, "POST", confirm, "demo-sam", `{"hash":"`+action["hash"].(string)+`"}`); code != 404 {
		t.Fatalf("another session must not confirm: %d", code)
	}
	if code, _ := call(t, h, "POST", confirm, "demo-jordan", `{"hash":"`+action["hash"].(string)+`"}`); code != 200 {
		t.Fatalf("confirm: %d", code)
	}
	code, insp := call(t, h, "GET", "/v1/conversations/"+conv+"/inspector", "demo-jordan", "")
	if code != 200 || len(insp["events"].([]any)) == 0 {
		t.Fatalf("inspector: %d %v", code, insp)
	}
}

func TestPublicResponsesHideInternals(t *testing.T) {
	h := server(t, false)
	_, start := call(t, h, "POST", "/v1/conversations", "demo-jordan", ``)
	conv := start["conversation_id"].(string)
	req := httptest.NewRequest("POST", "/v1/conversations/"+conv+"/messages", strings.NewReader(`{"text":"Where is order A1003?"}`))
	req.Header.Set(httpapi.SessionHeader, "demo-jordan")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	for _, leak := range []string{"tool_use", "tool_result", "acme_shipping_track", "Staff notes", "PREVIEW_SHOWN"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("public reply leaks %q", leak)
		}
	}
	if code, _ := call(t, h, "GET", "/v1/conversations/"+conv+"/inspector", "demo-jordan", ""); code != 404 {
		t.Fatalf("inspector should be off: %d", code)
	}
}

func TestAdminRequiresToken(t *testing.T) {
	h := server(t, false)
	if code, _ := call(t, h, "GET", "/admin/conversations", "", ""); code != 401 {
		t.Fatalf("no token: %d", code)
	}
	if code, _ := call(t, h, "GET", "/admin/conversations", "", "", "Authorization", "Bearer wrong"); code != 401 {
		t.Fatalf("wrong token: %d", code)
	}
	if code, _ := call(t, h, "GET", "/admin/conversations", "", "", "Authorization", "Bearer test-admin-token"); code != 200 {
		t.Fatalf("right token: %d", code)
	}
}

func TestRejectsUnknownFields(t *testing.T) {
	h := server(t, false)
	_, start := call(t, h, "POST", "/v1/conversations", "demo-jordan", `{}`)
	conv := start["conversation_id"].(string)
	if code, _ := call(t, h, "POST", "/v1/conversations/"+conv+"/messages", "demo-jordan", `{"text":"hi","customer_id":"cust_sam"}`); code != 400 {
		t.Fatalf("unknown fields must be rejected: %d", code)
	}
}
