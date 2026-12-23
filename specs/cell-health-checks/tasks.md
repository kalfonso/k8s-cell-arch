# Cell health checks — Tasks

## Implemented

- [x] 1. Concurrent probes on interval, at startup and after each reload — _1.1, 1.4, 1.5_
- [x] 2. Timeout, 2xx-only, no redirects, user agent — _1.2, 1.3, 1.7_
- [x] 3. Threshold state machine, optimistic unprobed cells — _2.1–2.4_
- [x] 4. Per-cell status record and transition logs — _2.5, 2.6_
- [x] 5. Config validation for thresholds — _2.7_
- [x] 6. `cell-system` health deployment + any-host ingress — _3.1, 3.2_
- [x] 7. Threshold unit test
- [x] 7a. `cell-health` runs `tenant-app` (`HEALTH_PATH=/__cell/healthz`) instead of `traefik/whoami` — _3.1_

## Open (known gaps)

- [ ] 8. Unit tests: redirect counts as failure; timeout counts as failure;
      first probe failing marks unhealthy immediately. — _1.2, 1.3, 2.2_
- [ ] 9. Expose probe latency as a metric (today only in `/debug/registry`).
