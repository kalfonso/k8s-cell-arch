package proxy

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/example/cell-router/router/internal/metrics"
	"github.com/example/cell-router/router/internal/registry"
)

type staticSnap struct{ s *registry.Snapshot }

func (s staticSnap) Snapshot() *registry.Snapshot { return s.s }

type healthMap map[string]bool

func (h healthMap) Healthy(id string) bool {
	v, ok := h[id]
	return !ok || v
}

// fakeCell echoes what the router sent so tests can assert on it.
func fakeCell(t *testing.T, name string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Count every header that a lenient backend might read as X-Tenant-ID.
		lookalikes := 0
		for k, v := range r.Header {
			if strings.ReplaceAll(strings.ToLower(k), "_", "-") == "x-tenant-id" {
				lookalikes += len(v)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"tenant_headers": strconv.Itoa(lookalikes),
			"cell":           name,
			"host":           r.Host,
			"tenant":         r.Header.Get("X-Tenant-ID"),
			"cell_id":        r.Header.Get("X-Cell-ID"),
			"xff":            r.Header.Get("X-Forwarded-Host"),
			"path":           r.URL.RequestURI(),
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func setup(t *testing.T, health healthMap) (*Handler, *registry.Snapshot) {
	t.Helper()
	c1 := fakeCell(t, "shared-1")
	c2 := fakeCell(t, "dedicated-acme")
	snap := &registry.Snapshot{
		Cells: map[string]registry.Cell{
			"shared-1":       {ID: "shared-1", Kind: "shared", Endpoint: c1.URL, Status: "active"},
			"dedicated-acme": {ID: "dedicated-acme", Kind: "dedicated", Endpoint: c2.URL, Status: "active"},
			"broken":         {ID: "broken", Kind: "shared", Endpoint: "http://127.0.0.1:1", Status: "active"},
			"off":            {ID: "off", Kind: "shared", Endpoint: c1.URL, Status: "down"},
		},
		Tenants: map[string]registry.Tenant{
			"tenant-a": {ID: "tenant-a", Tier: "standard", State: "active", CellID: "shared-1"},
			"acme":     {ID: "acme", Tier: "dedicated", State: "active", CellID: "dedicated-acme"},
			"moving":   {ID: "moving", Tier: "standard", State: "migrating", CellID: "shared-1"},
			"banned":   {ID: "banned", Tier: "standard", State: "suspended", CellID: "shared-1"},
			"orphan":   {ID: "orphan", Tier: "standard", State: "active", CellID: "broken"},
			"offcell":  {ID: "offcell", Tier: "standard", State: "active", CellID: "off"},
		},
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := NewHandler(staticSnap{snap}, health, metrics.New(), log, Options{
		Resolver:     TenantResolver{BaseDomain: "app.localhost"},
		TenantHeader: "X-Tenant-ID",
		ProxyTimeout: 2 * time.Second,
	})
	return h, snap
}

func do(h http.Handler, host string, hdr map[string]string) (*httptest.ResponseRecorder, map[string]string) {
	req := httptest.NewRequest(http.MethodGet, "http://"+host+"/orders?id=7", nil)
	req.Host = host
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := map[string]string{}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec, body
}

func TestRoutesTenantToItsCell(t *testing.T) {
	h, _ := setup(t, healthMap{})

	rec, body := do(h, "tenant-a.app.localhost:8080", nil)
	if rec.Code != 200 || body["cell"] != "shared-1" {
		t.Fatalf("tenant-a: got %d %v", rec.Code, body)
	}
	if body["host"] != "tenant-a.app.localhost:8080" {
		t.Errorf("Host not preserved: %q", body["host"])
	}
	if body["tenant"] != "tenant-a" || body["cell_id"] != "shared-1" {
		t.Errorf("routing headers: %v", body)
	}
	if body["path"] != "/orders?id=7" {
		t.Errorf("path/query not preserved: %q", body["path"])
	}
	if rec.Header().Get("X-Cell-ID") != "shared-1" {
		t.Errorf("response X-Cell-ID = %q", rec.Header().Get("X-Cell-ID"))
	}

	_, body = do(h, "acme.app.localhost", nil)
	if body["cell"] != "dedicated-acme" {
		t.Fatalf("acme should go to its dedicated cell, got %v", body)
	}
}

func TestClientCannotSpoofTenantHeader(t *testing.T) {
	h, _ := setup(t, healthMap{})
	// Host says tenant-a, header claims acme: header must be ignored and overwritten.
	_, body := do(h, "tenant-a.app.localhost", map[string]string{"X-Tenant-ID": "acme"})
	if body["cell"] != "shared-1" || body["tenant"] != "tenant-a" {
		t.Fatalf("spoofed header leaked through: %v", body)
	}
}

// A tenant header without a tenant Host must never select a tenant.
func TestForgedTenantHeaderDoesNotIdentify(t *testing.T) {
	h, _ := setup(t, healthMap{})
	rec, body := do(h, "localhost:8080", map[string]string{"X-Tenant-ID": "acme"})
	if rec.Code != 400 || body["error"] != "tenant_not_identified" {
		t.Fatalf("got %d %v", rec.Code, body)
	}
}

// Look-alike headers (x_tenant_id) are stripped; exactly one X-Tenant-ID,
// set by the router, reaches the cell.
func TestStripsLookalikeTenantHeaders(t *testing.T) {
	h, _ := setup(t, healthMap{})
	req := httptest.NewRequest(http.MethodGet, "http://tenant-a.app.localhost/", nil)
	req.Host = "tenant-a.app.localhost"
	req.Header["X_tenant_id"] = []string{"acme"}
	req.Header["x_TENANT-id"] = []string{"acme"}
	req.Header.Set("X-Tenant-ID", "acme")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := map[string]string{}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["tenant"] != "tenant-a" || body["tenant_headers"] != "1" {
		t.Fatalf("look-alikes leaked: %v", body)
	}
}

func TestRejections(t *testing.T) {
	h, _ := setup(t, healthMap{"shared-1": true, "dedicated-acme": false})
	cases := []struct {
		host       string
		code       int
		errCode    string
		retryAfter bool
	}{
		{"localhost:8080", 400, "tenant_not_identified", false},
		{"a.b.app.localhost", 400, "tenant_not_identified", false},
		{"nobody.app.localhost", 404, "unknown_tenant", false},
		{"banned.app.localhost", 403, "tenant_suspended", false},
		{"moving.app.localhost", 503, "tenant_migrating", true},
		{"acme.app.localhost", 503, "cell_unhealthy", true},
		{"offcell.app.localhost", 503, "cell_down", true},
		{"orphan.app.localhost", 502, "upstream_error", false},
	}
	for _, c := range cases {
		rec, body := do(h, c.host, nil)
		if rec.Code != c.code || body["error"] != c.errCode {
			t.Errorf("%s: got %d %v, want %d %s", c.host, rec.Code, body, c.code, c.errCode)
		}
		if c.retryAfter && rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s: missing Retry-After", c.host)
		}
	}
}

func TestRegistryNotLoaded(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := NewHandler(staticSnap{nil}, healthMap{}, metrics.New(), log, Options{
		Resolver: TenantResolver{BaseDomain: "app.localhost"},
	})
	rec, _ := do(h, "tenant-a.app.localhost", nil)
	if rec.Code != 503 {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestResolver(t *testing.T) {
	r := TenantResolver{BaseDomain: "app.localhost"}
	cases := map[string]string{
		"tenant-a.app.localhost":      "tenant-a",
		"TENANT-A.App.Localhost:8080": "tenant-a",
		"tenant-a.app.localhost.":     "tenant-a",
		"app.localhost":               "",
		"-bad.app.localhost":          "",
		"bad-.app.localhost":          "",
		"tenant_a.app.localhost":      "",
		"x.tenant-a.app.localhost":    "",
		"tenant-a.other.localhost":    "",
		"evilapp.localhost":           "",
	}
	for host, want := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.Host = host
		got, ok := r.Resolve(req)
		if got != want && !(want == "" && !ok) {
			t.Errorf("%s: got %q,%v want %q", host, got, ok, want)
		}
		if want == "" && ok {
			t.Errorf("%s: expected no tenant, got %q", host, got)
		}
	}
}
