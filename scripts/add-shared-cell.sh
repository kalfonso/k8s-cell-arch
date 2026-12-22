#!/usr/bin/env bash
# Add another shared cell (scale out when existing shared cells fill up).
#
#   scripts/add-shared-cell.sh <cell-id> [--max-tenants N]
source "$(dirname "$0")/lib.sh"
need docker k3d kubectl

cell="${1:-}"; [[ -n "$cell" ]] || { sed -n '2,4p' "$0" | sed 's/^# \{0,1\}//'; exit 1; }
max=50
[[ "${2:-}" == "--max-tenants" ]] && max="${3:?--max-tenants needs a value}"
[[ "$cell" =~ ^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$ ]] || die "invalid cell id '$cell' (max 32 chars, DNS label)"

wait_for_postgres
create_cell "$cell" 1
apply_cell_system "$cell" "k3d-$cell"

# Register last: the cell only becomes a placement target once it's healthy.
psql_q -v cell="$cell" -v ctx="k3d-$cell" -v ep="http://k3d-$cell-serverlb:80" -v max="$max" <<'SQL'
INSERT INTO cells (id, kind, endpoint, kube_context, max_tenants)
VALUES (:'cell', 'shared', :'ep', :'ctx', :'max'::int)
ON CONFLICT (id) DO NOTHING;
SQL
ok "shared cell $cell registered (max $max tenants)"
