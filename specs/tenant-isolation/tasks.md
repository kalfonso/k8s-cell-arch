# Tenant isolation — Tasks

Branch: `ksague/yyyy-mm-dd/tenant-isolation`

## Implemented

- [x] 1. Router overwrites `X-Tenant-ID` / `X-Cell-ID` upstream — _2.2_
- [x] 2. Cell load balancers reachable only on the `cells` Docker network — _3.2_

## Open

- [ ] 3. Confirm the design decisions marked _(to confirm)_: ForwardAuth +
      `cell-auth`, HS256 demo tokens.
- [ ] 4. Prerequisites in tenant-routing: remove the trusted-header mode (task
      14) and strip underscore variants (task 15). — _2.2_
- [ ] 5. `scripts/mint-token.sh <tenant> [--ttl]` — _4.2, 4.5_
- [ ] 6. `cell-auth` service (Go, stdlib only) with unit tests — _1.1–1.5, 2.1_
  - [ ] 6.1 JWT HS256 verification, `exp` check, `tenant` comparison
  - [ ] 6.2 `X-Tenant-ID` vs expected tenant check
  - [ ] 6.3 JSON errors `unauthenticated` (401) / `tenant_mismatch` (403)
- [ ] 7. Deploy `cell-auth` and the demo signing key Secret in `cell-system`
      (`k8s/cell-system/cell-system.yaml.tmpl`); build and import the image
      into every k3d cell. — _1.1_
- [ ] 8. Per-tenant ForwardAuth `Middleware` plus the Ingress annotation in
      `k8s/tenant/tenant.yaml.tmpl`; leave `/__cell/healthz` unauthenticated. — _1.1, 1.4, 1.6_
- [ ] 9. Update `smoke-test.sh` and `probe` in `lib.sh` to send tokens; add the
      Requirement 6 cases. — _6.1_
- [ ] 10. Update `onboard`/`promote` verification to use a minted token. — _1.1_
- [ ] 11. README: explain claim vs proof, and the new commands and error codes.
- [ ] 12. (Later) Optional edge check in the router — _5.1, 5.2_
- [ ] 13. (Later, production) mTLS between router and cells — _3.3_
- [ ] 14. (Later) Revocation by `jti`, and tokens valid for several tenants — _4.3_
