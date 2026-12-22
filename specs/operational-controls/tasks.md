# Operational controls — Tasks

## Implemented

- [x] 1. `set-state.sh` for tenants (`active|suspended`) and cells (`active|draining|down`) — _1.1–1.4, 2.1–2.4_
- [x] 2. `make` targets for suspend/resume/drain/down/up — _1.1, 1.2, 2.1–2.3_
- [x] 3. Outage simulation via `k3d cluster stop|start` — _3.1, 3.2_
- [x] 4. Propagation via NOTIFY; audit via trigger — _4.1, 4.2_

## Open (known gaps)

- [ ] 5. `make smoke` treats any non-200 for an active tenant as a failure, so
      it reports failure during intended outages (e.g. after `cell-stop`).
      Add an "expected status" mode or a separate assertion script.
- [ ] 6. Audit cell status changes too (today `tenant_events` covers tenants only).
- [ ] 7. Record who/why for each change (operator and reason columns).
