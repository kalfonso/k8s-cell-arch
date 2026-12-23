# Tenant onboarding — Requirements

## Introduction

Most tenants of the application live on shared cells: one Kubernetes namespace per
tenant inside a shared cluster, with quotas and network isolation. Onboarding
picks a cell (or takes one from the operator), deploys the tenant's workload,
and only then registers the tenant so the router starts sending traffic.

## Non-goals

* Onboarding straight onto a dedicated cell (use promotion).
* Self-service sign-up or an onboarding API.

## Requirements

### Requirement 1: Placement

**User story:** As an operator, I want new tenants placed automatically on the
least-loaded shared cell, so that shared capacity is used evenly.

#### Acceptance criteria

1. WHEN `make onboard T=<id>` runs without `CELL` THE scripts SHALL choose the
   `active` shared cell with free capacity and the fewest tenants (ties by ID).
2. WHERE `CELL=<id>` is given THE scripts SHALL use it, and IF it is unknown,
   not shared, or not `active` THEN THE scripts SHALL refuse.
3. IF no shared cell has capacity THEN THE scripts SHALL fail and suggest
   adding a cell.
4. IF the tenant ID is invalid or already exists THEN THE scripts SHALL refuse.
5. THE scripts SHALL accept tiers `standard` (default) and `premium` only.

### Requirement 2: Deploy before register

#### Acceptance criteria

1. THE scripts SHALL apply the tenant manifests and wait for the rollout before
   inserting the tenant row, so the router never routes to a tenant whose app is
   not running.
2. WHEN registered THE scripts SHALL create the tenant's root CA and demo
   client certificate, update the edge trust bundle, and check through the
   edge and router that the tenant answers 200, reporting the serving cell.

### Requirement 3: Tier sizing

#### Acceptance criteria

1. THE tenant namespace SHALL be sized by tier:

   | Tier | Replicas | Quota CPU / memory |
   |---|---|---|
   | standard | 1 | 1 / 1Gi |
   | premium | 2 | 2 / 2Gi |
   | dedicated | 3 | 8 / 8Gi |

2. WHEN `make tenants` runs THE scripts SHALL re-apply every tenant's manifests
   to the cell the registry assigns (idempotent).

### Requirement 4: Isolation inside a shared cell

#### Acceptance criteria

1. Each tenant SHALL have its own namespace named after the tenant ID, labelled
   with tenant, tier and cell.
2. The namespace SHALL enforce the `restricted` Pod Security Standard.
3. The namespace SHALL have a ResourceQuota (CPU/memory requests and limits,
   ≤ 50 pods, no LoadBalancer or NodePort services) and a LimitRange with
   container defaults.
4. The namespace SHALL deny ingress by default and allow only the cell's
   ingress controller (`kube-system`) and pods in the same namespace.
5. Tenant containers SHALL run as non-root with a read-only root filesystem,
   no privilege escalation, all capabilities dropped, and `RuntimeDefault`
   seccomp.
6. The tenant Ingress SHALL route on the host `<tenant>.<BASE_DOMAIN>`.
