# Tenant isolation — Tasks

Branch: `ksague/2026-12-23/tenant-isolation`

## Implemented

- [x] 1. Prototype ML-DSA-65 mTLS, the SPIFFE validator and SDS hot reload in
      Envoy 1.40.2 (findings in design.md) — _1.1–1.4, 2.2, 2.4_
- [x] 2. Tools image (OpenSSL 3.5, curl, jq) and `tools/pki.sh`: edge CA,
      per-tenant root CA, X.509-SVID client certs, SDS trust bundle — _1.3, 1.4, 2.1, 2.3_
- [x] 3. `scripts/pki.sh sync|user`, `make pki`, `make cert`, `make pki-clean` — _2.1, 2.3_
- [x] 4. `edge/envoy.yaml`: TLS 1.3, X25519MLKEM768, `mldsa65` signature
      algorithm, SPIFFE validator via file-based SDS, Lua tenant ↔ Host check,
      header hygiene, access log — _1.1–1.4, 2.2, 2.6, 3.1–3.5_
- [x] 5. Compose: `edge` service on `:8443`; router tenant port no longer
      published — _4.1_
- [x] 6. Router: trusted-header mode removed; look-alike headers stripped
      (tenant-routing tasks 14–16) — _3.4_
- [x] 7. `apps/tenant-app` with unit tests; image built by `make images` and
      imported into every cell; tenant manifest uses it — _5.1–5.3_
- [x] 8. Onboarding creates the tenant CA and demo cert and regenerates the
      bundle; probes go through the edge with the tenant's certificate — _2.4_
- [x] 9. `make smoke` isolation checks; `make curl` / `scripts/tcurl.sh` — _6.1_
- [x] 10. README, AGENTS.md and related specs updated
- [x] 10a. Smoke test ported from bash to Go (`smoke/`), with unit tests — _6.1_

## Verification status (2026-12-23)

- [x] Unit tests: router, tenant-app.
- [x] Live edge + router + registry (no cells: k3d not installed on this
      machine): ML-DSA-65 / X25519MLKEM768 handshake; no certificate → TLS
      `certificate required`; cross-tenant certificate → 403
      `tenant_mismatch`; non-tenant Host → 400; `x_tenant_id` → 400 over
      HTTP/1.1; valid certificate reaches the router (503 `cell_unhealthy`,
      because there are no cells yet); trust bundle regenerated without restart;
      router port unreachable from the host.
- [x] Full `make up` with cells: `make smoke` passes; 200 from each tenant's
      cell (tenant-app pod in the reply) and all four isolation checks.
      Found and fixed on the way: the smoke test's `jq` got no stdin (`tjq`
      helper), and the cell load balancer did not forward port 80
      (cell-provisioning 1.8).
- [x] `make onboard` and `make promote` end to end through the edge: globex
      onboarded on shared-1 with its own CA (200, and 403 both ways against
      tenant-a); tenant-c promoted to dedicated-tenant-c; smoke passes after.
      Fixed: `make curl` always sent `--as as` (make's built-in `AS`).

## Open

- [ ] 11. A CA-mismatch test: a certificate for `spiffe://acme…` signed by
      tenant-a's CA must fail the handshake (shown in the prototype; add it to
      `make smoke`). — _2.2_
- [ ] 12. Revocation: CRLs per tenant CA in the SPIFFE trust bundle, or keep
      lifetimes short and add renewal. — non-goal today
- [ ] 13. The base domain is hard-coded in the Envoy Lua filter; render
      `edge/envoy.yaml` from `BASE_DOMAIN` if it ever changes.
- [ ] 14. mTLS between router and cells (production). — _4.2_
- [ ] 15. Envoy global connection limit (`global_downstream_max_connections`);
      Envoy warns at startup.
