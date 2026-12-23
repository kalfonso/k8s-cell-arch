# Tenant routing — Tasks

## Implemented

- [x] 1. Tenant resolution from Host subdomain with DNS-label validation — _1.1–1.3_
- [x] 2. ~~Optional trusted tenant header (`TRUST_TENANT_HEADER`)~~ — superseded; removal is task 14
- [x] 3. Ordered state/cell/health checks from the in-memory snapshot — _2.1–2.11_
- [x] 4. Cached reverse proxy per cell endpoint; Host preserved; routing headers overwritten — _3.1–3.5_
- [x] 5. Streaming (`FlushInterval: -1`) and `Unwrap` for `ResponseController` — _3.6_
- [x] 6. Upstream error mapping 502 / 504 / 499 — _3.8–3.10_
- [x] 7. JSON error contract with `Retry-After` — _4.1, 4.2_
- [x] 8. Unit tests for routing, spoofing, rejections, resolver

## Open (known gaps)

- [ ] 9. Record `reason="upstream_error"` in metrics when the proxy fails.
      Today `serve()` returns `"proxied"` after `rp.ServeHTTP` whatever the
      outcome, so 502/504 responses are counted with `reason="proxied"`. — _4.3_
- [ ] 10. Unit test for the `PROXY_TIMEOUT` → `504 upstream_error` path (checked
      by hand on 2026-12-23: returns 504; no test covers it). — _3.8_
- [ ] 11. Unit tests for `tenant_unavailable`, `cell_missing`, `bad_cell_endpoint`,
      a `draining` cell still serving, and client cancel → 499. — _2.5, 2.6, 2.9, 3.7, 3.10_
- [ ] 12. Test that `X-Forwarded-*` headers reach the cell. — _3.4_
- [ ] 13. Evict cached reverse proxies for endpoints no longer in the snapshot
      (`proxies` map only grows; harmless at demo scale).
- [ ] 14. Remove the trusted-header mode: drop `TRUST_TENANT_HEADER` from
      `internal/config`, the `TrustHeader` branch in `TenantResolver.Resolve`,
      `TestTrustedHeaderWins`, `docker-compose.yml` and the README. Keep
      `TENANT_HEADER` as the name of the header the router sets. — _1.4_
- [ ] 15. Strip client headers that match `TENANT_HEADER` / `X-Cell-ID` with
      `_` read as `-` before proxying, with a test. — _3.11_
- [ ] 16. Test that a request with a forged `X-Tenant-ID` and no tenant Host
      gets `400 tenant_not_identified`. — _1.3, 1.4_
