// WrongProxy is a transparent AI-API reverse proxy with a built-in observability dashboard.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ersinkoc/wrongproxy/internal/catalog"
	"github.com/ersinkoc/wrongproxy/internal/config"
	"github.com/ersinkoc/wrongproxy/internal/pricing"
	"github.com/ersinkoc/wrongproxy/internal/proxy"
	"github.com/ersinkoc/wrongproxy/internal/server"
	"github.com/ersinkoc/wrongproxy/internal/storage"
)

func main() {
	portFlag := flag.Int("port", 0, "listen port (overrides the PORT environment variable; default 8000)")
	flag.Parse()

	listenAddress, err := config.ListenAddress(*portFlag)
	if err != nil {
		log.Fatalf("%v", err)
	}

	stateDir, err := config.StateDir()
	if err != nil {
		log.Fatalf("state directory: %v", err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		log.Fatalf("state directory %s: %v", stateDir, err)
	}

	logFile, err := os.OpenFile(filepath.Join(stateDir, "wrongproxy.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		log.Printf("[startup] log file unavailable (%v); logging to stderr only", err)
	} else {
		defer func() { _ = logFile.Close() }()
		log.SetOutput(io.MultiWriter(os.Stderr, logFile))
	}

	dbPath := filepath.Join(stateDir, "wrongproxy.db")
	store, err := storage.Open(dbPath)
	if err != nil {
		log.Fatalf("storage: %v", err)
	}
	defer store.Close()

	pr := pricing.New(store)
	ph := proxy.NewHandler(store, nil)
	ph.CostFn = pr.Cost

	// Catalog resolver: URL→provider matching + model/family resolution for
	// captured requests. Loaded eagerly; refreshed after each models.dev sync.
	resolver := catalog.NewResolver(store)
	ph.Resolver = resolver

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go pr.SyncLoop(ctx, time.Hour)
	// Refresh the matcher whenever the catalog changes (first sync at boot
	// included), then backfill rows captured while the catalog was empty.
	go func() {
		watch := time.NewTicker(5 * time.Second)
		defer watch.Stop()
		var lastLoad int64
		for {
			select {
			case <-ctx.Done():
				return
			case <-watch.C:
				st, err := store.LoadSyncStatus(ctx)
				if err != nil || st.LastSuccess == 0 || st.LastSuccess == lastLoad {
					continue
				}
				if err := resolver.Load(ctx); err != nil {
					log.Printf("[catalog] snapshot load failed: %v", err)
					continue
				}
				lastLoad = st.LastSuccess
				if n, err := resolver.Backfill(ctx, store); err != nil {
					log.Printf("[catalog] backfill failed: %v", err)
				} else if n > 0 {
					log.Printf("[catalog] backfilled %d requests", n)
				}
			}
		}
	}()

	webdir := ""
	if _, err := os.Stat("./webui/dist"); err == nil {
		webdir, _ = filepath.Abs("./webui/dist")
	} else {
		log.Printf("[startup] webui bundle not found; serving API only")
	}

	srv := &http.Server{
		Addr:              listenAddress,
		Handler:           server.New(store, ph, pr, webdir),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGINT, syscall.SIGTERM)
		<-c
		log.Printf("[shutdown] draining...")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	log.Printf("[startup] WrongProxy listening on %s (state=%s)", listenAddress, stateDir)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
	fmt.Println(strings.Repeat("-", 60))
	fmt.Println("WrongProxy stopped")
	fmt.Println(strings.Repeat("-", 60))
}
