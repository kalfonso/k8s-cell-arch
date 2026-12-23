// Package registry keeps an in-memory snapshot of the tenant -> cell mapping
// stored in PostgreSQL. The snapshot is swapped atomically, so the request
// path never touches the database.
//
// Freshness: the store LISTENs on the "registry_changed" channel (fired by
// triggers on the tenants and cells tables) and reloads immediately, with a
// periodic full reload as a safety net in case a notification is missed.
package registry

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
)

// NotifyChannel is the Postgres channel the schema triggers publish on.
const NotifyChannel = "registry_changed"

// Cell states as stored in cells.status.
const (
	CellActive   = "active"   // serving, accepts new tenants (if shared)
	CellDraining = "draining" // serving existing tenants, no new placements
	CellDown     = "down"     // administratively disabled: requests get 503
)

// Tenant states as stored in tenants.state.
const (
	TenantActive    = "active"
	TenantMigrating = "migrating" // being moved between cells: requests get 503
	TenantSuspended = "suspended" // requests get 403
)

// Cell is one Kubernetes cluster that hosts tenants.
type Cell struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // shared | dedicated
	Endpoint string `json:"endpoint"`
	Status   string `json:"status"`
}

// Tenant is one customer organisation pinned to a single cell.
type Tenant struct {
	ID     string `json:"id"`
	Tier   string `json:"tier"`
	State  string `json:"state"`
	CellID string `json:"cell_id"`
}

// Snapshot is an immutable view of the registry. Never mutate it.
type Snapshot struct {
	Tenants  map[string]Tenant `json:"tenants"`
	Cells    map[string]Cell   `json:"cells"`
	LoadedAt time.Time         `json:"loaded_at"`
	Version  uint64            `json:"version"`
}

// Store loads and serves registry snapshots.
type Store struct {
	db      *sql.DB
	dsn     string // used by the LISTEN connection, which lives outside the pool
	log     *slog.Logger
	snap    atomic.Pointer[Snapshot]
	version atomic.Uint64
	reloads atomic.Uint64
	errors  atomic.Uint64

	mu   sync.Mutex
	subs []chan struct{}
}

// New creates a Store. Call Load (or LoadWithRetry) before serving traffic.
func New(db *sql.DB, dsn string, log *slog.Logger) *Store {
	return &Store{db: db, dsn: dsn, log: log}
}

// Snapshot returns the current snapshot, or nil if nothing is loaded yet.
func (s *Store) Snapshot() *Snapshot { return s.snap.Load() }

// Stats returns (successful reloads, failed reloads).
func (s *Store) Stats() (uint64, uint64) { return s.reloads.Load(), s.errors.Load() }

// Subscribe returns a channel that receives a signal after every successful
// reload. Signals are coalesced: slow readers just see the latest change.
func (s *Store) Subscribe() <-chan struct{} {
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	s.subs = append(s.subs, ch)
	s.mu.Unlock()
	return ch
}

// Load reads the full registry in one consistent read-only transaction and
// atomically replaces the snapshot.
func (s *Store) Load(ctx context.Context) error {
	snap, err := s.read(ctx)
	if err != nil {
		s.errors.Add(1)
		return err
	}
	snap.Version = s.version.Add(1)
	snap.LoadedAt = time.Now()
	s.snap.Store(snap)
	s.reloads.Add(1)

	s.mu.Lock()
	for _, ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	s.mu.Unlock()
	s.log.Debug("registry loaded", "version", snap.Version, "tenants", len(snap.Tenants), "cells", len(snap.Cells))
	return nil
}

func (s *Store) read(ctx context.Context) (*Snapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // read-only

	snap := &Snapshot{Tenants: map[string]Tenant{}, Cells: map[string]Cell{}}

	rows, err := tx.QueryContext(ctx, `SELECT id, kind, endpoint, status FROM cells`)
	if err != nil {
		return nil, fmt.Errorf("query cells: %w", err)
	}
	for rows.Next() {
		var c Cell
		if err := rows.Scan(&c.ID, &c.Kind, &c.Endpoint, &c.Status); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan cell: %w", err)
		}
		snap.Cells[c.ID] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("cells rows: %w", err)
	}

	rows, err = tx.QueryContext(ctx, `SELECT id, tier, state, cell_id FROM tenants`)
	if err != nil {
		return nil, fmt.Errorf("query tenants: %w", err)
	}
	for rows.Next() {
		var t Tenant
		if err := rows.Scan(&t.ID, &t.Tier, &t.State, &t.CellID); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan tenant: %w", err)
		}
		snap.Tenants[t.ID] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("tenant rows: %w", err)
	}
	return snap, tx.Commit()
}

// LoadWithRetry keeps trying to load until it succeeds or ctx expires.
// Used at startup while Postgres may still be coming up.
func (s *Store) LoadWithRetry(ctx context.Context) error {
	backoff := 500 * time.Millisecond
	for {
		err := s.Load(ctx)
		if err == nil {
			return nil
		}
		s.log.Warn("registry not ready, retrying", "err", err, "in", backoff.String())
		select {
		case <-ctx.Done():
			return fmt.Errorf("registry load: %w (last error: %v)", ctx.Err(), err)
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 5*time.Second)
	}
}

// Run keeps the snapshot fresh until ctx is cancelled: it reloads on every
// NOTIFY, after every listener reconnect, and at least once per refresh
// interval. A failed reload keeps the last good snapshot, so the router keeps
// routing through a Postgres outage with the mapping it last knew.
func (s *Store) Run(ctx context.Context, refresh time.Duration) {
	listener := pq.NewListener(s.dsn, time.Second, 15*time.Second, func(ev pq.ListenerEventType, err error) {
		switch ev {
		case pq.ListenerEventConnected:
			s.log.Info("registry listener connected", "channel", NotifyChannel)
		case pq.ListenerEventDisconnected:
			s.log.Warn("registry listener disconnected", "err", err)
		case pq.ListenerEventReconnected:
			s.log.Info("registry listener reconnected")
		case pq.ListenerEventConnectionAttemptFailed:
			s.log.Warn("registry listener connect failed", "err", err)
		}
	})
	defer listener.Close()

	if err := listener.Listen(NotifyChannel); err != nil {
		// Not fatal: pq keeps retrying in the background and the periodic
		// reload still keeps the snapshot fresh.
		s.log.Error("LISTEN failed, relying on periodic reloads until it recovers", "err", err)
	}

	ticker := time.NewTicker(refresh)
	defer ticker.Stop()

	reload := func(why string) {
		lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := s.Load(lctx); err != nil {
			s.log.Error("registry reload failed, keeping last snapshot", "trigger", why, "err", err)
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case n := <-listener.Notify:
			if n == nil {
				// nil means the connection was re-established: we may have
				// missed notifications while it was down.
				reload("reconnect")
				continue
			}
			s.drain(listener.Notify) // coalesce bursts (e.g. bulk updates)
			s.log.Debug("registry change notified", "payload", n.Extra)
			reload("notify")
		case <-ticker.C:
			go func() { _ = listener.Ping() }() // detect dead connections early
			reload("periodic")
		}
	}
}

func (s *Store) drain(ch <-chan *pq.Notification) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}
