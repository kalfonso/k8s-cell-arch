package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
)

// Tenant is one row of the registry's tenants table.
type Tenant struct {
	ID, Cell, State string
}

// doer is what the checks need from the edge; EdgeClient implements it.
type doer interface {
	Do(ctx context.Context, r Request) (*Response, error)
}

// Run sends one request per tenant with its own certificate and, when the
// seed pair tenant-a / acme is active, the tenant isolation checks
// (specs/tenant-isolation, Requirement 6). It writes a report to w and
// reports whether everything passed.
func Run(ctx context.Context, w io.Writer, edge doer, tenants []Tenant) bool {
	ok := true

	fmt.Fprintf(w, "%-16s %-18s %-10s %-6s %-18s %s\n", "TENANT", "EXPECTED_CELL", "STATE", "HTTP", "SERVED_BY", "POD")
	var tlsInfo string
	for _, t := range tenants {
		resp, err := edge.Do(ctx, Request{CertTenant: t.ID, HostTenant: t.ID})
		code, served, pod := "000", "-", "-"
		if err == nil {
			code = fmt.Sprint(resp.Status)
			served = or(resp.Cell, "-")
			pod = or(resp.str("pod"), "-")
			if tlsInfo == "" && resp.TLS != nil {
				tlsInfo = describeTLS(resp.TLS)
			}
		}
		fmt.Fprintf(w, "%-16s %-18s %-10s %-6s %-18s %s\n", t.ID, t.Cell, t.State, code, served, pod)
		if t.State == "active" && (err != nil || resp.Status != http.StatusOK || resp.Cell != t.Cell) {
			ok = false
			if err != nil {
				fmt.Fprintf(w, "  error: %v\n", err)
			}
		}
	}
	if tlsInfo != "" {
		fmt.Fprintf(w, "\ntls: %s\n", tlsInfo)
	}

	active := map[string]bool{}
	for _, t := range tenants {
		active[t.ID] = t.State == "active"
	}
	if !active["tenant-a"] || !active["acme"] {
		return ok
	}

	fmt.Fprintln(w, "\ntenant isolation:")
	check := func(desc, want, got string) {
		if got == want {
			fmt.Fprintf(w, "  ok    %-58s %s\n", desc, got)
			return
		}
		fmt.Fprintf(w, "  FAIL  %-58s got %q, want %q\n", desc, got, want)
		ok = false
	}

	// Without a client certificate the edge refuses the TLS handshake.
	_, err := edge.Do(ctx, Request{HostTenant: "acme"})
	check("no client certificate -> TLS handshake refused", "refused", refused(err))

	// tenant-a's certificate is valid, but not for acme's Host.
	resp, _ := edge.Do(ctx, Request{CertTenant: "tenant-a", HostTenant: "acme"})
	check("tenant-a certificate, Host acme -> 403 tenant_mismatch", "tenant_mismatch", resp.str("error"))

	// A client-supplied tenant header is stripped and never identifies a tenant.
	resp, _ = edge.Do(ctx, Request{CertTenant: "tenant-a", HostTenant: "tenant-a",
		Header: http.Header{"X-Tenant-ID": {"acme"}}})
	check("forged X-Tenant-ID: acme -> served as tenant-a", "tenant-a", resp.str("tenant"))

	// Look-alike header names with underscores are rejected by Envoy.
	// HTTP/1.1: Envoy answers 400. (Over HTTP/2 it resets the stream instead.)
	resp, err = edge.Do(ctx, Request{CertTenant: "tenant-a", HostTenant: "tenant-a", HTTP1: true,
		Header: http.Header{"x_tenant_id": {"acme"}}})
	got := "error"
	if err == nil {
		got = fmt.Sprint(resp.Status)
	}
	check("header x_tenant_id -> 400 (rejected by Envoy)", "400", got)

	return ok
}

func refused(err error) string {
	if err != nil {
		return "refused"
	}
	return "accepted"
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
