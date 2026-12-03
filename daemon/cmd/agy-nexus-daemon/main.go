package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/GemiNeko/agy-nexus/daemon/internal/agy"
	"github.com/GemiNeko/agy-nexus/daemon/internal/api"
	"github.com/GemiNeko/agy-nexus/daemon/internal/config"
	"github.com/GemiNeko/agy-nexus/daemon/internal/cred"
	"github.com/GemiNeko/agy-nexus/daemon/internal/proxy"
	"github.com/GemiNeko/agy-nexus/daemon/internal/tunnel"
)

func main() {
	dataDir := flag.String("data-dir", "", "config and profiles directory (default: ~/.agy-nexus)")
	relayURL := flag.String("relay-url", "", "override relay websocket url")
	tunnelSecret := flag.String("tunnel-secret", "", "override relay tunnel secret")
	flag.Parse()

	cfgStore, err := config.LoadOrInit(*dataDir)
	if err != nil {
		log.Fatalf("init config failed: %v", err)
	}
	if *relayURL != "" || *tunnelSecret != "" {
		_ = cfgStore.Update(func(c *config.Config) {
			if *relayURL != "" {
				c.RelayURL = *relayURL
			}
			if *tunnelSecret != "" {
				c.TunnelSecret = *tunnelSecret
			}
		})
	}

	cfg := cfgStore.Get()
	log.Printf("agy-nexus-daemon v%s starting (listen=%s, launchMode=%s, proxy=%s)",
		config.Version, cfg.ListenAddr, cfg.LaunchMode, cfg.ProxyAddr)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	credMgr := cred.NewManager(cfg.ProfilesDir)
	agyMgr := agy.NewManager(cfgStore, credMgr)
	agyMgr.StartBackgroundDiscovery(ctx)

	proxyHandler := proxy.NewHandler(agyMgr)
	apiServer := api.NewServer(cfgStore, credMgr, agyMgr, proxyHandler)
	tunnelClient := tunnel.NewClient(cfgStore, apiServer)
	apiServer.SetTunnelClient(tunnelClient)

	go tunnelClient.Run(ctx)

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           apiServer,
		ReadHeaderTimeout: 30 * time.Second,
	}

	go func() {
		log.Printf("[http] listening on http://%s", cfg.ListenAddr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[http] listen failed: %v", err)
		}
	}()

	<-ctx.Done()
	log.Printf("shutting down agy-nexus-daemon...")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}
