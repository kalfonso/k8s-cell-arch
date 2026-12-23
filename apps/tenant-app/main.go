// Command tenant-app is the demo workload every tenant runs in its cell. It
// answers each request with JSON describing who served it (tenant, cell, pod)
// and who called (the client identity set by the edge), and echoes a JSON
// request body. It refuses requests whose router-set tenant header is not its
// own tenant, which catches misrouting or a bypassed router.
package main

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"
)

const maxBody = 1 << 20 // 1 MiB

type config struct {
	Tenant       string
	Cell         string
	Pod          string
	TenantHeader string
	HealthPath   string // optional extra health path, e.g. /__cell/healthz for cell-health
}

func newHandler(cfg config) http.Handler {
	mux := http.NewServeMux()
	health := func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) }
	mux.HandleFunc("GET /healthz", health)
	if cfg.HealthPath != "" && cfg.HealthPath != "/healthz" {
		mux.HandleFunc("GET "+cfg.HealthPath, health)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get(cfg.TenantHeader); got != cfg.Tenant {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error":   "tenant_mismatch",
				"message": "request is for tenant " + quoteOrEmpty(got) + ", this is " + cfg.Tenant,
			})
			return
		}
		resp := map[string]any{
			"tenant":    cfg.Tenant,
			"cell":      cfg.Cell,
			"pod":       cfg.Pod,
			"client_id": r.Header.Get("X-Client-ID"),
			"method":    r.Method,
			"host":      r.Host,
			"path":      r.URL.Path,
			"query":     r.URL.RawQuery,
			"time":      time.Now().UTC().Format(time.RFC3339),
		}
		if r.Body != nil && r.ContentLength != 0 {
			var body any
			err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&body)
			switch {
			case errors.Is(err, io.EOF):
			case err != nil:
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json", "message": err.Error()})
				return
			default:
				resp["echo"] = body
			}
		}
		writeJSON(w, http.StatusOK, resp)
	})
	return mux
}

func quoteOrEmpty(s string) string {
	if s == "" {
		return "(none)"
	}
	return `"` + s + `"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg := config{
		Tenant:       os.Getenv("TENANT_ID"),
		Cell:         os.Getenv("CELL_ID"),
		Pod:          env("POD_NAME", "unknown"),
		TenantHeader: env("TENANT_HEADER", "X-Tenant-ID"),
		HealthPath:   os.Getenv("HEALTH_PATH"),
	}
	if cfg.Tenant == "" {
		log.Error("TENANT_ID is required")
		os.Exit(1)
	}
	addr := env("LISTEN_ADDR", ":8080")
	srv := &http.Server{Addr: addr, Handler: newHandler(cfg), ReadHeaderTimeout: 10 * time.Second}
	log.Info("listening", "addr", addr, "tenant", cfg.Tenant, "cell", cfg.Cell)
	if err := srv.ListenAndServe(); err != nil {
		log.Error("server stopped", "err", err)
		os.Exit(1)
	}
}
