# Local Kubernetes cell-based architecture demo

A local copy of a cell-based architecture, running on **OrbStack + k3d**. Every
**cell** is its own k3s cluster. A **Go tenant router** reads a **PostgreSQL
tenant registry** and sends each request to the cell that owns its tenant.

* Most tenants share **shared cells** (one namespace each, with quotas and
  network policy).
* High-load tenants get a **dedicated cell** (a whole cluster to themselves).
* A tenant can be moved from a shared cell to its own cell with one command.

```
                      http://<tenant>.app.localhost:8080
                                     │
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
                │ tenant-b   │ │ tenant-d   │ │                  │    on OrbStack)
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
* **Dedicated cells for heavy tenants.** A high-scale or high-load tenant can
  have a whole cluster to itself, so it can't starve its neighbours. Moving it
  there is one command (`make promote`).
* **Blast-radius containment.** A failing cell affects only its own tenants.
  The router never fails a tenant over to another cell.
* **One entry point.** Clients call `https://<tenant>.<domain>/…` (JSON over
  HTTP) and never see the topology. The router picks the cell from the Host
  subdomain only, by design.
* **The Host is a claim, not proof.** Anyone can send any Host. Protection
  comes from the tenant's cell checking that the caller's credential was
  issued for that tenant (planned: see
  [`specs/tenant-isolation`](specs/tenant-isolation/requirements.md)).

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
| Moving load | shift weights / zonal shift | `make promote` moves a tenant to a dedicated cell |
| Runs on | AWS (Terraform) | a Mac (OrbStack + k3d) |

The router here is what you would add in front of EKS cells when tenants are
pinned to cells rather than spread across all of them.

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
| OrbStack (Docker engine) | already installed: just make sure it's running |
| k3d ≥ 5.6 | `brew install k3d` |
| kubectl | `brew install kubectl` |
| curl, make | ship with macOS |
| jq (optional, prettier output) | `brew install jq` |

OrbStack's own Kubernetes can stay on or off. This project uses k3d clusters
on OrbStack's Docker engine, because OrbStack runs only one built-in cluster.

**Resources:** each cell is about 0.5–1 GB of RAM. The default topology (3
cells) runs comfortably with 8 GB allocated to OrbStack (OrbStack → Settings →
System → Memory limit).

## Quick start

```bash
make up          # registry → cells → tenants → router → smoke test (≈3–5 min the first time)
```

Then:

```bash
curl -i http://tenant-a.app.localhost:8080/     # served by shared-1 (see X-Cell-ID)
curl -i http://acme.app.localhost:8080/         # served by dedicated-acme
make registry                                   # router's live view: cells, health, tenants
```

The demo app (`traefik/whoami`) echoes the request back, so the response shows
`X-Tenant-ID` / `X-Cell-ID` as the router set them and the pod that answered.

> `*.localhost` resolves to 127.0.0.1 in curl, Chrome and Firefox. If something
> doesn't resolve it, send the Host header yourself:
> `curl -H 'Host: tenant-a.app.localhost' http://localhost:8080/`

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

# 5. Registry-driven controls (the router reacts within milliseconds via NOTIFY)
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
├── docker-compose.yml        postgres + router (router joins the "cells" network)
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
│   ├── cell-system/          per-cell health endpoint (/__cell/healthz via Traefik)
│   └── tenant/               per-tenant namespace, quota, limits, netpol, app, ingress
└── scripts/                  create-cells, deploy-tenants, onboard, promote,
                              add-shared-cell, remove-cell, set-state, smoke-test, teardown
```

## How a request is routed

1. **Identify the tenant** from the Host: `tenant-a.app.localhost` → `tenant-a`.
   (`TRUST_TENANT_HEADER=true` makes the router use `X-Tenant-ID` first. This
   mode is **deprecated** and will be removed: a client can forge the header.)
2. **Look the tenant up** in the in-memory registry snapshot. The request path
   never touches Postgres.
3. **Check the tenant's state**: `suspended` → 403, `migrating` → 503 with `Retry-After`.
4. **Check the cell**: administratively `down`, or failing health checks → 503.
5. **Proxy** to `http://k3d-<cell>-serverlb:80`, keeping the original Host
   (the cell's Traefik routes on it) and setting `X-Tenant-ID`, `X-Cell-ID` and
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
path goes through the cell's own load balancer and Traefik to a small
deployment in `cell-system`, so a pass means the whole path works. A cell turns
unhealthy after `UNHEALTHY_THRESHOLD` consecutive failures and healthy again
after `HEALTHY_THRESHOLD` consecutive successes. A newly registered cell is
probed straight away.

## Router configuration

| Env var | Default | Meaning |
|---|---|---|
| `DATABASE_URL` | (required) | registry DSN (compose uses the read-only `router_ro` role) |
| `LISTEN_ADDR` | `:8080` | tenant traffic |
| `ADMIN_ADDR` | `:9090` | `/healthz`, `/readyz`, `/debug/registry`, `/metrics` |
| `BASE_DOMAIN` | `app.localhost` | tenant = first label of `<tenant>.<BASE_DOMAIN>` |
| `TENANT_HEADER` | `X-Tenant-ID` | header the router sets on the upstream request |
| `TRUST_TENANT_HEADER` | `false` | **deprecated**: accept the tenant from the client header; will be removed |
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

* **`make up` stops at "creating k3d cluster"**: check OrbStack is running and
  has enough memory. `k3d cluster list` shows partial clusters; `make clean` resets everything.
* **503 `cell_unhealthy` for every tenant in a cell**: `make registry` shows
  the last probe error. Check `kubectl --context k3d-<cell> -n cell-system get pods,ingress`
  and that Traefik is running in `kube-system`.
* **404 `unknown_tenant`**: the tenant isn't in the registry (`make psql`,
  `SELECT * FROM tenants;`).
* **Port 8080 or 5432 already in use**: change the left side of the port
  mappings in `docker-compose.yml`. For a different router port, also set
  `ROUTER_URL=http://localhost:<port>` for the scripts.
* **Router logs**: `make logs`. Set `LOG_LEVEL=debug` in compose to log every request.

## Moving toward production

* Run the router as several replicas behind an L4 load balancer (or put Envoy
  in front, driven by the same registry). It's stateless, so this is straightforward.
* Keep the Host as the routing key, and check a verified credential for the
  tenant on every request: in the cell (see `specs/tenant-isolation`), and
  optionally also at the edge for early rejection. Use mTLS between router and cells.
* Store the registry in a managed Postgres with a replica. The router already
  tolerates outages.
* Deploy cells with GitOps (an Argo CD ApplicationSet with a cluster
  generator) instead of `kubectl apply` from scripts.
* Replace the dev passwords in `001_schema.sql` / compose with secrets.
