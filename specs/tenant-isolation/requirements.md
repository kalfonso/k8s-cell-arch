# Tenant isolation — Requirements

## Introduction

The router picks a cell from the Host label (`acme.app.localhost` → `acme`).
Any client can send any Host, so routing alone proves nothing: it only decides
*where* a request goes. This spec defines how a tenant is protected from
callers who claim to be that tenant:

* the **claim** is the Host label, like the organization slug in Buildkite's
  `/v2/organizations/{org.slug}/…` API paths;
* the **proof** is a client certificate issued by **that tenant's own
  certificate authority**, signed with post-quantum **ML-DSA**;
* the **check** happens at the edge, in **Envoy**, on every request: the
  tenant in the certificate must equal the tenant in the Host.

The client traffic path is: client → Envoy edge (TLS, client certificate,
tenant ↔ Host check) → Go router (Host → cell) → cell.

## Non-goals

* A real identity provider, user management, sign-up, certificate enrolment
  APIs or OAuth/OIDC flows. Certificates are minted by a script.
* Per-endpoint authorisation (roles, scopes beyond "may act for this tenant");
  the tenant application owns that.
* Revocation lists (CRLs/OCSP). Demo certificates are short-lived instead.
* Public-web-PKI certificates. All CAs here are private.

## Requirements

### Requirement 1: Envoy terminates TLS with post-quantum key exchange

#### Acceptance criteria

1. THE edge SHALL listen for tenant traffic on `EDGE_PORT` (default `8443`)
   over TLS 1.3 only.
2. THE edge SHALL offer hybrid post-quantum key exchange `X25519MLKEM768`
   (Envoy ≥ 1.40 default), falling back to classical groups for clients that
   lack it.
3. THE edge SHALL present a server certificate for `*.<BASE_DOMAIN>`, issued
   by a dedicated **edge CA** that is not any tenant's CA.
4. THE edge server certificate and every CA and client certificate SHALL be
   signed with `PKI_ALG` (default `ML-DSA-65`; fallback `P-384`, ECDSA).

### Requirement 2: Every tenant has its own root CA

**User story:** As a tenant, I want only my own certificate authority to be
able to issue identities for my tenant, so that a compromise of another
tenant's CA cannot impersonate me.

#### Acceptance criteria

1. THE system SHALL create one self-signed root CA per tenant, with the SPIFFE
   trust domain `<tenant>.tenants.<BASE_DOMAIN>`.
2. THE edge SHALL validate client certificates with Envoy's SPIFFE certificate
   validator, which uses only the trust bundle of the trust domain named in the
   certificate. A certificate issued by tenant-b's CA for `acme`'s trust domain
   SHALL fail validation.
3. Client certificates SHALL be X.509-SVIDs: exactly one URI SAN
   `spiffe://<tenant>.tenants.<BASE_DOMAIN>/user/<user>`, not a CA,
   `digitalSignature` key usage, `clientAuth` extended key usage, short
   validity (default 7 days).
4. WHEN a tenant is onboarded THE scripts SHALL create its CA and a demo client
   certificate, and update the edge trust bundle **without restarting Envoy**
   (file-based SDS with atomic replace).
5. Moving a tenant to another cell (promotion) SHALL NOT change its CA or
   certificates: identity is independent of placement.
6. Tenants SHALL be data: the edge's static config SHALL contain no per-tenant
   entries; per-tenant trust lives only in the generated trust-bundle file.

### Requirement 3: Envoy checks the certificate against the Host on every request

**User story:** As a tenant, I want requests that carry another tenant's
certificate, or none, to be refused, so that nobody can reach my data by
sending my hostname.

#### Acceptance criteria

1. IF the client presents no certificate, or one that fails validation, THEN
   THE edge SHALL refuse the TLS handshake. (The SPIFFE validator refuses
   handshakes without a client certificate, so there is no HTTP 401.)
2. IF the tenant in the certificate's trust domain differs from the Host label
   THEN THE edge SHALL respond `403` with `{"error":"tenant_mismatch", ...}`.
   This is checked per request, because one HTTP/2 connection can carry
   requests for several hosts.
3. IF the Host is not `<label>.<BASE_DOMAIN>` THEN THE edge SHALL respond
   `400 tenant_not_identified`.
4. THE edge SHALL set `X-Client-ID` to the certificate's SPIFFE ID and remove
   any client-supplied `X-Client-ID`, `X-Tenant-ID` and `X-Cell-ID` before
   forwarding to the router.
5. THE edge SHALL reject requests with underscores in header names
   (`headers_with_underscores_action: REJECT_REQUEST`), use the remote address
   for `X-Forwarded-For`, and strip the port from the Host before matching.

### Requirement 4: Only the edge reaches the router; only the router reaches cells

#### Acceptance criteria

1. THE router's tenant port SHALL NOT be published on the host; it SHALL be
   reachable only on the internal `edge` Docker network.
2. THE cells' load balancers SHALL stay reachable only on the `cells` Docker
   network (built). Any container on that network can still reach them; this
   is a known demo limitation. Production would use mTLS from router to cells.

### Requirement 5: The tenant app checks the router-set tenant

#### Acceptance criteria

1. Every tenant SHALL run the demo app `tenant-app` in every cell (shared and
   dedicated).
2. IF a request's `X-Tenant-ID` differs from the app's `TENANT_ID` THEN THE
   app SHALL respond `403 tenant_mismatch` (detects misrouting or a bypassed
   router).
3. THE app SHALL answer `GET /healthz` (and `GET $HEALTH_PATH` when set) with
   200 for probes, and every other
   request with JSON containing tenant, cell, pod, client ID, method, path and
   a JSON echo of the request body.

### Requirement 6: Demonstrate it

#### Acceptance criteria

1. WHEN the smoke test (`smoke/`) runs IT SHALL check, for every active tenant,
   that its own certificate gets 200 from the expected cell, and for the demo
   pair (tenant-a, acme):
   * no certificate → TLS handshake refused;
   * tenant-a's certificate with acme's Host → `403 tenant_mismatch`;
   * a forged `X-Tenant-ID: acme` with tenant-a's certificate and Host →
     served as tenant-a;
   * a header named `x_tenant_id` → `400`.
