package registry

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// Integration test: runs only when TEST_DATABASE_URL points at a database
// initialised with db/init/*.sql (`make test-integration` does this).
func TestLoadAndNotify(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	s := New(db, dsn, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot().Tenants["acme"].CellID; got != "dedicated-acme" {
		t.Fatalf("seed data not loaded: acme -> %q", got)
	}

	changed := s.Subscribe()
	runCtx, stopRun := context.WithCancel(ctx)
	defer stopRun()
	// Hour-long refresh so only NOTIFY can trigger the reload we wait for.
	go s.Run(runCtx, time.Hour)
	time.Sleep(500 * time.Millisecond) // let LISTEN register

	if _, err := db.ExecContext(ctx, `UPDATE tenants SET state='suspended' WHERE id='tenant-b'`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`UPDATE tenants SET state='active' WHERE id='tenant-b'`)
	})

	deadline := time.After(5 * time.Second)
	for {
		select {
		case <-changed:
			if s.Snapshot().Tenants["tenant-b"].State == TenantSuspended {
				return
			}
		case <-deadline:
			t.Fatalf("no reload after NOTIFY; tenant-b state = %q", s.Snapshot().Tenants["tenant-b"].State)
		}
	}
}

// The dedicated-cell trigger must refuse a second tenant in a dedicated cell.
func TestDedicatedCellHoldsOneTenant(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`UPDATE tenants SET cell_id='dedicated-acme' WHERE id='tenant-a'`)
	if err == nil {
		_, _ = db.Exec(`UPDATE tenants SET cell_id='shared-1' WHERE id='tenant-a'`)
		t.Fatal("expected the dedicated-cell constraint to reject a second tenant")
	}
}
