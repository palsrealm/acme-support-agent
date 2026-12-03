//go:build js && wasm

// Command acme-wasm compiles the whole agent (engine, policy gate, fake Acme
// backend and the scripted model) to WebAssembly for the GitHub Pages demo.
// It exposes one function, acmeAgent.fetch(method, path, headers, body), that
// runs the same HTTP handler as the server, so the widget code is identical
// in both modes. No model API is reachable from here and no key is involved.
package main

import (
	"io"
	"net/http/httptest"
	"strings"
	"syscall/js"

	acmesupport "github.com/palsrealm/acme-support-agent"
	"github.com/palsrealm/acme-support-agent/internal/app"
	"github.com/palsrealm/acme-support-agent/internal/httpapi"
	"github.com/palsrealm/acme-support-agent/internal/model/demo"
)

func main() {
	a, err := app.Build(app.Options{FS: acmesupport.Brand, Provider: demo.Model{}})
	if err != nil {
		js.Global().Get("console").Call("error", "acme-wasm startup: "+err.Error())
		return
	}
	h := httpapi.New(httpapi.Options{App: a, PublicInspector: true, Mode: "scripted"})

	fetch := js.FuncOf(func(_ js.Value, args []js.Value) any {
		method, path, headers, body := args[0].String(), args[1].String(), args[2], args[3].String()
		return newPromise(func() (any, error) {
			req := httptest.NewRequest(method, path, strings.NewReader(body))
			for _, k := range []string{"Content-Type", httpapi.SessionHeader} {
				if v := headers.Get(k); v.Truthy() {
					req.Header.Set(k, v.String())
				}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			res := rec.Result()
			out, _ := io.ReadAll(res.Body)
			return map[string]any{"status": res.StatusCode, "body": string(out)}, nil
		})
	})
	js.Global().Set("acmeAgent", map[string]any{"fetch": fetch, "ready": true})
	js.Global().Call("dispatchEvent", js.Global().Get("Event").New("acme-agent-ready"))
	select {}
}

// newPromise runs fn off the JS event loop and resolves a Promise with its result.
func newPromise(fn func() (any, error)) js.Value {
	var handler js.Func
	handler = js.FuncOf(func(_ js.Value, args []js.Value) any {
		resolve, reject := args[0], args[1]
		go func() {
			defer handler.Release()
			v, err := fn()
			if err != nil {
				reject.Invoke(err.Error())
				return
			}
			resolve.Invoke(v)
		}()
		return nil
	})
	return js.Global().Get("Promise").New(handler)
}
