# Tenant routing — Requirements

## Introduction

The tenant router is the single entry point for tenant traffic in the
multi-tenant application. Clients call a JSON-over-HTTP API at
`http://<tenant>.<BASE_DOMAIN>/…`. The router decides which cell (Kubernetes
cluster) owns the tenant and reverse-proxies the request there, unchanged
apart from routing headers. Many tenants share a cell; high-load tenants have a
dedicated cell. Clients never need to know which cell serves them.

## Non-goals

* Routing on anything other than the Host subdomain (no tenant header, JSON
  body, path, query, cookie or JWT-claim routing). Decided 2026-12-23; this
  demo will not support other routing keys.
* Cross-cell failover or load balancing a tenant across cells.
* Authenticating callers. The Host label is a routing **claim**, not proof of
  identity; proving a caller may act for the tenant is specified in
  [tenant-isolation](../tenant-isolation/requirements.md).
* Inspecting, transforming or validating request/response bodies.

## Requirements

### Requirement 1: Identify the tenant

**User story:** As a tenant's API client, I want to call my own hostname, so
that my requests reach my data without knowing the topology.

#### Acceptance criteria

1. WHEN a request's Host is `<label>.<BASE_DOMAIN>` (optionally with a port
   and/or a trailing dot, any letter case) THE router SHALL use the lowercase
   `<label>` as the tenant ID.
2. THE router SHALL accept a tenant ID only if it is a DNS label matching
   `^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`.
3. IF the Host is not exactly one label under `BASE_DOMAIN` (bare base domain,
   multiple labels, other domain, invalid label) THEN THE router SHALL respond
   `400 tenant_not_identified`.
4. THE router SHALL take the tenant ID only from the Host. It SHALL NOT read
   the tenant from `TENANT_HEADER` (default `X-Tenant-ID`) or any other
   client-supplied header. The removed `TRUST_TENANT_HEADER` option makes the
   router refuse to start if it is set to true.
5. THE router SHALL treat the Host label as a routing claim only: routing a
   request to a tenant's cell SHALL NOT be taken as proof that the caller may
   act for that tenant. The Envoy edge in front of the router checks that
   (see tenant-isolation).

### Requirement 2: Decide whether the tenant can be served

**User story:** As an operator, I want registry state to control traffic
instantly, so that I can suspend tenants, move them and take cells out of
service without redeploying.

#### Acceptance criteria

1. IF no registry snapshot has been loaded yet THEN THE router SHALL respond
   `503 registry_not_ready` with `Retry-After: 2`.
2. IF the tenant is not in the snapshot THEN THE router SHALL respond
   `404 unknown_tenant`.
3. IF the tenant state is `suspended` THEN THE router SHALL respond
   `403 tenant_suspended`.
4. IF the tenant state is `migrating` THEN THE router SHALL respond
   `503 tenant_migrating` with `Retry-After: 5`.
5. IF the tenant state is any other non-`active` value THEN THE router SHALL
   respond `503 tenant_unavailable` with `Retry-After: 5`.
6. IF the tenant's cell is missing from the snapshot THEN THE router SHALL
   respond `500 cell_missing`.
7. IF the cell status is `down` THEN THE router SHALL respond `503 cell_down`
   with `Retry-After: 10`.
8. IF the cell is failing health checks THEN THE router SHALL respond
   `503 cell_unhealthy` with `Retry-After: 5`.
9. WHILE a cell is `draining` THE router SHALL keep routing its existing
   tenants normally.
10. THE router SHALL NOT route a tenant to any cell other than the one the
    registry assigns (no failover).
11. THE router SHALL make routing decisions from the in-memory snapshot only,
    without querying the database on the request path.

### Requirement 3: Proxy to the cell

**User story:** As a tenant workload in a cell, I want to receive the original
request plus trustworthy tenant/cell context, so that the cell's ingress can
route it and the app knows who is calling.

#### Acceptance criteria

1. WHEN a request passes all checks THE router SHALL reverse-proxy it to the
   cell's `endpoint`, preserving method, path, query and body.
2. THE router SHALL preserve the original Host header on the upstream request
   (the cell's ingress routes on it).
3. THE router SHALL set `TENANT_HEADER` to the resolved tenant ID and
   `X-Cell-ID` to the cell ID on the upstream request, overwriting any
   client-supplied values.
4. THE router SHALL set `X-Forwarded-For`, `X-Forwarded-Host` and
   `X-Forwarded-Proto` on the upstream request.
5. THE router SHALL add `X-Cell-ID` to the proxied response.
6. THE router SHALL stream responses without buffering (SSE, chunked) and
   support protocol upgrades (e.g. WebSocket) through its response wrapper.
7. IF the cell endpoint is not a valid absolute URL THEN THE router SHALL
   respond `500 bad_cell_endpoint`.
8. IF the cell does not send response headers within `PROXY_TIMEOUT` THEN THE
   router SHALL respond `504 upstream_error`.
9. IF the upstream connection fails THEN THE router SHALL respond
   `502 upstream_error`.
10. IF the client cancels the request THEN THE router SHALL record status `499`.
11. THE router SHALL remove from the upstream request any client header whose
    name matches `TENANT_HEADER` or `X-Cell-ID` when `_` is read as `-`
    (e.g. `x_tenant_id`), so backends that treat the two as the same cannot
    receive a forged value.

### Requirement 4: Error contract

**User story:** As an API client, I want machine-readable errors, so that I can
retry or surface them correctly.

#### Acceptance criteria

1. THE router SHALL return every error it generates as
   `Content-Type: application/json` with body
   `{"error": "<code>", "message": "<text>"}` and `Cache-Control: no-store`.
2. THE router SHALL keep error codes stable; the full set is:
   `tenant_not_identified`, `registry_not_ready`, `unknown_tenant`,
   `tenant_suspended`, `tenant_migrating`, `tenant_unavailable`,
   `cell_missing`, `cell_down`, `cell_unhealthy`, `bad_cell_endpoint`,
   `upstream_error`.
3. THE router SHALL use the error code as the `reason` label of
   `router_requests_total` (successful proxying uses `proxied`).
