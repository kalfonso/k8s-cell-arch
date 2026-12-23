# Tenant isolation — Requirements

**Status: planned.** Nothing in this spec is built yet, except where a
criterion says so. Progress is tracked in `tasks.md`.

## Introduction

The router picks a cell from the Host label (`acme.app.localhost` → `acme`).
Any client can send any Host, so routing alone proves nothing: it only decides
*where* a request goes. This spec defines how a tenant is protected from
callers who claim to be that tenant:

* the **claim** is the Host label (like the organization slug in Buildkite's
  `/v2/organizations/{org.slug}/…` API paths);
* the **proof** is a credential issued for that tenant;
* the **check** happens in the tenant's cell, against the tenant the cell
  serves, never against a value taken from the request.

A forged Host therefore sends a request to the right cell for that Host,
where it is refused.

## Non-goals

* A real identity provider, user management, sign-up or OAuth/OIDC flows.
* Per-endpoint authorisation (roles, scopes beyond "may act for this tenant").
  The tenant application owns that.
* Authenticating in the router as the only check (an optional early check is
  allowed; see Requirement 5).

## Requirements

### Requirement 1: Every tenant request carries a credential checked in the cell

**User story:** As a tenant, I want requests that use another tenant's
credential, or none, to be refused, so that nobody can read or change my data
by sending my hostname.

#### Acceptance criteria

1. WHEN a request reaches a tenant's ingress in a cell THE cell SHALL verify
   the request's credential (`Authorization: Bearer <token>`) before the
   request reaches the tenant workload.
2. IF the credential is missing, malformed, expired, revoked or has a bad
   signature THEN THE cell SHALL respond `401` with
   `{"error":"unauthenticated", ...}`.
3. IF the credential is valid but not issued for the tenant the ingress serves
   THEN THE cell SHALL respond `403` with `{"error":"tenant_mismatch", ...}`.
4. THE cell SHALL compare the credential's tenant with the tenant ID from its
   own deployment config (the tenant's namespace and manifests), and SHALL NOT
   take the expected tenant from the Host, `X-Tenant-ID` or any other request
   field.
5. THE cell SHALL NOT pass the credential's raw secret to logs.
6. THE cell health endpoint (`/__cell/healthz`) SHALL stay unauthenticated.

### Requirement 2: The router-set tenant header is checked as well

#### Acceptance criteria

1. IF a request reaches a tenant workload with an `X-Tenant-ID` that differs
   from the workload's own tenant ID THEN THE workload SHALL refuse it with
   `403 tenant_mismatch` (detects misrouting or a bypassed router).
2. THE router SHALL keep overwriting `X-Tenant-ID` and `X-Cell-ID`
   (tenant-routing 3.3, already built) and SHALL never take the tenant from a
   client header (tenant-routing 1.4).

### Requirement 3: Only the router reaches tenant ingresses

**User story:** As an operator, I want cells to accept tenant traffic only from
the router, so that nobody can skip the router and send forged headers
straight to a cell.

#### Acceptance criteria

1. THE cells SHALL accept tenant traffic only from the router.
2. In the local demo, the cells' load balancers SHALL stay reachable only on
   the `cells` Docker network, with no host port per cell (built). Any
   container on that network can still reach them; the spec records this as a
   known demo limitation.
3. WHERE the setup runs in production THE router SHALL authenticate to each
   cell with mutual TLS, and THE cell ingress SHALL refuse connections without
   the router's client certificate.

### Requirement 4: Credentials are scoped, short-lived and revocable

Modelled on Buildkite's documented API tokens (see design.md).

#### Acceptance criteria

1. THE credential SHALL name the tenants it is valid for explicitly; there
   SHALL be no "all tenants" credential.
2. THE credential SHALL expire; the default lifetime SHALL be short (Buildkite
   defaults to 7 days).
3. THE credential SHALL be revocable on its own, and removing a user from a
   tenant SHALL stop every credential of that user from working for that
   tenant.
4. THE credential SHALL carry a recognisable prefix or type (for example
   `ctk_`) so leaked tokens can be found by secret scanning.
5. In the demo, credentials SHALL be signed tokens (JWT) with claims `tenant`,
   `sub`, `exp`, `iat`, minted by a script; cells SHALL verify them without
   calling a central service.

### Requirement 5: Optional early check at the edge

#### Acceptance criteria

1. WHERE an edge check is enabled THE router MAY verify the token signature and
   reject a token whose `tenant` claim differs from the Host label with
   `403 tenant_mismatch` before proxying.
2. THE system SHALL remain correct with the edge check disabled: the cell
   check (Requirement 1) is the source of truth.

### Requirement 6: Demonstrate it

#### Acceptance criteria

1. WHEN the smoke test runs THE scripts SHALL show, for at least one tenant:
   * no token → `401 unauthenticated`;
   * that tenant's token → `200`;
   * another tenant's token with this tenant's Host → `403 tenant_mismatch`;
   * a forged `X-Tenant-ID` with a valid token → served as the Host's tenant,
     the header ignored.
