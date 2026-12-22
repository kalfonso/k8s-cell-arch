#!/usr/bin/env bash
# Remove an empty cell: deregister it and delete its k3d cluster.
#
#   scripts/remove-cell.sh <cell-id>
source "$(dirname "$0")/lib.sh"
need docker k3d

cell="${1:-}"; [[ -n "$cell" ]] || { sed -n '2,4p' "$0" | sed 's/^# \{0,1\}//'; exit 1; }
wait_for_postgres

n="$(psql_q -v cell="$cell" <<'SQL'
SELECT count(*) FROM tenants WHERE cell_id = :'cell';
SQL
)"
[[ "$n" == "0" ]] || die "cell $cell still hosts $n tenant(s); move them first"

psql_q -v cell="$cell" <<'SQL'
DELETE FROM cells WHERE id = :'cell';
SQL
if cell_exists "$cell"; then
  log "deleting k3d cluster $cell"
  k3d cluster delete "$cell" >/dev/null
fi
ok "cell $cell removed"
