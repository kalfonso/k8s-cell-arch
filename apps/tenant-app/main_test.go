package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var cfg = config{Tenant: "acme", Cell: "dedicated-acme", Pod: "app-1", TenantHeader: "X-Tenant-ID"}

func call(t *testing.T, method, body string, hdr map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, "http://acme.app.localhost/orders?id=7", nil)
	} else {
		r = httptest.NewRequest(method, "http://acme.app.localhost/orders?id=7", strings.NewReader(body))
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	newHandler(cfg).ServeHTTP(rec, r)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func TestServesOwnTenant(t *testing.T) {
	rec, out := call(t, "GET", "", map[string]string{"X-Tenant-ID": "acme", "X-Client-ID": "spiffe://acme.tenants.app.localhost/user/demo"})
	if rec.Code != 200 {
		t.Fatalf("code %d: %v", rec.Code, out)
	}
	for k, want := range map[string]string{"tenant": "acme", "cell": "dedicated-acme", "pod": "app-1",
		"client_id": "spiffe://acme.tenants.app.localhost/user/demo", "path": "/orders", "query": "id=7"} {
		if out[k] != want {
			t.Errorf("%s = %v, want %q", k, out[k], want)
		}
	}
}

func TestRejectsOtherTenant(t *testing.T) {
	for _, hdr := range []map[string]string{{"X-Tenant-ID": "tenant-a"}, {}} {
		rec, out := call(t, "GET", "", hdr)
		if rec.Code != 403 || out["error"] != "tenant_mismatch" {
			t.Errorf("%v: got %d %v", hdr, rec.Code, out)
		}
	}
}

func TestEchoesJSON(t *testing.T) {
	rec, out := call(t, "POST", `{"order":42}`, map[string]string{"X-Tenant-ID": "acme", "Content-Type": "application/json"})
	echo, _ := out["echo"].(map[string]any)
	if rec.Code != 200 || echo["order"] != float64(42) {
		t.Fatalf("got %d %v", rec.Code, out)
	}
	rec, out = call(t, "POST", `{not json`, map[string]string{"X-Tenant-ID": "acme"})
	if rec.Code != 400 || out["error"] != "invalid_json" {
		t.Fatalf("bad json: got %d %v", rec.Code, out)
	}
}

func TestHealthz(t *testing.T) {
	r := httptest.NewRequest("GET", "/healthz", nil)
	rec := httptest.NewRecorder()
	newHandler(cfg).ServeHTTP(rec, r)
	if rec.Code != 200 {
		t.Fatalf("healthz %d", rec.Code)
	}
}

func TestExtraHealthPath(t *testing.T) {
	c := config{Tenant: "cell-system", TenantHeader: "X-Tenant-ID", HealthPath: "/__cell/healthz"}
	tests := []struct {
		path string
		want int
	}{
		{"/__cell/healthz", 200}, // the extra health path, no tenant header needed
		{"/healthz", 200},
		{"/__cell/other", 403}, // everything else still needs the tenant header
	}
	for _, tc := range tests {
		rec := httptest.NewRecorder()
		newHandler(c).ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
		if rec.Code != tc.want {
			t.Errorf("GET %s = %d, want %d", tc.path, rec.Code, tc.want)
		}
	}
	rec := httptest.NewRecorder()
	newHandler(cfg).ServeHTTP(rec, httptest.NewRequest("GET", "/__cell/healthz", nil))
	if rec.Code != 403 {
		t.Errorf("without HEALTH_PATH, /__cell/healthz = %d, want 403", rec.Code)
	}
}
