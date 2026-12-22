# Operational controls — Requirements

## Introduction

Operators control traffic by changing registry state, not by redeploying. The
router picks up each change within milliseconds through NOTIFY. The demo also
simulates real outages by stopping a cell's cluster, to show blast-radius
containment.

## Non-goals

* An operator UI or API (commands are `make` targets over SQL).
* Role-based access control for operators.

## Requirements

### Requirement 1: Tenant controls

#### Acceptance criteria

1. WHEN `make suspend T=<id>` runs THE scripts SHALL set the tenant `suspended`,
   and THE router SHALL answer `403 tenant_suspended`.
2. WHEN `make resume T=<id>` runs THE scripts SHALL set the tenant `active`.
3. THE set-state script SHALL NOT allow setting `migrating` (reserved for
   promotion).
4. IF the tenant does not exist THEN THE script SHALL fail.

### Requirement 2: Cell controls

#### Acceptance criteria

1. WHEN `make cell-drain CELL=<id>` runs THE cell SHALL become `draining`: its
   tenants keep being served and onboarding SHALL NOT place new tenants on it.
2. WHEN `make cell-down CELL=<id>` runs THE cell SHALL become `down` and THE
   router SHALL answer `503 cell_down` for its tenants.
3. WHEN `make cell-up CELL=<id>` runs THE cell SHALL become `active`.
4. IF the cell does not exist THEN THE script SHALL fail.

### Requirement 3: Outage simulation

#### Acceptance criteria

1. WHEN `make cell-stop CELL=<id>` stops a cell's cluster THE router SHALL,
   after `UNHEALTHY_THRESHOLD` failed probes, answer `503 cell_unhealthy` for
   that cell's tenants, while every other tenant keeps getting 200.
2. WHEN `make cell-start CELL=<id>` restarts it THE router SHALL resume routing
   after `HEALTHY_THRESHOLD` passing probes.

### Requirement 4: Propagation

#### Acceptance criteria

1. Every control change SHALL reach the router through the `registry_changed`
   notification, with the periodic reload as a fallback.
2. Every tenant state change SHALL appear in `tenant_events` (`make events`).
