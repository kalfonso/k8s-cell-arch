# Cell health checks — Requirements

## Introduction

The router actively probes every registered cell through the same path tenant
traffic takes (cell load balancer → the cell's ingress controller → pod). A cell failing its
checks gets no traffic: its tenants receive `503 cell_unhealthy` while tenants
in other cells are unaffected. This is the blast-radius containment the demo
shows with `make cell-stop`.

## Non-goals

* Per-tenant health checks (only the cell as a whole is checked).
* Moving tenants off an unhealthy cell automatically.

## Requirements

### Requirement 1: Probe every cell

#### Acceptance criteria

1. Every `HEALTH_INTERVAL` (default 5 s) THE router SHALL send
   `GET <endpoint><HEALTH_PATH>` (default `/__cell/healthz`) to every cell in
   the current snapshot, concurrently.
2. THE router SHALL time out each probe after `HEALTH_TIMEOUT` (default 2 s).
3. THE router SHALL treat only a 2xx response as a pass; redirects SHALL NOT be
   followed and count as failures.
4. WHEN a registry reload completes THE router SHALL probe all cells
   immediately (so a newly registered cell is checked at once).
5. THE router SHALL also probe all cells once at startup.
6. WHEN a cell disappears from the snapshot THE router SHALL forget its health
   state.
7. THE router SHALL identify probes with `User-Agent: cell-router-healthcheck`.

### Requirement 2: Health state with thresholds

#### Acceptance criteria

1. WHILE a cell has never been probed THE router SHALL treat it as healthy.
2. WHEN a cell is probed for the first time THE router SHALL set its health from
   that single result.
3. WHEN a healthy cell fails `UNHEALTHY_THRESHOLD` (default 2) consecutive
   probes THE router SHALL mark it unhealthy.
4. WHEN an unhealthy cell passes `HEALTHY_THRESHOLD` (default 1) consecutive
   probes THE router SHALL mark it healthy.
5. THE router SHALL record per cell: healthy, checked, consecutive
   failures/successes, last error, last checked time, latency.
6. WHEN a cell changes health THE router SHALL log the transition.
7. THE router SHALL reject thresholds below 1 at startup.

### Requirement 3: Cell-side health endpoint

#### Acceptance criteria

1. Every cell SHALL run a `cell-health` deployment (2 replicas) in the
   `cell-system` namespace, exposed by an Ingress on path `/__cell/healthz`
   with no host rule, so it answers for any Host. It runs `tenant-app` with
   `HEALTH_PATH=/__cell/healthz` (the same image as every tenant, already in
   every cell).
2. THE tenant ingresses (host rules) SHALL take precedence for tenant hostnames.
