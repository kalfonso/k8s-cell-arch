# Tenant registry — Design

## Overview

```
ops scripts ──(registry role, SQL)──► PostgreSQL ──NOTIFY registry_changed──┐
                                        ▲                                    │
router ◄──(router_ro, read-only tx)─────┘◄──────── LISTEN (pq.Listener) ◄───┘
   └─ atomic.Pointer[Snapshot]  ◄── Load() on notify | reconnect | ticker
```

## Schema (`db/init/001_schema.sql`)

| Object | Purpose |
|---|---|
| `cells` | one row per cluster; `endpoint` is what the router proxies to, `kube_context` what scripts use |
| `tenants` | one row per tenant; `cell_id` FK (`ON UPDATE CASCADE`, `ON DELETE RESTRICT`) |
| `tenant_events` | audit trail (`BIGSERIAL`, indexed by tenant and time) |
| `cell_capacity` view | `tenant_count`, `free_slots` per cell; used for placement |
| `enforce_cell_capacity()` + `tenants_capacity` trigger | dedicated ≤ 1 tenant; shared ≤ `max_tenants`; `SELECT … FOR UPDATE` on the cell row |
| `touch_updated_at()` triggers | maintain `updated_at` |
| `audit_tenant()` trigger | writes `tenant_events` |
| `notify_registry_changed()` statement triggers | `pg_notify('registry_changed', TG_TABLE_NAME)` |
| `router_ro` role | `SELECT` on `cells`, `tenants`, `cell_capacity` only |

Seed (`002_seed.sql`): `shared-1`, `shared-2` (max 50 each), `dedicated-acme`;
tenants `tenant-a`, `tenant-b` → shared-1; `tenant-c` (premium), `tenant-d` →
shared-2; `acme` (dedicated) → dedicated-acme.

The schema runs only on the first start of the Postgres volume.

## Router side (`router/internal/registry/registry.go`)

| Item | Detail |
|---|---|
| `Store.Load` | `BeginTx(RepeatableRead, ReadOnly)`, reads `cells` then `tenants`, bumps `version`, `Store`s the pointer, signals subscribers |
| `Store.LoadWithRetry` | backoff 500 ms doubling to 5 s; bounded by a 90 s context in `main.go` |
| `Store.Run` | `pq.NewListener(dsn, 1s, 15s)`; on notify → drain channel, reload; on `nil` notify (reconnect) → reload; on ticker → ping listener and reload |
| `Store.Subscribe` | buffered(1) channel, non-blocking send = coalescing |
| `Store.Stats` | successful / failed reload counters (exported as metrics) |
| DB pool | `MaxOpenConns 4`, `ConnMaxIdleTime 5m`; LISTEN uses its own connection |

The snapshot carries only what routing needs: cells (`id, kind, endpoint,
status`) and tenants (`id, tier, state, cell_id`).

## Decisions

| Decision | Reason |
|---|---|
| Invariants in triggers, not scripts | Concurrent scripts can't violate them; row lock makes capacity checks race-free |
| Full reload instead of incremental diffs | Registry is small; full reload in one transaction is simple and always consistent |
| Statement-level NOTIFY | Postgres folds identical notifications in a transaction, so bulk changes cause one reload |
| Periodic reload as a safety net | Covers missed notifications and silent LISTEN failures |
| Keep last good snapshot on failure | Routing survives registry outages |
| Read-only role for the router | Least privilege: the data plane cannot change placement |

## Testing

`router/internal/registry/registry_test.go` (integration; skipped unless
`TEST_DATABASE_URL` is set — `make test-integration` starts a throwaway
`postgres:17-alpine` with the real schema and seed):

| Test | Covers |
|---|---|
| `TestLoadAndNotify` | 5.2, 5.5, 5.9, 4.1 (reload triggered only by NOTIFY) |
| `TestDedicatedCellHoldsOneTenant` | 2.1 |
