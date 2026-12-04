.PHONY: run run-scripted test vet fmt-check build wasm pages serve-pages evals

GOROOT := $(shell go env GOROOT)

run:            ## server; uses Claude if ANTHROPIC_API_KEY is set
	go run ./cmd/acme-agent -brand-dir .

run-scripted:   ## server with the scripted model (no API calls)
	go run ./cmd/acme-agent -provider scripted -brand-dir .

test:
	go test -race ./...

vet:
	go vet ./...

fmt-check:
	@test -z "$$(gofmt -l .)" || (gofmt -l . && echo "run gofmt -w ." && exit 1)

build:
	CGO_ENABLED=0 go build -trimpath -o bin/acme-agent ./cmd/acme-agent

wasm:
	mkdir -p dist
	GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" -o dist/acme.wasm ./cmd/acme-wasm

pages: wasm     ## static site for GitHub Pages in dist/
	cp web/* dist/
	sed 's/name="acme-transport" content="server"/name="acme-transport" content="wasm"/' web/index.html > dist/index.html
	grep -q 'content="wasm"' dist/index.html
	cp "$(GOROOT)/lib/wasm/wasm_exec.js" dist/
	touch dist/.nojekyll

serve-pages: pages
	go run ./cmd/devserve -dir dist

evals:          ## live evals against Claude (costs money)
	go run ./cmd/evals
