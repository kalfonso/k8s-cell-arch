# Tenant routing — Design

## Overview

`proxy.Handler` is the public `http.Handler` on `LISTEN_ADDR` (`:8080`). For
each request it resolves the tenant, reads the current registry snapshot,
applies the state and health checks in a fixed order, and hands the request to
a cached `httputil.ReverseProxy` for the cell's endpoint.

```
client ──Host: acme.app.localhost──► router :8080
   1 Resolve tenant        (TenantResolver: trusted header → Host label)
   2 Snapshot()            (atomic pointer, no DB access)
   3 tenant lookup + state (active | suspended 403 | migrating 503)
   4 cell lookup + status  (missing 500 | down 503)
   5 health                (unhealthy 503) — no failover
   6 ReverseProxy          → http://k3d-dedicated-acme-serverlb:80
                              Host preserved, X-Tenant-ID / X-Cell-ID overwritten
cell Traefik routes on Host → tenant namespace Service → pod
```

## Components and code

| Component | Location | Responsibility |
|---|---|---|
| `TenantResolver` | `router/internal/proxy/tenant.go` | trusted header or Host → tenant ID; DNS-label validation |
| `Handler.serve` | `router/internal/proxy/proxy.go` | ordered checks, returns `(cellID, reason)` |
| `Handler.proxyFor` | `router/internal/proxy/proxy.go` | one `ReverseProxy` per endpoint, cached under a mutex |
| `writeError` | `router/internal/proxy/proxy.go` | JSON error body, `Retry-After`, `no-store` |
| `statusRecorder` | `router/internal/proxy/proxy.go` | captures status for metrics; `Unwrap` keeps `ResponseController` working |
| wiring | `router/cmd/router/main.go` | builds the resolver/handler from config |

Interfaces keep the handler testable: `SnapshotSource` (`Snapshot()`) and
`HealthSource` (`Healthy(cellID)`).

## Key details

* **Route context**: the chosen tenant and cell are put on the request context
  (`routeKey`) so `Rewrite` and `ModifyResponse` can set headers without a
  second lookup (the snapshot may change mid-request).
* **Transport**: shared `http.Transport` with no proxy, 3 s dial timeout,
  512 idle connections (128 per host), `ResponseHeaderTimeout = PROXY_TIMEOUT`.
* **Streaming**: `FlushInterval: -1`.
* **Upstream errors**: `ErrorHandler` maps `context.DeadlineExceeded` (and
  header timeouts) to 504, `context.Canceled` to 499, everything else to 502;
  all use the `upstream_error` code.
* **Server timeouts**: `ReadHeaderTimeout 10s`, `IdleTimeout 120s`; graceful
  shutdown with a 15 s deadline on SIGINT/SIGTERM.

## Configuration

| Env var | Default | Used for |
|---|---|---|
| `LISTEN_ADDR` | `:8080` | public listener |
| `BASE_DOMAIN` | `app.localhost` | Host suffix |
| `TENANT_HEADER` | `X-Tenant-ID` | header set upstream (and read if trusted) |
| `TRUST_TENANT_HEADER` | `false` | accept tenant from the client header |
| `PROXY_TIMEOUT` | `30s` | upstream response-header timeout |

## Decisions

| Decision | Reason | Alternatives rejected |
|---|---|---|
| Host subdomain (or trusted header) is the only routing key | Simple, works for any HTTP/JSON API without parsing bodies; doubles as the cell ingress rule | JSON body field, path prefix, JWT claim (out of scope for this demo) |
| No cross-cell failover | A tenant's data lives in its home cell; failing over spreads one cell's failure to others | Spill to a healthy cell |
| In-memory snapshot on the request path | Routing keeps working through registry outages; no per-request DB latency | Per-request lookup, cache with TTL |
| Always overwrite tenant header upstream | Prevents tenant spoofing inside cells | Pass through client header |
| Preserve Host upstream | Cell Traefik routes tenant ingresses by hostname | Rewrite Host to the cell LB |
| Stable JSON error codes | Clients can branch on them; same value used as metric label | Plain-text errors |

## Testing

`router/internal/proxy/proxy_test.go` (uses `httptest` fake cells that echo
what they received):

| Test | Covers |
|---|---|
| `TestRoutesTenantToItsCell` | 3.1–3.3, 3.5 |
| `TestClientCannotSpoofTenantHeader` | 1.6, 3.3 |
| `TestTrustedHeaderWins` | 1.4 |
| `TestRejections` | 1.3, 2.2–2.4, 2.7, 2.8, 3.9 |
| `TestRegistryNotLoaded` | 2.1 |
| `TestResolver` | 1.1–1.3 |

Run: `make test`. End to end: `make smoke`.
