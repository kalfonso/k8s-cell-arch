package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// fakeEdge behaves like the real edge unless one of the flaws is switched on.
type fakeEdge struct {
	cells          map[string]string // tenant -> cell that serves it
	acceptNoCert   bool              // flaw: handshake succeeds without a client certificate
	ignoreMismatch bool              // flaw: serves the Host's tenant whatever the certificate says
	trustHeader    bool              // flaw: X-Tenant-ID picks the tenant
	allowUnderline bool              // flaw: x_tenant_id passes
}

func (f *fakeEdge) Do(_ context.Context, r Request) (*Response, error) {
	if r.CertTenant == "" && !f.acceptNoCert {
		return nil, errors.New("remote error: tls: certificate required")
	}
	if r.CertTenant != r.HostTenant && !f.ignoreMismatch {
		return &Response{Status: 403, JSON: map[string]any{"error": "tenant_mismatch"}}, nil
	}
	if _, bad := r.Header["x_tenant_id"]; bad && r.HTTP1 && !f.allowUnderline {
		return &Response{Status: 400}, nil
	}
	tenant := r.HostTenant
	// Header names are stored as written (not canonicalised), so index directly.
	if vs := r.Header["X-Tenant-ID"]; len(vs) > 0 && f.trustHeader {
		tenant = vs[0]
	}
	return &Response{Status: 200, Cell: f.cells[tenant], JSON: map[string]any{"tenant": tenant, "pod": "app-1"}}, nil
}

func TestRun(t *testing.T) {
	tenants := []Tenant{
		{"acme", "dedicated-acme", "active"},
		{"tenant-a", "shared-1", "active"},
		{"tenant-b", "shared-1", "suspended"}, // not active: not required to answer 200
	}
	cells := map[string]string{"acme": "dedicated-acme", "tenant-a": "shared-1"}

	tests := []struct {
		name     string
		edge     *fakeEdge
		tenants  []Tenant
		wantOK   bool
		wantText string
	}{
		{"correct edge passes", &fakeEdge{cells: cells}, tenants, true, "ok    no client certificate"},
		{"no-cert handshake accepted", &fakeEdge{cells: cells, acceptNoCert: true}, tenants, false, `got "accepted"`},
		{"cross-tenant certificate served", &fakeEdge{cells: cells, ignoreMismatch: true}, tenants, false, `want "tenant_mismatch"`},
		{"forged header trusted", &fakeEdge{cells: cells, trustHeader: true}, tenants, false, `got "acme", want "tenant-a"`},
		{"underscore header passed", &fakeEdge{cells: cells, allowUnderline: true}, tenants, false, `got "200", want "400"`},
		{"served by wrong cell", &fakeEdge{cells: map[string]string{"acme": "shared-2", "tenant-a": "shared-1"}}, tenants, false, "acme"},
		{"isolation skipped without seed pair", &fakeEdge{cells: cells, ignoreMismatch: true},
			[]Tenant{{"tenant-a", "shared-1", "active"}}, true, "SERVED_BY"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			if got := Run(context.Background(), &out, tc.edge, tc.tenants); got != tc.wantOK {
				t.Fatalf("Run() = %v, want %v\n%s", got, tc.wantOK, out.String())
			}
			if !strings.Contains(out.String(), tc.wantText) {
				t.Errorf("report does not contain %q:\n%s", tc.wantText, out.String())
			}
		})
	}
}

func TestRunEdgeDown(t *testing.T) {
	down := doerFunc(func(context.Context, Request) (*Response, error) {
		return nil, errors.New("connection refused")
	})
	if Run(context.Background(), io.Discard, down, []Tenant{{"acme", "dedicated-acme", "active"}}) {
		t.Fatal("Run() passed with the edge down")
	}
}

type doerFunc func(context.Context, Request) (*Response, error)

func (f doerFunc) Do(ctx context.Context, r Request) (*Response, error) { return f(ctx, r) }
