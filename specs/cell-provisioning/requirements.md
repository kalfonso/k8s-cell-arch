# Cell provisioning — Requirements

## Introduction

A cell is a k3d cluster (k3s in Docker). Cells are created from
the registry, joined to the shared `cells` Docker network so the router can
reach each cell's load balancer by container name, and given the `cell-system`
health endpoint. Shared capacity scales out by adding shared cells; empty cells
can be removed.

## Non-goals

* Cluster autoscaling or node pools.
* GitOps delivery (production note: Argo CD ApplicationSet).
* Real cloud clusters (see the AWS EKS guidance linked in the README).

## Requirements

### Requirement 1: Create cells from the registry

#### Acceptance criteria

1. WHEN `make cells` runs THE scripts SHALL create a k3d cluster named after
   every cell in the registry that does not yet exist, and leave existing ones
   alone.
2. THE scripts SHALL give shared cells 1 agent node and dedicated cells 2.
3. THE scripts SHALL attach every cell to the `cells` Docker network, creating
   the network if needed.
4. THE scripts SHALL label every node `cell=<cell-id>`.
5. THE scripts SHALL add the cell's kube context (`k3d-<cell>`) to the default
   kubeconfig without switching the current context.
6. WHEN a cell is created THE scripts SHALL install `cell-system`, wait for
   the cell's ingress controller and wait for the `cell-health` rollout.
7. THE cell's endpoint SHALL be `http://k3d-<cell>-serverlb:80`.
8. THE cell's k3d load balancer SHALL map port 80 (`127.0.0.1::80@loadbalancer`):
   k3d's serverlb forwards only mapped ports, so without it the endpoint
   refuses connections. The host side binds loopback only.

### Requirement 2: Add a shared cell

**User story:** As an operator, I want to add shared capacity with one command,
so that onboarding never blocks on full cells.

#### Acceptance criteria

1. WHEN `make add-cell CELL=<id>` runs THE scripts SHALL validate the ID (DNS
   label, ≤ 32 chars), create the cluster, install `cell-system`, and only then
   register the cell as `shared` with `max_tenants` (default 50, `--max-tenants N`).
2. IF the cell is already registered THEN THE scripts SHALL leave the registry
   row unchanged.

### Requirement 3: Remove a cell

#### Acceptance criteria

1. IF the cell still hosts tenants THEN `scripts/remove-cell.sh` SHALL refuse.
2. WHEN the cell is empty THE scripts SHALL delete the registry row and then
   the k3d cluster.

### Requirement 4: Environment lifecycle

#### Acceptance criteria

1. `make up` SHALL bring up, in order: prerequisites check, network, Postgres,
   cells, tenants, router, smoke test.
2. `make stop` / `make start` SHALL stop and restart all cells and edge services
   while keeping data.
3. `make clean` SHALL delete every cell cluster (registry-known and any
   `shared-*` / `dedicated-*` k3d cluster), the compose services and volumes,
   and the `cells` network.
