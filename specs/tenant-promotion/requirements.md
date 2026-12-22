# Tenant promotion — Requirements

## Introduction

When a tenant outgrows a shared cell (high scale or noisy neighbour), it is
promoted to a dedicated cell: its own Kubernetes cluster. Promotion is the only
way a tenant changes cells. It is a deliberate, scripted operation with a short,
explicit `migrating` window and automatic rollback.

## Non-goals

* Live migration with zero downtime (requests get 503 + `Retry-After` while
  migrating).
* Demoting a dedicated tenant back to a shared cell.
* Moving a tenant between two shared cells.

## Requirements

### Requirement 1: Preconditions

#### Acceptance criteria

1. IF the tenant does not exist THEN THE script SHALL refuse.
2. IF the tenant is already on a dedicated cell THEN THE script SHALL refuse.
3. IF the tenant state is not `active` THEN THE script SHALL refuse.
4. IF `dedicated-<tenant>` is longer than 32 characters THEN THE script SHALL refuse.

### Requirement 2: Prepare the new cell without affecting traffic

#### Acceptance criteria

1. THE script SHALL create cluster `dedicated-<tenant>` (2 agents) and install
   `cell-system`.
2. THE script SHALL register the cell as `dedicated` (re-activating it if it
   already exists) and deploy the tenant there with the `dedicated` tier, while
   the tenant still points at its old cell.
3. THE script SHALL wait up to ~30 s for the router to report the new cell
   healthy.
4. IF the new cell is not healthy THEN THE script SHALL stop with the tenant
   untouched (no downtime) and tell the operator how to clean up.

### Requirement 3: Cut over

#### Acceptance criteria

1. THE script SHALL set the tenant to `migrating` (router answers
   `503 tenant_migrating` + `Retry-After`).
2. WHERE `scripts/hooks/migrate-data.sh` exists and is executable THE script
   SHALL run it with `tenant old_cell old_ctx new_cell new_ctx`; a non-zero
   exit aborts the promotion.
3. THE script SHALL, in one transaction, point the tenant at the new cell, set
   tier `dedicated` and state `active`.
4. THE script SHALL verify through the router (up to ~20 s) that the tenant
   answers 200 from the new cell.

### Requirement 4: Rollback and cleanup

#### Acceptance criteria

1. IF any step after setting `migrating` fails THEN THE script SHALL put the
   tenant back on its old cell with its old tier and state `active`.
2. WHEN verification succeeds THE script SHALL delete the tenant namespace in
   the old cell, unless `--keep-old` is given.
3. THE registry SHALL record the move in `tenant_events` (via trigger).
