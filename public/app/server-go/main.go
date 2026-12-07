// Command envkey-server-go is the Go port of the EnvKey API server.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"

	"github.com/envkey/envkey/public/app/server-go/internal/server"
)

func main() {
	port := flag.Int("port", 3000, "port to listen on")
	flag.Parse()

	addr := fmt.Sprintf(":%d", *port)
	log.Printf("envkey-server-go listening on %s", addr)
	if err := http.ListenAndServe(addr, server.Handler()); err != nil {
		log.Fatal(err)
	}
}
