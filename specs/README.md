# Specs

Feature specs for the Kubernetes cell-based architecture router demo. Organized as one folder per feature, with three files
(Kiro style):

| File | Contents |
|---|---|
| `requirements.md` | user stories and acceptance criteria in EARS form (`WHEN … THE <system> SHALL …`) |
| `design.md` | how it works: components, data, flows, decisions and their reasons, code pointers |
| `tasks.md` | implementation checklist: `[x]` done, `[ ]` open (known gaps and future work) |

The specs describe the system **as built**, except criteria marked
**(planned)** and specs marked **Status: planned**. Unchecked items in
`tasks.md` are known gaps or candidate improvements.

## Index

| Spec | Scope |
|---|---|
| [tenant-routing](tenant-routing/) | Request path: identify the tenant, check state and cell, proxy, JSON error contract |
| [tenant-registry](tenant-registry/) | PostgreSQL schema and invariants, in-memory snapshot, LISTEN/NOTIFY freshness |
| [cell-health-checks](cell-health-checks/) | Active probing of each cell's ingress, thresholds, effect on routing |
| [cell-provisioning](cell-provisioning/) | Creating, adding and removing cells (k3d clusters + `cell-system`) |
| [tenant-onboarding](tenant-onboarding/) | Placing a tenant on a shared cell, tier sizing, in-cell isolation |
| [tenant-promotion](tenant-promotion/) | Moving a tenant from a shared cell to its own dedicated cell |
| [operational-controls](operational-controls/) | Suspend/resume tenants; drain/down/up cells; outage simulation |
| [router-observability](router-observability/) | Admin endpoints, metrics, logs, container health check |
| [tenant-isolation](tenant-isolation/) | **Planned.** Host is a claim, the credential is the proof, the cell checks it; router-only access to cells; token rules (compared with Buildkite) |

## Glossary

* **Cell**: one Kubernetes cluster (k3d/k3s here) that hosts tenants. Its
  ingress is reached at the cell's `endpoint`, e.g. `http://k3d-shared-1-serverlb:80`.
* **Shared cell**: hosts many tenants, one namespace each, up to `max_tenants`.
* **Dedicated cell**: hosts exactly one tenant (high scale/load tenants).
* **Tenant**: one customer organisation, pinned to exactly one cell. Its ID is
  a DNS label used as hostname label and Kubernetes namespace.
* **Registry**: PostgreSQL tables `cells`, `tenants`, `tenant_events`.
* **Snapshot**: the router's immutable in-memory copy of the registry.
* **Tier**: `standard` | `premium` (shared cells) | `dedicated` (own cell).

## Scope decisions (apply to every spec)

* The tenant is identified only by the Host subdomain. The trusted
  `X-Tenant-ID` mode is being removed, and no other routing keys will be
  supported (decided 2026-12-23).
* The Host label is a routing claim, not authentication. The tenant's cell
  checks the caller's credential (see tenant-isolation).
* Tenants are data in the registry, not per-tenant proxy config.
* No cross-cell failover.
* This is a local demo; production concerns are listed in the README's
  "Moving toward production" section, not built here.

## Adding a spec

1. Create a branch `ksague/yyyy-mm-dd/<feature-name>` (see `AGENTS.md`).
2. `cp -R specs/_template specs/<feature-name>` and fill in the three files.
3. Add a row to the index above.
4. Write the code, ticking off `tasks.md` as you go.
