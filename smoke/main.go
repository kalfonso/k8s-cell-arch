// Command smoke checks the running demo end to end through the Envoy edge:
// every tenant in the registry, using its own client certificate, is served by
// its cell; and the tenant isolation checks hold (specs/tenant-isolation).
//
// It speaks TLS 1.3 with X25519MLKEM768 and ML-DSA-65 certificates natively
// (Go >= 1.27), so it runs on the host. Run it with make smoke.
//
// Settings (flags override the environment):
//
//	-edge   EDGE_ADDR    edge address        (127.0.0.1:8443)
//	-db     DATABASE_URL registry, read-only (postgres://router_ro:router_ro@127.0.0.1:5432/registry?sslmode=disable)
//	-pki    PKI_DIR      demo PKI            (../pki)
//	-domain BASE_DOMAIN  tenant base domain  (app.localhost)
//	-user   DEMO_USER    certificate to use  (demo)
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"net"
	"os"
	"time"

	_ "github.com/lib/pq"
)

func main() {
	edgeAddr := flag.String("edge", env("EDGE_ADDR", "127.0.0.1:8443"), "edge host:port")
	dsn := flag.String("db", env("DATABASE_URL", "postgres://router_ro:router_ro@127.0.0.1:5432/registry?sslmode=disable"), "registry connection string")
	pkiDir := flag.String("pki", env("PKI_DIR", "../pki"), "demo PKI directory")
	domain := flag.String("domain", env("BASE_DOMAIN", "app.localhost"), "tenant base domain")
	user := flag.String("user", env("DEMO_USER", "demo"), "demo user whose certificate to present")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	tenants, err := loadTenants(ctx, *dsn)
	if err != nil {
		fatal("registry: %v", err)
	}
	_, port, err := net.SplitHostPort(*edgeAddr)
	if err != nil {
		fatal("-edge %q: %v", *edgeAddr, err)
	}
	edge := &EdgeClient{Addr: *edgeAddr, BaseDomain: *domain, Port: port,
		PKIDir: *pkiDir, User: *user, Timeout: 5 * time.Second}
	if err := edge.loadRoots(); err != nil {
		fatal("%v", err)
	}

	if !Run(ctx, os.Stdout, edge, tenants) {
		fmt.Println()
		fatal("smoke test found problems")
	}
	fmt.Println("\nsmoke test passed")
}

// loadTenants reads every tenant with its cell and state from the registry.
func loadTenants(ctx context.Context, dsn string) ([]Tenant, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT id, cell_id, state FROM tenants ORDER BY cell_id, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Tenant
	for rows.Next() {
		var t Tenant
		if err := rows.Scan(&t.ID, &t.Cell, &t.State); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "error: "+format+"\n", args...)
	os.Exit(1)
}
