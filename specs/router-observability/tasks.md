# Router observability — Tasks

## Implemented

- [x] 1. Admin endpoints `/healthz`, `/readyz`, `/debug/registry`, `/metrics` — _1.1–1.4_
- [x] 2. Request counter and duration sum with `cell,code,reason` — _2.1, 2.2, 2.4_
- [x] 3. Registry and cell-health gauges — _2.3_
- [x] 4. Structured JSON logging with levels — _3.1–3.3_
- [x] 5. `-healthcheck` flag for the distroless container — _4.1_

## Open (known gaps)

- [ ] 6. `router_registry_reloads_total` / `…_errors_total` are counters but are
      declared `# TYPE … gauge`; declare them as counters.
- [ ] 7. Add a latency histogram (`router_request_duration_seconds_bucket`)
      and `_count`; today only `_sum` exists, so averages and percentiles
      cannot be computed.
- [ ] 8. Upstream failures are counted with `reason="proxied"` (see
      tenant-routing task 9).
- [ ] 9. Label values are written with Go `%q`, which escapes some characters
      differently from the Prometheus text format; fine for DNS-label IDs, but
      worth a proper escaper if labels ever carry arbitrary text.
- [ ] 10. Unit tests for `metrics.Write` output and the admin handlers.
- [ ] 11. Unit tests for `config.Load` (defaults, invalid values, required vars).
