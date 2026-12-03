package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/GemiNeko/agy-nexus/relay/internal/auth"
	"github.com/GemiNeko/agy-nexus/relay/internal/server"
	"github.com/GemiNeko/agy-nexus/relay/internal/tunnel"
)

func main() {
	listen := os.Getenv("RELAY_LISTEN")
	if listen == "" {
		listen = "127.0.0.1:18443"
	}
	tunnelSecret := os.Getenv("TUNNEL_SECRET")
	clientToken := os.Getenv("CLIENT_TOKEN")
	if tunnelSecret == "" || clientToken == "" {
		log.Fatal("TUNNEL_SECRET and CLIENT_TOKEN environment variables are required")
	}

	guard := &auth.Guard{
		TunnelSecret: tunnelSecret,
		ClientToken:  clientToken,
	}
	hub := tunnel.NewHub()
	srvHandler := server.New(guard, hub)

	httpSrv := &http.Server{
		Addr:              listen,
		Handler:           srvHandler,
		ReadHeaderTimeout: 30 * time.Second,
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	go func() {
		log.Printf("agy-nexus-relay v%s listening on %s", server.Version, listen)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("relay listen error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Printf("shutting down agy-nexus-relay...")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}
