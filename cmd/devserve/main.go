// Command devserve serves a static directory (the GitHub Pages build in dist/)
// so you can try the WebAssembly demo locally exactly as Pages will host it.
//
//	make pages && go run ./cmd/devserve
package main

import (
	"flag"
	"log"
	"mime"
	"net/http"
	"time"
)

func main() {
	dir := flag.String("dir", "dist", "directory to serve")
	addr := flag.String("addr", "127.0.0.1:8090", "listen address")
	flag.Parse()
	_ = mime.AddExtensionType(".wasm", "application/wasm")
	log.Printf("serving %s on http://%s", *dir, *addr)
	srv := &http.Server{Addr: *addr, Handler: http.FileServer(http.Dir(*dir)), ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
