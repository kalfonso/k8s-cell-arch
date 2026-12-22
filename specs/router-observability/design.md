# Router observability — Design

## Components and code

| Item | Location |
|---|---|
| Admin mux (`/healthz`, `/readyz`, `/debug/registry`, `/metrics`) | `router/cmd/router/main.go` (`adminMux`) |
| Request counters and duration sums | `router/internal/metrics/metrics.go` (`ObserveRequest`, `Write`) |
| Scrape-time gauges | built in `adminMux` from `store.Stats()`, snapshot and checker |
| Request log | `proxy.Handler.ServeHTTP` |
| Logger setup | `newLogger` in `main.go` (JSON to stdout) |
| `-healthcheck` flag | `runHealthcheck` in `main.go`; Dockerfile `HEALTHCHECK` |
| Convenience | `make registry`, `make metrics`, `make logs` |

## Decisions

| Decision | Reason |
|---|---|
| Hand-written Prometheus text instead of `client_golang` | Keeps the module to one dependency; the metric set is tiny |
| Separate admin listener | Debug data (full tenant list) never exposed on the tenant port |
| `reason` label = error code | One vocabulary across responses, logs and metrics |
| Readiness = snapshot loaded | The router can route correctly as soon as it has a snapshot |

## Testing

No unit tests yet for metrics or admin handlers. Check by hand with
`make metrics` and `make registry`.
