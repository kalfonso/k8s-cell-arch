# Router observability — Requirements

## Introduction

The router exposes an admin listener (`ADMIN_ADDR`, default `:9090`, bound to
localhost in compose) for liveness, readiness, a live routing view and
Prometheus metrics, and writes structured JSON logs.

## Non-goals

* Distributed tracing.
* Bundled Prometheus/Grafana.

## Requirements

### Requirement 1: Admin endpoints

#### Acceptance criteria

1. `GET /healthz` SHALL return 200 `ok` while the process runs.
2. `GET /readyz` SHALL return 200 once a registry snapshot is loaded, else 503.
3. `GET /debug/registry` SHALL return JSON with the snapshot `version`,
   `loaded_at`, every cell (fields, health record, sorted tenant IDs) and every
   tenant; 503 if no snapshot is loaded.
4. `GET /metrics` SHALL return Prometheus text format (`version=0.0.4`).

### Requirement 2: Metrics

#### Acceptance criteria

1. THE router SHALL count requests in `router_requests_total{cell,code,reason}`.
2. THE router SHALL sum request time in
   `router_request_duration_seconds_sum{cell,code,reason}`.
3. THE router SHALL export gauges: `router_registry_reloads_total`,
   `router_registry_reload_errors_total`, `router_registry_tenants`,
   `router_registry_age_seconds`, `router_cell_healthy{cell}`.
4. THE router SHALL use an empty `cell` label for requests rejected before a
   cell was chosen.

### Requirement 3: Logs

#### Acceptance criteria

1. THE router SHALL log JSON via `log/slog` at `LOG_LEVEL`
   (`debug|info|warn|error`, default `info`).
2. THE router SHALL log each request (method, host, path, cell, status,
   reason, duration) at debug, or at warn when the status is ≥ 500.
3. THE router SHALL log registry listener events, reload failures, cell health
   transitions and upstream errors.

### Requirement 4: Container health check

#### Acceptance criteria

1. WHEN started with `-healthcheck` THE binary SHALL call
   `http://127.0.0.1:<admin port>/readyz` with a 2 s timeout and exit 0 on 200,
   1 otherwise (used by the Dockerfile `HEALTHCHECK` on a distroless image).
