# Tenant registry — Requirements

## Introduction

The tenant registry is the source of truth for which cell serves which tenant.
It lives in PostgreSQL (`db/init/001_schema.sql`). The ops scripts write it;
the router reads it into an immutable in-memory snapshot and keeps that
snapshot fresh through LISTEN/NOTIFY, so routing reacts within milliseconds
and survives registry outages.

## Non-goals

* A registry API service (scripts write SQL directly; the router reads SQL).
* Multi-region replication (production note only).

## Requirements

### Requirement 1: Data model

**User story:** As an operator, I want cells and tenants recorded with their
kind, tier and state, so that placement and routing are driven by data.

#### Acceptance criteria

1. THE registry SHALL store cells with `id`, `kind` (`shared`|`dedicated`),
   `endpoint`, `kube_context`, `status` (`active`|`draining`|`down`, default
   `active`), optional `max_tenants` (> 0), and timestamps.
2. THE registry SHALL store tenants with `id`, `name`, `tier`
   (`standard`|`premium`|`dedicated`), `cell_id` (FK to cells), `state`
   (`active`|`migrating`|`suspended`, default `active`), and timestamps.
3. THE registry SHALL require tenant IDs to be DNS labels (≤ 63 chars) and cell
   IDs to be DNS labels of ≤ 32 chars.
4. THE registry SHALL refuse to delete a cell that still has tenants
   (`ON DELETE RESTRICT`).
5. THE registry SHALL expose a `cell_capacity` view with tenant count and free
   slots per cell.
6. THE registry SHALL maintain `updated_at` on every update of a cell or tenant.

### Requirement 2: Invariants enforced by the database

**User story:** As an operator, I want placement rules enforced by the
database, so that no script bug or race can overfill a cell.

#### Acceptance criteria

1. IF a tenant is inserted into, or moved to, a `dedicated` cell that already
   has a tenant THEN THE registry SHALL reject the change (`check_violation`).
2. IF a tenant is inserted into, or moved to, a `shared` cell already holding
   `max_tenants` tenants THEN THE registry SHALL reject the change.
3. WHEN two placements target the same cell concurrently THE registry SHALL
   serialise them by locking the cell row, so the limit holds.

### Requirement 3: Audit trail

**User story:** As an operator, I want a history of tenant moves and state
changes, so that I can explain what happened.

#### Acceptance criteria

1. WHEN a tenant is created, moved between cells, changes state, or is deleted
   THE registry SHALL write a `tenant_events` row (`created`, `moved`,
   `state_changed`, `deleted`) with from/to cell and state.

### Requirement 4: Change notification

#### Acceptance criteria

1. WHEN any statement changes `cells` or `tenants` THE registry SHALL
   `pg_notify('registry_changed', <table name>)` once per statement.

### Requirement 5: Router snapshot

**User story:** As the router, I want a consistent, always-available copy of
the registry, so that routing never blocks on the database.

#### Acceptance criteria

1. THE router SHALL read the registry with the read-only `router_ro` role.
2. THE router SHALL load cells and tenants in one read-only repeatable-read
   transaction, so a snapshot never mixes two registry versions.
3. THE router SHALL replace its snapshot atomically and SHALL NOT mutate a
   published snapshot.
4. WHEN starting THE router SHALL retry the initial load with exponential
   backoff (500 ms → 5 s) for up to 90 s, then exit with an error.
5. WHEN a `registry_changed` notification arrives THE router SHALL reload,
   coalescing bursts of notifications into one reload.
6. WHEN the LISTEN connection reconnects THE router SHALL reload (it may have
   missed notifications).
7. THE router SHALL also reload every `REFRESH_INTERVAL` (default 30 s).
8. IF a reload fails THEN THE router SHALL keep serving with the last good
   snapshot and count the failure.
9. WHEN a reload succeeds THE router SHALL signal subscribers (the health
   checker), coalescing signals for slow readers.
10. THE router SHALL give each snapshot an increasing `version` and a
    `loaded_at` time.
