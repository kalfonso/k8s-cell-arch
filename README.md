# Local Kubernetes cell-based architecture demo

This project is a local practice demo of the Kubernetes cell architecture following [AWS guidance for EKS](https://github.com/aws-solutions-library-samples/guidance-for-cell-based-architecture-for-amazon-eks). It uses two shared K8s cluster and a dedicated one. It implements a cell-router to route tenants requests
to the corresponding K8s cluster.

This demo uses **k3d** for the K8s clusters. There's a k3s cluster for every
**cell**. An **Envoy edge** service authenticates every request
with a client certificate using a certificate authority per tenant. 
A **Go tenant router** then queries a **PostgreSQL
tenant registry** and sends the request to the K8s cell for that tenant.

* Most tenants run on **shared K8s cells** (per tenant namespace, with quotas and
  network policy).
* High-load tenants get a **dedicated K8s cell**.
* A tenant can be moved from a shared cell to its own cell with one command.

```
              https://<tenant>.app.localhost:8443  (client certificate required)
                                     │
                         ┌───────────▼────────────┐
                         │  Envoy edge            │  TLS 1.3, X25519MLKEM768,
                         │  mTLS (per-tenant CA), │  ML-DSA-65 certificates;
                         │  cert tenant == Host?  │  403 tenant_mismatch
                         └───────────┬────────────┘
        docker network "edge"        │  (router has no host port)
                         ┌───────────▼────────────┐      ┌──────────────────┐
                         │  tenant router (Go)    │◄─────│  PostgreSQL       │
                         │  in-memory snapshot,   │LISTEN│  tenant registry  │
                         │  health checks, proxy  │NOTIFY│  cells / tenants  │
                         └──┬─────────┬─────────┬─┘      └──────────────────┘
        docker network      │         │         │
        "cells"             ▼         ▼         ▼
                ┌────────────┐ ┌────────────┐ ┌──────────────────┐
                │ shared-1   │ │ shared-2   │ │ dedicated-acme   │   k3d clusters
                │ tenant-a   │ │ tenant-c   │ │ acme (3 replicas)│   (k3s in Docker,
                │ tenant-b   │ │ tenant-d   │ │                  │    on any Docker engine)
                └────────────┘ └────────────┘ └──────────────────┘
```

## Why cells for a multi-tenant application

The demo is a multi-tenant application hosted on several Kubernetes
clusters. Each cluster is a **cell**: an independent failure domain. Each tenant
is pinned to exactly one cell.

* **Not a cluster per tenant.** One cluster for every tenant gives the
  strongest isolation, but it multiplies the clusters to upgrade, patch,
  monitor and be on call for. Most tenants share a cell instead, isolated by
  namespace, quota and network policy.
* **Dedicated cells for heavy tenants.** A high-load tenant can
  run on a dedicated K8s cluster (cell), to prevent it from affecting its neighbours. In this demo, you can move it with one commande: (`make promote`).
* **Blast-radius containment.** A failing K8s cell affects only a subset of the tenants.
  For this demo, the router does not fail-over a tenant to another cell.
* **One entry point.** Clients call `https://<tenant>.<domain>/…` (JSON over
  HTTP). The router picks the cell from the Host subdomain.
* **Host validation.** The Host header can be spoofed. Envoy
  checks that the caller's client certificate was issued by that
  tenant's CA (see [Tenant isolation](#tenant-isolation)).

### Related: AWS guidance for cell-based architecture on Amazon EKS

[Guidance for Cell-Based Architecture for Amazon EKS](https://github.com/aws-solutions-library-samples/guidance-for-cell-based-architecture-for-amazon-eks)
is AWS's reference implementation of cells on EKS. In it, each cell is an EKS
cluster with its own node group, Karpenter and ALB, confined to one
Availability Zone. Route 53 weighted records spread traffic across identical
cells, and Application Recovery Controller adds readiness checks and zonal
shift. It is deployed with Terraform.

This project shows a complementary pattern, run locally:

| | AWS EKS guidance | This demo |
|---|---|---|
| Cell | EKS cluster per AZ | k3d (k3s) cluster in Docker |
| Traffic to cells | Route 53 weighted DNS across identical cells | Tenant-aware Go router; each tenant pinned to one cell |
| Cell membership | any cell can serve a request | registry maps tenant → cell (shared or dedicated) |
| Health | Route 53 health checks, ARC | router's active probes through each cell's ingress |
| Tenant authentication | (not covered) | Envoy mTLS with a post-quantum root CA per tenant |
| Moving load | shift weights / zonal shift | `make promote` moves a tenant to a dedicated cell |
| Runs on | AWS (Terraform) | a laptop (Docker + k3d) |

The router in this demo is what you would add in front of EKS cells when tenants are
pinned to cells rather than spread evenly across cells.

## Specs and contributing

* [`specs/`](specs/README.md): requirements, design and task list for every
  feature (tenant routing, registry, health checks, provisioning, onboarding,
  promotion, operational controls, observability). Start here before changing
  behaviour or adding features.
* [`AGENTS.md`](AGENTS.md): conventions for AI agents and contributors:
  invariants, commands, coding rules and git branch naming
  (`ksague/yyyy-mm-dd/<feature-name>`). `CLAUDE.md` points to it.

## Prerequisites

| Tool | Install |
|---|---|
| Stack to run (Docker engine) | validate is running |
| mise | any method from [mise: Getting started](https://mise.jdx.dev/getting-started.html) |
| dependencies | `mise install` |

**Resources:** each cell is about 0.5–1 GB of RAM. The default topology (3
cells) runs comfortably with 8 GB allocated to the Docker infrastructure.

## Quick start

```bash
make up          # images → registry → PKI → cells → tenants → router → edge → smoke test
                 # (≈3–5 min the first time)
```

Then:

```bash
make curl T=tenant-a                 # tenant-a's certificate → served by shared-1 (see X-Cell-ID)
make curl T=acme                     # acme's certificate → served by dedicated-acme
make curl T=acme CERT=tenant-a       # tenant-a's certificate for acme's host → 403 tenant_mismatch
scripts/tcurl.sh acme /orders -X POST -H 'Content-Type: application/json' -d '{"id":1}'
make registry                        # router's live view: cells, health, tenants
```

Every tenant runs the demo app (`apps/tenant-app`). It responds with JSON over HTTP including: the
tenant, cell and pod that served the request, the caller's certificate identity
(`client_id`), and an echo of a JSON body. It refuses any request whose
`X-Tenant-ID` isn't its own tenant.

`make curl` runs curl inside the `cell-router/tools` image, because macOS's curl
(LibreSSL) has neither ML-DSA nor ML-KEM. With curl built against
OpenSSL ≥ 3.5:

```bash
curl --cacert pki/edge/ca.crt \
     --cert pki/tenants/acme/users/demo.crt --key pki/tenants/acme/users/demo.key \
     https://acme.app.localhost:8443/
```

> `*.localhost` resolves to 127.0.0.1 in curl, Chrome and Firefox. Otherwise use
> `--connect-to ::127.0.0.1:8443` (keeps the right Host and TLS server name).

## Things to try

```bash
# 1. Blast-radius containment: take a whole cell down
make cell-stop CELL=shared-1
make smoke            # tenant-a/b → 503 (cell_unhealthy); every other tenant still 200
make cell-start CELL=shared-1

# 2. Onboard a tenant (auto-placed on the least-loaded shared cell with capacity)
make onboard T=globex
make onboard T=initech TIER=premium CELL=shared-2

# 3. A tenant outgrows the shared cell: give it its own cluster
make promote T=tenant-c          # creates dedicated-tenant-c, deploys, cuts over, cleans up
make events                      # audit trail of the move

# 4. Scale out shared capacity
make add-cell CELL=shared-3

# 5. Tenant isolation (see "Tenant isolation" below)
make curl T=acme CERT=tenant-a   # 403 tenant_mismatch: the certificate is tenant-a's
make cert T=acme U=alice         # another acme client certificate (pki/tenants/acme/users/alice.*)

# 6. Registry-driven controls (the router reacts within milliseconds via NOTIFY)
make suspend T=tenant-b          # 403
make resume  T=tenant-b
make cell-drain CELL=shared-2    # keeps serving, no new placements
make cell-down  CELL=shared-2    # 503 for its tenants
make cell-up    CELL=shared-2
```

`make help` lists every target.

## Layout

```
.
├── AGENTS.md                 instructions for AI agents and contributors (CLAUDE.md → AGENTS.md)
├── specs/                    feature specs: requirements.md, design.md, tasks.md per feature
├── docker-compose.yml        postgres + router + Envoy edge (router joins the "cells" network)
├── edge/envoy.yaml           Envoy edge: TLS, mTLS via SPIFFE validator, Lua tenant ↔ Host check
├── apps/tenant-app/          demo workload every tenant runs (Go)
├── smoke/                    end-to-end smoke test (Go: ML-KEM + ML-DSA mTLS, reads the registry)
├── tools/                    tools image (OpenSSL 3.5, curl, jq) + pki.sh (demo PKI)
├── pki/                      generated: edge CA, one root CA per tenant, client certs (git-ignored)
├── Makefile                  everything you run
├── db/init/
│   ├── 001_schema.sql        cells, tenants, tenant_events, triggers, read-only role
│   └── 002_seed.sql          demo topology
├── router/                   Go tenant router
│   ├── cmd/router/main.go    wiring, admin server, -healthcheck flag
│   └── internal/
│       ├── config/           env configuration
│       ├── registry/         snapshot loader + LISTEN/NOTIFY (lib/pq)
│       ├── health/           active cell health checks with thresholds
│       ├── proxy/            tenant resolution + routing + reverse proxy
│       └── metrics/          Prometheus text metrics
├── k3d/cell.yaml.tmpl        k3d cluster template for a cell
├── k8s/
│   ├── cell-system/          per-cell health endpoint (/__cell/healthz via the cell's ingress)
│   └── tenant/               per-tenant namespace, quota, limits, netpol, app, ingress
└── scripts/                  create-cells, deploy-tenants, onboard, promote, pki, tcurl,
                              add-shared-cell, remove-cell, set-state, teardown
```

## Tenant isolation

The Host says which tenant a request is *for*. Anyone can send any Host, so
the Host is a claim, not proof. The proof is a **client certificate issued by
that tenant's own root CA**, checked by the Envoy edge on every request. Details:
[`specs/tenant-isolation`](specs/tenant-isolation/design.md).

| Request | Result |
|---|---|
| acme's certificate, Host `acme.app.localhost` | forwarded to the router → acme's cell |
| no client certificate | TLS handshake refused (`certificate required`) |
| tenant-a's certificate, Host `acme.app.localhost` | `403 tenant_mismatch` from Envoy |
| a certificate for acme's identity signed by another CA | TLS handshake refused (SPIFFE validator) |
| `X-Tenant-ID: acme` from the client | removed by Envoy; the router sets its own |
| header `x_tenant_id` | `400` from Envoy (HTTP/2: stream reset) |

* **Per-tenant root CA.** Each tenant is its own SPIFFE trust domain,
  `<tenant>.tenants.app.localhost`. Client certificates carry
  `spiffe://acme.tenants.app.localhost/user/<user>` and are valid for 7 days.
  Envoy's SPIFFE validator checks each certificate only against its own
  tenant's CA.
* **Tenants are data.** `edge/envoy.yaml` has no per-tenant entries. The
  trust bundle `pki/sds/tenant-trust.yaml` is generated from the registry, and
  Envoy reloads it without a restart (`make onboard` does this).
* **Post-quantum.** TLS 1.3 with hybrid **X25519MLKEM768** key exchange, and
  **ML-DSA-65** for the edge, CA and client certificates. Set `PKI_ALG=P-384`
  for ECDSA instead (run `make pki-clean pki` to regenerate). Envoy needs
  ML-DSA keys in seed-only form and `mldsa65` in `signature_algorithms`; both
  are handled here.
* Moving a tenant to another cell (`make promote`) doesn't change its
  certificates.
* The demo CA keys are unencrypted files under `pki/`. That's for the demo only.

## How a request is routed

0. **Authenticate at the edge** (Envoy, above): the client certificate's
   tenant must equal the Host's tenant.
1. **Identify the tenant** from the Host: `tenant-a.app.localhost` → `tenant-a`.
   The tenant is never read from a header.
2. **Look the tenant up** in the in-memory registry snapshot. The request path
   never touches Postgres.
3. **Check the tenant's state**: `suspended` → 403, `migrating` → 503 with `Retry-After`.
4. **Check the cell**: administratively `down`, or failing health checks → 503.
5. **Proxy** to `http://k3d-<cell>-serverlb:80`, keeping the original Host
   (the cell's ingress controller routes on it) and setting `X-Tenant-ID`, `X-Cell-ID` and
   `X-Forwarded-*`. A client-supplied `X-Tenant-ID` is always overwritten.

Error responses are JSON (`{"error":"tenant_migrating","message":...}`) with a
stable `error` code, which also appears as the `reason` label in metrics.

**No cross-cell failover, on purpose.** A tenant's data lives in its home cell.
Sending its traffic to another cell would make that cell share its failure.
Resilience inside a cell comes from replicas. Moving a tenant is a deliberate
operation (`promote`).

### Keeping the registry fresh

Triggers on `cells` and `tenants` call `pg_notify('registry_changed')`. The router
holds a `LISTEN` connection and reloads the full snapshot (one consistent
read-only transaction) on every notification, after every reconnect, and every
`REFRESH_INTERVAL` as a safety net. If Postgres goes away, the router **keeps
routing with the last good snapshot**.

### Health checks

Every `HEALTH_INTERVAL`, the router probes `GET <cell>/__cell/healthz`. That
path goes through the cell's load balancer and ingress controller (the one
k3s installs by default) to a small deployment in `cell-system` (`tenant-app`
with `HEALTH_PATH=/__cell/healthz`), so a pass means the whole path works. A cell turns
unhealthy after `UNHEALTHY_THRESHOLD` consecutive failures and healthy again
after `HEALTHY_THRESHOLD` consecutive successes. A newly registered cell is
probed straight away.

## Router configuration

| Env var | Default | Meaning |
|---|---|---|
| `DATABASE_URL` | (required) | registry DSN (compose uses the read-only `router_ro` role) |
| `LISTEN_ADDR` | `:8080` | tenant traffic (from the edge only; not published on the host) |
| `ADMIN_ADDR` | `:9090` | `/healthz`, `/readyz`, `/debug/registry`, `/metrics` |
| `BASE_DOMAIN` | `app.localhost` | tenant = first label of `<tenant>.<BASE_DOMAIN>` |
| `TENANT_HEADER` | `X-Tenant-ID` | header the router sets on the upstream request |
| `REFRESH_INTERVAL` | `30s` | periodic full reload |
| `HEALTH_PATH` | `/__cell/healthz` | cell probe path |
| `HEALTH_INTERVAL` / `HEALTH_TIMEOUT` | `5s` / `2s` | probe cadence and timeout |
| `UNHEALTHY_THRESHOLD` / `HEALTHY_THRESHOLD` | `2` / `1` | transitions |
| `PROXY_TIMEOUT` | `30s` | upstream response-header timeout |
| `LOG_LEVEL` | `info` | `debug` logs every request |

## The registry

* `cells(id, kind shared|dedicated, endpoint, kube_context, status active|draining|down, max_tenants)`
* `tenants(id, name, tier standard|premium|dedicated, cell_id, state active|migrating|suspended)`
* `tenant_events`: an audit row for every create, move, state change and delete (written by trigger)
* `cell_capacity` view: tenants per cell and free slots, used for placement

The database enforces these rules, not just the scripts: a **dedicated cell
holds at most one tenant**, a **shared cell respects `max_tenants`** (with row
locking, so concurrent onboarding can't overfill a cell), and **tenant IDs are
DNS labels** (each one is also a namespace name and a hostname).

`make psql` opens a shell on the registry.

## Tier sizing (per tenant namespace)

| Tier | Replicas | Quota (CPU / memory) | Where |
|---|---|---|---|
| standard | 1 | 1 / 1Gi | shared cell |
| premium | 2 | 2 / 2Gi | shared cell |
| dedicated | 3 | 8 / 8Gi | own cell (2 agent nodes) |

Change these in `tier_sizing` in `scripts/lib.sh`, then run `make tenants`.

## Promotion in detail

`scripts/promote-tenant.sh <tenant>`:

1. creates k3d cluster `dedicated-<tenant>` and installs `cell-system`
2. registers the cell and deploys the tenant there (traffic still goes to the old cell)
3. waits until the router reports the new cell healthy. **If it doesn't, the
   script stops here and the tenant is untouched.**
4. sets the tenant to `migrating` (requests get 503 + `Retry-After`)
5. runs `scripts/hooks/migrate-data.sh`, if present (see the `.example`), to copy state
6. in one transaction, points the tenant at the new cell and sets it `active`
7. checks through the router that requests land on the new cell, then deletes
   the old namespace (`--keep-old` to keep it)

If anything fails after step 4, the tenant goes back to its old cell and tier.
To clean up a failed promotion, run `scripts/remove-cell.sh dedicated-<tenant>`.

## Tests

```bash
make test               # unit tests: routing, rejections, spoofing, resolver, health thresholds
make test-integration   # registry against a throwaway Postgres with the real schema:
                        # NOTIFY-driven reload, dedicated-cell constraint
```

## Troubleshooting

* **`make up` stops at "creating k3d cluster"**: check your Docker engine is
  running and has enough memory. `k3d cluster list` shows partial clusters; `make clean` resets everything.
* **503 `cell_unhealthy` for every tenant in a cell**: `make registry` shows
  the last probe error. Check `kubectl --context k3d-<cell> -n cell-system get pods,ingress`
  and that the cell's ingress controller is running
  (`kubectl --context k3d-<cell> -n kube-system get pods`).
* **404 `unknown_tenant`**: the tenant isn't in the registry (`make psql`,
  `SELECT * FROM tenants;`).
* **Port 8443, 5432, 9090 or 9901 already in use**: change the left side of
  the port mappings in `docker-compose.yml`. (`make curl` and the scripts talk
  to the edge over the Docker network, so they keep working.)
* **`curl: (56) … certificate required`**: no client certificate was sent.
  Use `make curl` or pass `--cert/--key`.
* **`403 tenant_mismatch`**: the certificate belongs to another tenant than
  the Host.
* **TLS errors with your own curl**: it needs OpenSSL ≥ 3.5 for ML-DSA. Use
  `make curl`, or switch to `PKI_ALG=P-384`.
* **Router logs**: `make logs`. Set `LOG_LEVEL=debug` in compose to log every request.

## Moving toward production

* Run the router and the Envoy edge as several replicas behind an L4 load
  balancer. Both are stateless, so this is straightforward.
* Keep each tenant's root CA offline or in an HSM, issue from an intermediate,
  and enrol users through an identity service rather than a script.
* Use mTLS between the router and the cells, so a cell accepts tenant traffic
  only from the router.
* Store the registry in a managed Postgres with a replica. The router already
  tolerates outages.
* Deploy cells with GitOps (an Argo CD ApplicationSet with a cluster
  generator) instead of `kubectl apply` from scripts.
* Replace the dev passwords in `001_schema.sql` / compose with secrets.
