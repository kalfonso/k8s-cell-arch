// Package proxy is the request path: identify the tenant, look up its cell in
// the in-memory registry snapshot, check the cell can take traffic, and
// reverse-proxy to the cell's ingress load balancer.
package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/example/cell-router/router/internal/metrics"
	"github.com/example/cell-router/router/internal/registry"
)

// SnapshotSource provides the current registry snapshot.
type SnapshotSource interface {
	Snapshot() *registry.Snapshot
}

// HealthSource reports whether a cell is passing health checks.
type HealthSource interface {
	Healthy(cellID string) bool
}

// Options configures the Handler.
type Options struct {
	Resolver     TenantResolver
	TenantHeader string // header set on the upstream request, e.g. X-Tenant-ID
	ProxyTimeout time.Duration
}

// Handler routes tenant requests to cells.
type Handler struct {
	reg       SnapshotSource
	health    HealthSource
	opts      Options
	metrics   *metrics.Metrics
	log       *slog.Logger
	transport http.RoundTripper

	mu      sync.Mutex
	proxies map[string]*httputil.ReverseProxy // keyed by cell endpoint URL
}

// NewHandler builds the routing handler.
func NewHandler(reg SnapshotSource, health HealthSource, m *metrics.Metrics, log *slog.Logger, opts Options) *Handler {
	if opts.TenantHeader == "" {
		opts.TenantHeader = "X-Tenant-ID"
	}
	return &Handler{
		reg:     reg,
		health:  health,
		opts:    opts,
		metrics: m,
		log:     log,
		transport: &http.Transport{
			Proxy:                 nil, // cells are on the local docker network
			DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConns:          512,
			MaxIdleConnsPerHost:   128,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: opts.ProxyTimeout,
			ExpectContinueTimeout: time.Second,
		},
		proxies: map[string]*httputil.ReverseProxy{},
	}
}

type routeKey struct{}

type route struct {
	tenant registry.Tenant
	cell   registry.Cell
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}

	cellID, reason := h.serve(rec, r)

	h.metrics.ObserveRequest(cellID, rec.code, reason, time.Since(start))
	level := slog.LevelDebug
	if rec.code >= 500 {
		level = slog.LevelWarn
	}
	h.log.Log(r.Context(), level, "request",
		"method", r.Method, "host", r.Host, "path", r.URL.Path,
		"cell", cellID, "status", rec.code, "reason", reason,
		"duration_ms", time.Since(start).Milliseconds())
}

// serve does the routing and returns (cell ID, outcome reason) for metrics.
func (h *Handler) serve(w http.ResponseWriter, r *http.Request) (string, string) {
	tenantID, ok := h.opts.Resolver.Resolve(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "tenant_not_identified",
			"use <tenant>."+h.opts.Resolver.BaseDomain+" as the host", 0)
		return "", "tenant_not_identified"
	}

	snap := h.reg.Snapshot()
	if snap == nil {
		writeError(w, http.StatusServiceUnavailable, "registry_not_ready", "tenant registry not loaded yet", 2)
		return "", "registry_not_ready"
	}

	tenant, ok := snap.Tenants[tenantID]
	if !ok {
		writeError(w, http.StatusNotFound, "unknown_tenant", "no such tenant: "+tenantID, 0)
		return "", "unknown_tenant"
	}

	switch tenant.State {
	case registry.TenantActive:
	case registry.TenantSuspended:
		writeError(w, http.StatusForbidden, "tenant_suspended", "tenant is suspended", 0)
		return tenant.CellID, "tenant_suspended"
	case registry.TenantMigrating:
		writeError(w, http.StatusServiceUnavailable, "tenant_migrating", "tenant is being moved to another cell", 5)
		return tenant.CellID, "tenant_migrating"
	default:
		writeError(w, http.StatusServiceUnavailable, "tenant_unavailable", "tenant state: "+tenant.State, 5)
		return tenant.CellID, "tenant_unavailable"
	}

	cell, ok := snap.Cells[tenant.CellID]
	if !ok {
		writeError(w, http.StatusInternalServerError, "cell_missing", "tenant references an unknown cell", 0)
		return tenant.CellID, "cell_missing"
	}
	if cell.Status == registry.CellDown {
		writeError(w, http.StatusServiceUnavailable, "cell_down", "cell is disabled", 10)
		return cell.ID, "cell_down"
	}
	// Deliberately no cross-cell failover: a tenant's state lives in its
	// home cell, and spilling it onto other cells widens the blast radius.
	if !h.health.Healthy(cell.ID) {
		writeError(w, http.StatusServiceUnavailable, "cell_unhealthy", "cell is failing health checks", 5)
		return cell.ID, "cell_unhealthy"
	}

	rp, err := h.proxyFor(cell.Endpoint)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "bad_cell_endpoint", err.Error(), 0)
		return cell.ID, "bad_cell_endpoint"
	}

	ctx := context.WithValue(r.Context(), routeKey{}, route{tenant: tenant, cell: cell})
	rp.ServeHTTP(w, r.WithContext(ctx))
	return cell.ID, "proxied"
}

func (h *Handler) proxyFor(endpoint string) (*httputil.ReverseProxy, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if rp, ok := h.proxies[endpoint]; ok {
		return rp, nil
	}
	target, err := url.Parse(endpoint)
	if err != nil || target.Scheme == "" || target.Host == "" {
		return nil, errors.New("invalid cell endpoint " + strconv.Quote(endpoint))
	}
	header := h.opts.TenantHeader
	rp := &httputil.ReverseProxy{
		Transport:     h.transport,
		FlushInterval: -1, // stream responses (SSE, chunked) without buffering
		Rewrite: func(pr *httputil.ProxyRequest) {
			rt, _ := pr.In.Context().Value(routeKey{}).(route)
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host // the cell ingress routes on the tenant hostname
			pr.SetXForwarded()
			// Always overwrite: never let a client choose its tenant downstream.
			// Drop look-alikes first (x_tenant_id, X-TENANT_ID, ...), which some
			// backends treat as the same header.
			stripLookalikes(pr.Out.Header, header, "X-Cell-ID")
			pr.Out.Header.Set(header, rt.tenant.ID)
			pr.Out.Header.Set("X-Cell-ID", rt.cell.ID)
		},
		ModifyResponse: func(resp *http.Response) error {
			if rt, ok := resp.Request.Context().Value(routeKey{}).(route); ok {
				resp.Header.Set("X-Cell-ID", rt.cell.ID)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			code := http.StatusBadGateway
			if errors.Is(err, context.DeadlineExceeded) {
				code = http.StatusGatewayTimeout
			}
			if errors.Is(err, context.Canceled) {
				code = 499 // client went away (nginx convention)
			}
			h.log.Warn("upstream error", "endpoint", endpoint, "err", err)
			writeError(w, code, "upstream_error", "cell did not respond", 0)
		},
	}
	h.proxies[endpoint] = rp
	return rp, nil
}

// stripLookalikes deletes every header whose name equals one of names when
// compared case-insensitively with '_' read as '-'.
func stripLookalikes(h http.Header, names ...string) {
	norm := func(s string) string { return strings.ReplaceAll(strings.ToLower(s), "_", "-") }
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[norm(n)] = true
	}
	for k := range h {
		if want[norm(k)] {
			delete(h, k)
		}
	}
}

func writeError(w http.ResponseWriter, code int, errCode, msg string, retryAfter int) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	}
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": errCode, "message": msg})
}

// statusRecorder captures the response code; Unwrap keeps http.ResponseController
// (Flush, Hijack for websockets, deadlines) working through the wrapper.
type statusRecorder struct {
	http.ResponseWriter
	code        int
	wroteHeader bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wroteHeader {
		s.code = code
		s.wroteHeader = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	s.wroteHeader = true
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
