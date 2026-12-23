# Operational controls — Design

## Commands

| Command | Effect | Router response for affected tenants |
|---|---|---|
| `make suspend T=x` | `tenants.state = 'suspended'` | `403 tenant_suspended` |
| `make resume T=x` | `tenants.state = 'active'` | proxied |
| `make cell-drain CELL=c` | `cells.status = 'draining'` | proxied (no new placements) |
| `make cell-down CELL=c` | `cells.status = 'down'` | `503 cell_down`, `Retry-After: 10` |
| `make cell-up CELL=c` | `cells.status = 'active'` | proxied |
| `make cell-stop CELL=c` | `k3d cluster stop c` (real outage) | `503 cell_unhealthy` after threshold |
| `make cell-start CELL=c` | `k3d cluster start c` | proxied after recovery |

`scripts/set-state.sh {cell|tenant} <id> <value>` validates the value, runs
`UPDATE … RETURNING` through `psql_q -v` and fails if no row matched.

## Decisions

| Decision | Reason |
|---|---|
| Administrative `down` separate from health | Operators can take a healthy cell out of service on purpose; health covers unplanned failures |
| `draining` still serves | Draining is about placement, not traffic |
| `migrating` not settable by hand | Only promotion knows how to leave that state safely |

## Testing

Manual / end to end with `make smoke` after each command; `make events` for the
audit trail. Routing behaviour per state is unit-tested in
`router/internal/proxy/proxy_test.go` (`TestRejections`).
