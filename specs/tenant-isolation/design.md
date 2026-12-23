# Tenant isolation — Design

## Overview

```
client (curl + OpenSSL ≥ 3.5)
  │  TLS 1.3, X25519MLKEM768 key exchange, ML-DSA-65 certs both ways
  │  client cert: spiffe://acme.tenants.app.localhost/user/demo  (issued by acme's root CA)
  ▼
Envoy edge :8443  (edge/envoy.yaml, envoyproxy/envoy:v1.40.2)
  1 TLS: SPIFFE validator picks acme's bundle by trust domain → chain valid?   else handshake refused
  2 Lua: cert tenant (acme) == Host label (acme)?                              else 403 tenant_mismatch
  3 set X-Client-ID = SPIFFE ID; drop client X-Tenant-ID / X-Cell-ID / X-Client-ID
  ▼ plain HTTP on the internal "edge" network
Go router :8080 (no host port)  Host → registry → cell; sets X-Tenant-ID / X-Cell-ID
  ▼ "cells" network
cell Traefik → tenant namespace → tenant-app: X-Tenant-ID == TENANT_ID?       else 403
```

## Threat model

| Attack | What stops it |
|---|---|
| `Host: acme…` with tenant-a's certificate | Lua check: cert tenant `tenant-a` ≠ `acme` → 403 |
| Certificate for `spiffe://acme…` issued by tenant-a's CA | SPIFFE validator checks it against acme's bundle only → handshake refused |
| No certificate / self-signed certificate | Handshake refused |
| `X-Tenant-ID: acme` from the client | Envoy removes it; the router never reads it and overwrites it |
| `x_tenant_id: acme` | Envoy rejects header names with underscores (400); the router also strips look-alikes |
| One HTTP/2 connection carrying requests for several hosts | The Lua check runs per request, not per connection |
| Calling the router directly | No host port; only on the internal `edge` network |
| Calling a cell directly | Only on the `cells` network (demo limitation); the app still checks `X-Tenant-ID` |
| Quantum adversary recording traffic now | Hybrid ML-KEM key exchange |
| Future forgery of signatures | ML-DSA-65 certificates (P-384 fallback until a client supports ML-DSA) |

## PKI (`scripts/pki.sh`, output in `pki/`, git-ignored)

| Item | Path | Notes |
|---|---|---|
| Edge CA | `pki/edge/ca.{key,crt}` | Issues only the edge server certificate; clients pin it with `--cacert` |
| Edge server cert | `pki/edge/server.{key,crt}` | SAN `DNS:*.<BASE_DOMAIN>` |
| Tenant root CA | `pki/tenants/<t>/ca.{key,crt}` | One per tenant; SAN `URI:spiffe://<t>.tenants.<BASE_DOMAIN>` |
| Client cert | `pki/tenants/<t>/users/<u>.{key,crt}` | X.509-SVID, 7 days |
| Trust bundle (SDS) | `pki/sds/tenant-trust.yaml` | Generated; one `trust_domains` entry per tenant CA; replaced atomically |

* Algorithm: `PKI_ALG=ML-DSA-65` (default) or `P-384`.
* All OpenSSL work runs in the `cell-router-tools` image (Alpine,
  OpenSSL 3.5), because macOS ships LibreSSL without ML-DSA.
* CA keys sit on disk unencrypted: demo only. Production would keep each
  tenant root offline or in an HSM, and issue from an intermediate.

## Findings from the prototype (2026-12-23, Envoy 1.40.2 / BoringSSL, OpenSSL 3.5.10)

* ML-DSA-65 server and client certificates work end to end, with
  `X25519MLKEM768` key exchange.
* **ML-DSA private keys must be in seed-only form** for BoringSSL
  (`openssl genpkey -algorithm ML-DSA-65 -provparam ml-dsa.output_formats=seed-only`).
  Otherwise Envoy fails with `PRIVATE_KEY_WAS_NOT_SEED`.
* **`tls_params.signature_algorithms` must include `mldsa65`.** Otherwise
  Envoy's CertificateRequest doesn't offer ML-DSA and the client sends an empty
  certificate.
* The SPIFFE validator refuses the handshake when no client certificate is
  presented, even with `require_client_certificate: false`.
* A validation context delivered by file-based SDS
  (`path_config_source` + `watched_directory`) reloads on an atomic `mv`
  without a restart. File-based SDS needs `node.id` and `node.cluster`.
* Envoy's `jwt_authn` has no ML-DSA support (open issue #49838). That's why the
  credential is a certificate, not a JWT.

## Decisions

| Decision | Reason | Alternatives rejected |
|---|---|---|
| Check at the edge in Envoy | Maintainer decision; Envoy verifies certificates natively | ForwardAuth in each cell |
| Envoy in front of the Go router | Envoy config stays generic; tenants stay data; routing logic unchanged | Envoy replaces the router (needs a control plane, per-tenant config) |
| mTLS client certificates | Verifiable natively in Envoy, including ML-DSA | ML-DSA JWTs (Envoy can't verify them; would need ext_authz) |
| Separate root CA per tenant | Strongest isolation: one tenant's CA can't mint another's identity; matches SPIFFE trust-domain isolation; supports bring-your-own-CA tenants later | Shared root + per-tenant intermediates (any intermediate is valid for every tenant unless name-constrained) |
| ML-DSA-65 with a P-384 fallback | Post-quantum signatures where supported; key exchange is post-quantum either way, which NIST prioritises (IR 8547) | ML-DSA only |
| Lua for the tenant ↔ Host check | One generic rule for all tenants | Per-tenant RBAC rules (per-tenant config) |
| Handshake refusal instead of 401 without a certificate | Behaviour of the SPIFFE validator; standard for mTLS | |

## Buildkite comparison

Buildkite (documented):
* tenant (organization) in the URL path;
* bearer tokens issued per user and limited to selected organizations;
* scopes, expiry (7 days by default), revocation;
* data sharded by organization.

Here:
* tenant in the Host label;
* a client certificate from the tenant's own CA;
* expiry 7 days by default.

The common principle is that the tenant named in the request is a claim, and
the credential must be issued for that tenant. The certificate model is this
project's choice. Sources: [REST API](https://buildkite.com/docs/apis/rest-api),
[API tokens](https://buildkite.com/docs/apis/managing-api-tokens),
[Token security](https://buildkite.com/docs/platform/security/tokens),
[Database migration](https://buildkite.com/docs/pipelines/announcements/database-migration).

## References

[Envoy TLS (PQ defaults)](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/security/ssl) ·
[Envoy SPIFFE validator](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/tls_spiffe_validator_config.proto) ·
[SPIFFE trust domains](https://spiffe.io/docs/latest/spiffe-specs/spiffe_trust_domain_and_bundle/) ·
[NIST IR 8547](https://nvlpubs.nist.gov/nistpubs/ir/2026/NIST.IR.8547.pdf) ·
[Envoy jwt_authn ML-DSA request](https://github.com/envoyproxy/envoy/issues/49838)

## Testing

* `apps/tenant-app` unit tests: tenant mismatch, JSON echo, health.
* Router unit tests: the trusted-header mode is gone; header look-alikes are stripped.
* `make smoke`: Requirement 6 cases through the real edge. A Go program
  (`smoke/`): Go 1.27's `crypto/tls` does X25519MLKEM768 and ML-DSA-65 client
  certificates (seed-only PKCS#8 keys) natively, so it runs on the host with
  no curl container. It reads tenants from the registry as `router_ro`.
  Without local Go, `make smoke` runs it in `golang:1.27-alpine` on the edge
  network.
* `smoke/` unit tests: a fake edge with each flaw switched on (no-cert
  accepted, cross-tenant served, header trusted, underscore passed, wrong
  cell) must fail the run; `EdgeClient` against a local mTLS server.
