# Tenant isolation — Design

**Status: proposed.** Decisions marked _(to confirm)_ need sign-off before
implementation.

## Overview

```
client ── Host: acme.app.localhost, Authorization: Bearer <token> ──► router
router:  Host label → registry → cell; overwrite X-Tenant-ID / X-Cell-ID     (claim → route)
cell Traefik: tenant ingress for acme.app.localhost
   └─ ForwardAuth → cell-auth?tenant=acme   (expected tenant from the manifest)
         verify signature, exp, revocation; token.tenant == "acme"?          (proof → check)
         401 unauthenticated | 403 tenant_mismatch | 200 → app
app (acme namespace): X-Tenant-ID == TENANT_ID?  else 403                   (defence in depth)
```

## Threat model

| Attack | What stops it |
|---|---|
| Client sends `Host: acme…` with tenant-b's token | Routed to acme's cell; `cell-auth` sees `tenant=b` ≠ `acme` → 403 |
| Client sends `Host: acme…` with no token | `cell-auth` → 401 |
| Client sends `X-Tenant-ID: acme` | Router never reads it and overwrites it (tenant-routing 1.4, 3.3) |
| Client sends `x_tenant_id: acme` hoping a backend treats it as `X-Tenant-ID` | Router strips it (tenant-routing 3.11) |
| Attacker calls a cell's load balancer directly with forged headers | Demo: only reachable from the `cells` network. Production: mTLS router → cell. `cell-auth` still requires a valid token for the namespace's tenant |
| Request misrouted to the wrong namespace (bug) | App checks `X-Tenant-ID == TENANT_ID` → 403 |
| Stolen token | Short expiry, revocation, explicit tenant scope, prefix for secret scanning |

## Where the check lives, and why

| Option | Verdict |
|---|---|
| **In the cell, before the workload (chosen)** | Fits "a tenant's data lives in its cell". The router stays free of identity logic, and needs no per-tenant config. The expected tenant comes from the cell's own manifests, which a client can't influence |
| At the edge only (router or Envoy `jwt_authn` + RBAC) | Rejects bad requests early, but makes the shared router the only gate. Allowed as an extra layer (Requirement 5) |
| In each tenant app only | Easy to forget per app. The demo app (`traefik/whoami`) can't do it |

### Mechanism in the cell _(to confirm)_

**Traefik ForwardAuth middleware + a small `cell-auth` service in
`cell-system`.**

* Each tenant namespace gets a `Middleware` (Traefik CRD) whose address is
  `http://cell-auth.cell-system.svc/verify?tenant=<TENANT>`, rendered from
  `k8s/tenant/tenant.yaml.tmpl`. The expected tenant is fixed in the manifest.
* The tenant `Ingress` references it via the
  `traefik.ingress.kubernetes.io/router.middlewares` annotation.
* `cell-auth` is a small Go program (stdlib only): it verifies the JWT and
  compares `tenant` with the query parameter, then returns 200, 401 or 403
  with the JSON error body. Traefik passes 401/403 back to the client.
* `whoami` stays as the demo app, so no app change is needed.
* The `X-Tenant-ID == TENANT_ID` check (Requirement 2) also goes in `cell-auth`,
  using the forwarded headers. The demo app can't check it itself.

Alternative: replace `whoami` with a small Go demo app that does both checks.
That's simpler to read, but every real tenant app would then have to
re-implement the check.

### Tokens

| Aspect | Demo | Production |
|---|---|---|
| Format | JWT, `HS256`, demo key in a Kubernetes Secret in each cell | JWT signed with `ES256`/`RS256` by an identity service; cells hold only public keys (JWKS) |
| Claims | `tenant`, `sub`, `iat`, `exp` (+ `jti` for revocation) | the same, plus `scope` |
| Issue | `scripts/mint-token.sh <tenant> [--ttl 24h]` (openssl) | identity service, per user, scoped to selected tenants |
| Revoke | rotate the demo key | revocation list by `jti` pushed to cells, or short-lived tokens + refresh |
| Prefix | not applicable to JWTs; document it as a production rule | opaque tokens get a `ctk_` prefix for secret scanning |

One token per tenant keeps the check a plain string comparison. A user in
several tenants gets one token per tenant, or a token with a list of tenants;
the check becomes "the list contains this tenant".

## Comparison with Buildkite

Buildkite is a multi-tenant product whose tenancy model is close to this one.
What its public docs state:

| Buildkite (documented) | Here |
|---|---|
| One API host, `api.buildkite.com`; tenant in the path, `/v2/organizations/{org.slug}/…` | Tenant in the Host label, `<tenant>.app.localhost` |
| `Authorization: Bearer` tokens only; basic auth not supported | Bearer JWT |
| API tokens (`bkua_`) are issued to a user and limited to explicitly selected organizations; the "All Organizations" scope was removed | Token names its tenant(s); no all-tenants token (4.1) |
| Per-feature scopes (read/write/delete), expiry (7 days default), optional allowed-IP list per token | Expiry (4.2); scopes left to the tenant app |
| Org admins can remove a token's access; removing a user from an org stops all their tokens for it; inactive tokens can be auto-revoked (Enterprise) | Revocation (4.3) |
| Token prefixes and GitHub secret scanning auto-revoke leaked tokens | Prefix rule (4.4) |
| Agent tokens belong to one cluster in one org; agents exchange them for session and per-job tokens | Not modelled; relevant if agents/workers are added later |
| Pipelines data was moved from one Postgres database to shards, organization by organization, in two-hour windows with ~30 min downtime | Same idea as `promote` with the `migrating` state |

Buildkite's docs don't say how requests reach a shard, or where the token
check happens relative to that. The "check in the cell" choice above is this
project's decision, not something copied from Buildkite.

Sources: [REST API overview](https://buildkite.com/docs/apis/rest-api),
[Managing API access tokens](https://buildkite.com/docs/apis/managing-api-tokens),
[Token security](https://buildkite.com/docs/platform/security/tokens),
[Organization API settings](https://buildkite.com/docs/apis/rest-api/organizations/api-settings),
[Agent tokens](https://buildkite.com/docs/agent/self-hosted/tokens),
[Removal of the "All Organizations" scope](https://buildkite.com/resources/changelog/58-removal-of-the-all-organizations-scope-for-api-access-tokens/),
[Database migration](https://buildkite.com/docs/pipelines/announcements/database-migration).

## Related Envoy notes

If the router is ever replaced by Envoy, the same model holds:
* Envoy routes on Host only, and sets `x-tenant-id` with
  `OVERWRITE_IF_EXISTS_OR_ADD`.
* It rejects header names with underscores
  (`headers_with_underscores_action: REJECT_REQUEST`).
* It can run the optional edge check (Requirement 5) with `jwt_authn` and
  per-route RBAC.

Tenants should stay data (looked up at request time), not per-tenant virtual
hosts. See tenant-routing design, Decisions.

## Testing

* Unit tests for `cell-auth`: valid token, wrong tenant, expired, bad
  signature, missing header, `X-Tenant-ID` mismatch.
* Smoke test additions (Requirement 6).
