// Command router is the tenant-aware edge router for the local cell-based
// Kubernetes setup. It maps each request's tenant to a cell (a k3d cluster)
// using the PostgreSQL tenant registry and reverse-proxies to that cell.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	_ "github.com/lib/pq" // registers the "postgres" database/sql driver

	"github.com/example/cell-router/router/internal/config"
	"github.com/example/cell-router/router/internal/health"
	"github.com/example/cell-router/router/internal/metrics"
	"github.com/example/cell-router/router/internal/proxy"
	"github.com/example/cell-router/router/internal/registry"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe the local admin /readyz endpoint and exit (for container HEALTHCHECK)")
	flag.Parse()
	if *healthcheck {
		os.Exit(runHealthcheck())
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := newLogger(cfg.LogLevel)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(4) // the router only reads the registry occasionally
	db.SetConnMaxIdleTime(5 * time.Minute)

	store := registry.New(db, cfg.DatabaseURL, log.With("component", "registry"))
	startCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	err = store.LoadWithRetry(startCtx)
	cancel()
	if err != nil {
		return err
	}
	snap := store.Snapshot()
	log.Info("registry loaded", "tenants", len(snap.Tenants), "cells", len(snap.Cells))

	checker := health.New(cfg.HealthPath, cfg.HealthInterval, cfg.HealthTimeout,
		cfg.UnhealthyThreshold, cfg.HealthyThreshold, log.With("component", "health"))
	m := metrics.New()

	go store.Run(ctx, cfg.RefreshInterval)
	go checker.Run(ctx, func() map[string]registry.Cell {
		if s := store.Snapshot(); s != nil {
			return s.Cells
		}
		return nil
	}, store.Subscribe())

	handler := proxy.NewHandler(store, checker, m, log.With("component", "proxy"), proxy.Options{
		Resolver: proxy.TenantResolver{
			BaseDomain:  cfg.BaseDomain,
			Header:      cfg.TenantHeader,
			TrustHeader: cfg.TrustTenantHeader,
		},
		TenantHeader: cfg.TenantHeader,
		ProxyTimeout: cfg.ProxyTimeout,
	})

	public := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	admin := &http.Server{
		Addr:              cfg.AdminAddr,
		Handler:           adminMux(store, checker, m),
		ReadHeaderTimeout: 5 * time.Second,
	}

	errc := make(chan error, 2)
	for _, srv := range []*http.Server{public, admin} {
		go func(s *http.Server) {
			log.Info("listening", "addr", s.Addr)
			if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("%s: %w", s.Addr, err)
			}
		}(srv)
	}

	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case err := <-errc:
		return err
	}
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelShutdown()
	_ = admin.Shutdown(shutdownCtx)
	return public.Shutdown(shutdownCtx)
}

func adminMux(store *registry.Store, checker *health.Checker, m *metrics.Metrics) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})

	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if store.Snapshot() == nil {
			http.Error(w, "registry not loaded", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ready\n"))
	})

	// Human-friendly view of where every tenant goes right now.
	mux.HandleFunc("GET /debug/registry", func(w http.ResponseWriter, _ *http.Request) {
		snap := store.Snapshot()
		if snap == nil {
			http.Error(w, "registry not loaded", http.StatusServiceUnavailable)
			return
		}
		type cellView struct {
			registry.Cell
			Health  health.CellHealth `json:"health"`
			Tenants []string          `json:"tenants"`
		}
		hs := checker.Status()
		cells := map[string]*cellView{}
		for id, c := range snap.Cells {
			cells[id] = &cellView{Cell: c, Health: hs[id], Tenants: []string{}}
		}
		for _, t := range snap.Tenants {
			if cv, ok := cells[t.CellID]; ok {
				cv.Tenants = append(cv.Tenants, t.ID)
			}
		}
		for _, cv := range cells {
			sort.Strings(cv.Tenants)
		}
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"version":   snap.Version,
			"loaded_at": snap.LoadedAt,
			"cells":     cells,
			"tenants":   snap.Tenants,
		})
	})

	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		var gauges []metrics.Gauge
		ok, failed := store.Stats()
		gauges = append(gauges,
			metrics.Gauge{Name: "router_registry_reloads_total", Help: "Successful registry reloads.", Value: float64(ok)},
			metrics.Gauge{Name: "router_registry_reload_errors_total", Help: "Failed registry reloads.", Value: float64(failed)},
		)
		if snap := store.Snapshot(); snap != nil {
			gauges = append(gauges,
				metrics.Gauge{Name: "router_registry_tenants", Help: "Tenants in the registry snapshot.", Value: float64(len(snap.Tenants))},
				metrics.Gauge{Name: "router_registry_age_seconds", Help: "Age of the registry snapshot.", Value: time.Since(snap.LoadedAt).Seconds()},
			)
			for id := range snap.Cells {
				v := 0.0
				if checker.Healthy(id) {
					v = 1
				}
				gauges = append(gauges, metrics.Gauge{Name: "router_cell_healthy", Help: "1 if the cell passes health checks.",
					Labels: map[string]string{"cell": id}, Value: v})
			}
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		m.Write(w, gauges)
	})
	return mux
}

func runHealthcheck() int {
	addr := os.Getenv("ADMIN_ADDR")
	if addr == "" {
		addr = ":9090"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/readyz")
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	switch strings.ToLower(level) {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}
