# AGENTS.md

Instructions for AI coding agents (and humans) working in this repository.
Read this file before making any change. `README.md` is the user-facing guide;
`specs/` is the source of truth for behaviour.

## What this project is

A **local demo** of a cell-based architecture for a **multi-tenant application** on
Kubernetes, running locally with k3d on any Docker engine.

* A **cell** is one Kubernetes cluster (a k3d/k3s cluster in Docker).
* Most tenants share **shared cells**: one namespace per tenant, with quotas,
  limits and network policy. We deliberately do **not** run one cluster per
  tenant: that would multiply operational and on-call load.
* High-scale or high-load tenants get a **dedicated cell** (a whole cluster to
  themselves) and can be moved there with one command (`make promote`).
* A **Go tenant router** (`router/`) takes HTTP (JSON API) requests, works out
  the tenant, looks up its cell in an in-memory snapshot of a **PostgreSQL
  tenant registry**, and reverse-proxies to that cell's ingress.

Reference architecture this demo relates to (AWS, EKS, Route 53):
<https://github.com/aws-solutions-library-samples/guidance-for-cell-based-architecture-for-amazon-eks>

This is a demo. Prefer clarity and correctness over features.

## Repository map

| Path | What it is |
|---|---|
| `router/` | Go module `github.com/example/cell-router/router` (Go 1.27, only dependency `github.com/lib/pq`) |
| `edge/envoy.yaml` | Envoy edge (v1.40.2): TLS 1.3 + ML-KEM, mTLS (SPIFFE validator, per-tenant CA via SDS file), Lua tenant ↔ Host check |
| `apps/tenant-app/` | demo workload every tenant runs (Go, stdlib only) |
| `smoke/` | end-to-end smoke test (Go module; `lib/pq` to read the registry as `router_ro`) |
| `tools/` | tools image (OpenSSL 3.5, curl, jq) and `pki.sh`; macOS LibreSSL lacks ML-DSA |
| `pki/` | generated demo PKI (git-ignored) |
| `router/cmd/router/main.go` | wiring, admin server, `-healthcheck` flag |
| `router/internal/config` | env-var configuration |
| `router/internal/registry` | snapshot loader, LISTEN/NOTIFY freshness |
| `router/internal/health` | active cell health checks with thresholds |
| `router/internal/proxy` | tenant resolution, routing decisions, reverse proxy, JSON errors |
| `router/internal/metrics` | hand-written Prometheus text metrics |
| `db/init/` | registry schema (`001_schema.sql`) and demo seed (`002_seed.sql`) |
| `k3d/cell.yaml.tmpl` | k3d cluster template for one cell |
| `k8s/cell-system/` | per-cell health endpoint (`/__cell/healthz`) |
| `k8s/tenant/` | per-tenant namespace, quota, limits, netpol, app, ingress |
| `scripts/` | bash ops scripts; `lib.sh` holds shared helpers |
| `Makefile` | the entry point for everything (`make help`) |
| `specs/` | feature specs (requirements, design, tasks) — see `specs/README.md` |

## Commands

```bash
make help              # list targets
make test              # router, tenant-app and smoke unit tests (local Go, else a golang:1.27 container)
make test-integration  # registry tests against a throwaway Postgres with the real schema
make up                # full local environment (needs a running Docker engine; tools from mise install)
make smoke             # one request per tenant through edge + router, plus isolation checks
make curl T=acme       # call a tenant through the edge with its client certificate
make registry          # router's live view (/debug/registry)
make clean             # delete all cells, containers and data
```

Inside `router/`: `go build ./...`, `go vet ./...`, `gofmt -l .`, `go test ./...`.

Run `make test` before you say a router change is done. Run
`make test-integration` for any change to `db/init/` or `internal/registry`.
Only run `make up` / `make clean` when the task needs a live environment: they
create and delete k3d clusters and Docker volumes.

## Workflow: specs first

1. Find the spec in `specs/` for the area you are changing (index:
   `specs/README.md`). For a new feature, copy `specs/_template/` to
   `specs/<feature-name>/`.
2. Update `requirements.md` (EARS statements) and `design.md` **before** or
   together with the code. A behaviour change without a spec change is
   incomplete.
3. Track the work in that spec's `tasks.md`; tick tasks off as they land.
4. Keep `README.md` in step with user-visible changes (commands, env vars,
   error codes, tables).

## Invariants — do not break these

These are deliberate design decisions. Changing one needs an explicit decision
from the maintainer, recorded in the relevant spec.

* **Tenant identification is only** the Host subdomain
  (`<tenant>.<BASE_DOMAIN>`, exactly one label). Never read the tenant from a
  client header (`TRUST_TENANT_HEADER` was removed). Do not add routing on the
  JSON body, paths, query strings, cookies or JWT claims. This is final.
* **The Host label is a claim, not authentication.** The Envoy edge proves a
  caller may act for a tenant: client certificate from that tenant's root
  CA, checked against the Host on every request (specs/tenant-isolation).
  Never treat "the request was routed here" as authorization.
* **Only the edge reaches the router** (no host port for `:8080`); keep it
  that way. Keep `edge/envoy.yaml` free of per-tenant entries.
* **Tenants are data, not config.** Onboarding is a registry row; do not
  introduce per-tenant proxy config that must be pushed centrally.
* **The request path never touches Postgres.** Routing reads only the
  in-memory snapshot (`atomic.Pointer`). The router keeps routing on the last
  good snapshot during a registry outage.
* **No cross-cell failover.** A tenant's data lives in its home cell; an
  unhealthy or down cell returns 503 for its tenants. Moving a tenant is a
  deliberate operation (`promote`).
* **The router always overwrites** the tenant header and `X-Cell-ID` on the
  upstream request. A client can never pick its tenant downstream.
* **Error responses are JSON** `{"error": "<code>", "message": "..."}` with
  stable codes; the code is also the `reason` metric label. Never rename an
  existing code; add new ones and document them in
  `specs/tenant-routing/requirements.md` and the README.
* **The database enforces registry rules** (dedicated cell ≤ 1 tenant, shared
  cell ≤ `max_tenants` with row locking, IDs are DNS labels). Do not move these
  checks into scripts only.
* **The router uses the read-only `router_ro` role.** Writes happen only from
  the ops scripts.
* **Deploy before register.** Scripts deploy workloads before the registry row
  points traffic at them; promotion aborts before cut-over if the new cell is
  not healthy.

## Coding conventions

### Go (`router/`)

* Standard library first. Do not add dependencies without a clear need; the
  module has exactly one (`lib/pq`) on purpose (metrics are hand-written to
  avoid the Prometheus client).
* `gofmt` and `go vet` clean. Package doc comments on every package.
* Logging: `log/slog` JSON, structured key/value pairs, a `component` field
  per subsystem. Per-request logs at debug; 5xx at warn.
* Configuration only through env vars in `internal/config`, with defaults and
  validation; add every new var to the README's configuration table.
* Concurrency: snapshots are immutable after load — never mutate one.
  Protect shared maps with a mutex; prefer `atomic` for counters.
* Tests: table-driven, `httptest` fake cells, no network beyond loopback. Tests
  that need Postgres skip unless `TEST_DATABASE_URL` is set.

### SQL (`db/init/`)

* The schema runs only on the first start of the Postgres volume. After
  editing it, recreate the volume (`make clean && make up`) or apply the change
  by hand.
* Every change to `cells` / `tenants` must keep the `registry_changed` NOTIFY
  triggers and the `tenant_events` audit trigger working.

### Bash (`scripts/`)

* `source "$(dirname "$0")/lib.sh"` (gives `set -euo pipefail` and helpers).
* Pass values to SQL only through `psql_q -v name=value` and `:'name'`. Never
  interpolate shell variables into SQL text.
* Scripts are idempotent where possible and validate IDs with `valid_id`.
* Manifests are templates with `__KEY__` placeholders, rendered by `render`.

### Kubernetes manifests (`k8s/`)

* Tenant namespaces keep: restricted Pod Security, ResourceQuota, LimitRange,
  default-deny ingress NetworkPolicy, non-root read-only containers.
* Tier sizing lives in `tier_sizing` in `scripts/lib.sh` and the README table.

## Git conventions

* **Branch names must be `ksague/yyyy-mm-dd/<feature-name>`**, where the date
  is the day the branch is created and `<feature-name>` is lowercase
  kebab-case, ideally matching the spec folder name.
  Example: `ksague/2026-12-23/tenant-routing-timeouts`.
* Never commit directly to `main`; create a branch first.
* Small, focused commits with imperative subjects (`router: return 504 on
  upstream header timeout`). Prefix with the area: `router`, `registry`,
  `scripts`, `k8s`, `db`, `specs`, `docs`.
* Do not commit secrets, `scripts/hooks/migrate-data.sh`, build output
  (`router/bin/`) or test artifacts (see `.gitignore`).

## Security notes

* The passwords in `docker-compose.yml` and `001_schema.sql` are dev-only
  demo values. Do not reuse them or copy them anywhere else.
* Never reintroduce a client-supplied tenant header. A client can forge
  `X-Tenant-ID` as easily as the Host.
* `pki/` holds demo CA keys unencrypted: never commit it (git-ignored), and
  don't copy those keys anywhere else.
* Cells must accept tenant traffic only from the router (demo: the `cells`
  Docker network; production: mTLS).
* The admin port (`:9090`) is bound to `127.0.0.1` in compose; keep it off the
  public interface.

## Definition of done

* The spec (requirements/design/tasks) reflects the change.
* `make test` passes; `make test-integration` passes if registry or schema
  changed; `gofmt -l router` prints nothing.
* README updated for any user-visible change.
* If you could not run something (for example `make up`, because Docker is
  not running), say so explicitly rather than claiming it works.
