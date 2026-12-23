# Cell provisioning — Design

## Overview

```
Docker engine (any)
├── docker network "cells"
│   ├── k3d-shared-1-serverlb  ── k3d-shared-1-server-0, -agent-0
│   ├── k3d-shared-2-serverlb  ── …
│   ├── k3d-dedicated-acme-serverlb ── server-0, agent-0, agent-1
│   └── cell-router-router-1 (also on "edge")
└── docker network "edge": postgres, router
```

The router reaches cells only over the `cells` network; no host ports are
published per cell.

## Components and code

| Item | Location |
|---|---|
| k3d template (`__CELL__`, `__AGENTS__`) | `k3d/cell.yaml.tmpl` |
| `create_cell`, `apply_cell_system`, `wait_for_ingress_crd`, `render` | `scripts/lib.sh` |
| Create all registry cells | `scripts/create-cells.sh` (`make cells`) |
| Add a shared cell | `scripts/add-shared-cell.sh` (`make add-cell`) |
| Remove an empty cell | `scripts/remove-cell.sh` |
| Teardown | `scripts/teardown.sh` (`make clean`) |
| Health endpoint manifests | `k8s/cell-system/cell-system.yaml.tmpl` |

## Decisions

| Decision | Reason |
|---|---|
| k3d instead of a Docker engine's built-in Kubernetes | A built-in Kubernetes is one cluster; cells need many, and k3d runs several on any Docker engine |
| Register a new shared cell last | It becomes a placement target only once it is healthy |
| Cell ID ≤ 32 chars | Keeps k3d container names and contexts manageable; enforced in schema and scripts |
| Templates rendered with `sed` placeholders | No Helm/Kustomize dependency for a demo |

## Testing

No automated tests. Verify with `make up`, `make add-cell CELL=shared-3`,
`make registry`, `scripts/remove-cell.sh shared-3`.
