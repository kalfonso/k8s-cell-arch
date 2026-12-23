# Cell health checks — Design

## Overview

`health.Checker` (`router/internal/health/health.go`) runs in its own
goroutine. `Run` probes all cells at start, then on every ticker tick and on
every registry-reload signal (`store.Subscribe()`). `CheckAll` fans out one
goroutine per cell, waits for all, records results, and prunes state for cells
no longer present.

```
ticker(5s) ─┐
reload sig ─┼─► CheckAll(cells) ─► probe() ×N ─► record() ─► state[cellID]
startup ────┘                                         ▲
proxy.Handler.Healthy(cellID) ────────────────────────┘ (RLock)
```

## State machine (per cell)

```
 (unprobed) ── first probe ok ──► HEALTHY ── fail ×UNHEALTHY_THRESHOLD ──► UNHEALTHY
     │                              ▲                                           │
     └── first probe fails ─────────┼──────────────────────────────────────────►│
                                    └──────── ok ×HEALTHY_THRESHOLD ────────────┘
```

Unprobed cells are optimistic (healthy) so a new cell is not black-holed before
its first probe; the immediate probe on reload closes that window quickly.

## Components and code

| Item | Location |
|---|---|
| `Checker`, `CellHealth` | `router/internal/health/health.go` |
| HTTP client (timeout, no redirects) | `health.New` |
| Body drained up to 64 KiB, then closed | `probe` |
| Wiring (`cells` func from snapshot, subscribe channel) | `router/cmd/router/main.go` |
| Cell side: namespace, deployment, service, ingress | `k8s/cell-system/cell-system.yaml.tmpl` |
| Exposed in | `/debug/registry` (`health` per cell), `router_cell_healthy` gauge |

## Configuration

`HEALTH_PATH` (`/__cell/healthz`), `HEALTH_INTERVAL` (`5s`), `HEALTH_TIMEOUT`
(`2s`), `UNHEALTHY_THRESHOLD` (`2`), `HEALTHY_THRESHOLD` (`1`).

## Decisions

| Decision | Reason |
|---|---|
| Probe through the cell's ingress, not the k8s API | A pass proves the full data path tenant traffic uses |
| Thresholds on transitions only | Avoid flapping, but react to the first result |
| Optimistic for unprobed cells | Fresh cells serve right away; immediate probe on reload |
| No failover on unhealthy | See tenant-routing: a tenant's data lives in its cell |

## Testing

`router/internal/health/health_test.go`: `TestThresholds` covers 2.1–2.4 and
1.6 against an `httptest` server. End to end: `make cell-stop CELL=shared-1 &&
make smoke` (tenant-a/b → 503, others 200), then `make cell-start`.
