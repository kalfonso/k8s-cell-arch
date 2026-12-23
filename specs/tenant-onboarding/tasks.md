# Tenant onboarding — Tasks

## Implemented

- [x] 1. Least-loaded placement and explicit `--cell` with validation — _1.1–1.5_
- [x] 2. Deploy, wait for rollout, then register; verify through router — _2.1, 2.2_
- [x] 3. Tier sizing in `tier_sizing` — _3.1_
- [x] 4. Idempotent `deploy-tenants.sh` — _3.2_
- [x] 5. Tenant manifest with namespace isolation and hardened pods — _4.1–4.6_

## Open (known gaps)

- [ ] 6. Offboarding: `scripts/offboard-tenant.sh` (delete registry row first
      so traffic stops, then the namespace) plus `make offboard T=`.
- [ ] 7. If the `INSERT` fails (e.g. a concurrent onboarding filled the cell),
      the namespace is left behind; clean it up or retry on another cell.
- [ ] 8. Change a tenant's tier on a shared cell (`standard` ↔ `premium`)
      without promotion.
- [ ] 9. Deployment `resources` are fixed (50m/32Mi requests, 250m/64Mi limits)
      regardless of tier; only replicas and quota vary. Decide whether
      container sizing should follow the tier.
