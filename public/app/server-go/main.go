// Command envkey-server-go is the Go port of the EnvKey API server.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/server"
)

func main() {
	port := flag.Int("port", 3000, "port to listen on")
	flag.Parse()

	pool, err := db.Open()
	if err != nil {
		log.Fatalf("db: %v", err)
	}
	defer pool.Close()

	addr := fmt.Sprintf(":%d", *port)
	log.Printf("envkey-server-go listening on %s", addr)
	if err := http.ListenAndServe(addr, server.Handler(pool)); err != nil {
		log.Fatal(err)
	}
}
