package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/SemmAlexx/spillway/internal/desk"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	adminPort := flag.Int("admin-port", 8860, "Loopback operator port")
	clientPort := flag.Int("client-port", 8861, "Loopback project API port")
	providerPort := flag.Int("provider-port", 8911, "Loopback local adapter port")
	data := flag.String("data", ".spillway/workspace.sqlite", "Private SQLite workspace")
	frontend := flag.String("frontend", "frontend/dist", "Built browser application")
	kind := flag.String("provider-kind", "mlx", "Configured adapter kind: mlx or protocol_fixture")
	otel := flag.String("otlp", "", "Optional local OTLP HTTP endpoint, e.g. http://127.0.0.1:8928")
	first := flag.Int("first-content-ms", 3000, "Pre-content attempt timeout")
	flag.Parse()
	if *adminPort == *clientPort || *first < 50 || *first > 30000 {
		log.Fatal("Use separate operator/client ports and a bounded first-content timeout.")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store, e := desk.OpenStore(*data)
	if e != nil {
		log.Fatal("Could not open workspace.")
	}
	defer store.DB.Close()
	if e = store.Recover(time.Now()); e != nil {
		log.Fatal("Could not recover pending reservations.")
	}
	projects, e := store.Projects()
	if e != nil {
		log.Fatal("Could not read projects.")
	}
	if len(projects) == 0 {
		for _, name := range []string{"Documentation", "Ops notebooks"} {
			if _, _, e = store.CreateProject(name, desk.DefaultPolicy()); e != nil {
				log.Fatal("Could not seed original example projects.")
			}
		}
	}
	tp, e := desk.Telemetry(ctx, *otel)
	if e != nil {
		log.Fatal("Could not configure tracing.")
	}
	defer tp.Shutdown(context.Background())
	base := fmt.Sprintf("http://127.0.0.1:%d", *providerPort)
	gateway := desk.NewGateway(store, desk.Config{Primary: base + "/primary/v1/chat/completions", Fallback: base + "/v1/chat/completions", ProviderKind: *kind, FirstContentTimeout: time.Duration(*first) * time.Millisecond}, tp.Tracer("spillway/gateway"))
	app := desk.NewServer(gateway, *frontend)
	operator := &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", *adminPort), Handler: app.Admin(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	client := &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", *clientPort), Handler: app.ClientAPI(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		if e := operator.ListenAndServe(); e != nil && e != http.ErrServerClosed {
			log.Fatal("Operator listener stopped.")
		}
	}()
	go func() {
		if e := client.ListenAndServe(); e != nil && e != http.ErrServerClosed {
			log.Fatal("Client listener stopped.")
		}
	}()
	log.Printf("Spillway %s: operator http://127.0.0.1:%d · client API http://127.0.0.1:%d", desk.Version, *adminPort, *clientPort)
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	_ = operator.Shutdown(shutdown)
	_ = client.Shutdown(shutdown)
}
