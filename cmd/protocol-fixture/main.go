package main

import (
	"flag"
	"fmt"
	"github.com/SemmAlexx/spillway/internal/desk"
	"log"
	"net/http"
	"time"
)

func main() {
	port := flag.Int("port", 8911, "Loopback HTTP protocol fixture port")
	flag.Parse()
	log.Print("Explicit synthetic protocol fixture; no model inference.")
	server := http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", *port), Handler: desk.ProtocolFixture(), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
