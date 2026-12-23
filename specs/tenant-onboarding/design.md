# Tenant onboarding — Design

## Flow (`scripts/onboard-tenant.sh`)

```
validate id + tier ─► tenant exists? ─► pick cell (cell_capacity view)
   ─► check cell kind=shared, status=active
   ─► apply_tenant (render k8s/tenant/tenant.yaml.tmpl, kubectl apply, rollout status)
   ─► INSERT INTO tenants  (capacity trigger re-checks under row lock)
   ─► NOTIFY → router reloads
   ─► tenant root CA + demo client cert; regenerate edge trust bundle (Envoy hot-reloads)
   ─► probe through edge + router with the tenant's certificate (expect 200 + X-Cell-ID)
```

Placement query:

```sql
SELECT id FROM cell_capacity
WHERE kind = 'shared' AND status = 'active' AND (free_slots IS NULL OR free_slots > 0)
ORDER BY tenant_count, id LIMIT 1;
```

The script's check is advisory; the database trigger is the real guard
(see tenant-registry, Requirement 2).

## Components and code

| Item | Location |
|---|---|
| Onboarding | `scripts/onboard-tenant.sh` (`make onboard T= [TIER=] [CELL=]`) |
| Re-deploy all tenants | `scripts/deploy-tenants.sh` (`make tenants`) |
| `tier_sizing`, `apply_tenant`, `probe` | `scripts/lib.sh` |
| Tenant manifests | `k8s/tenant/tenant.yaml.tmpl` (Namespace, ResourceQuota, LimitRange, 2× NetworkPolicy, Deployment, Service, Ingress) |
| Demo app | `apps/tenant-app` (`cell-router/tenant-app:dev`, imported into each cell): JSON with tenant, cell, pod, client id, body echo; 403 if `X-Tenant-ID` isn't its tenant |
| Tenant PKI | `pki_tenant` / `pki_bundle` in `scripts/lib.sh`: root CA + demo client cert, edge trust bundle regenerated (see tenant-isolation) |

## Decisions

| Decision | Reason |
|---|---|
| Namespace per tenant in shared cells, not a cluster per tenant | A cluster per tenant multiplies operational and on-call load; dedicated cells are reserved for high-load tenants |
| Deploy before register | No window where the router routes to a missing workload |
| Least-loaded placement | Even spread; simple and visible in `cell_capacity` |
| Tenant ID = namespace = hostname label | One identifier everywhere; DNS-label rule enforced in DB, router and scripts |

## Testing

Manual / end to end: `make onboard T=globex`, `make onboard T=initech
TIER=premium CELL=shared-2`, `make smoke`, `make events`.
