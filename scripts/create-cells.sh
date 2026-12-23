#!/usr/bin/env bash
# Create a k3d cluster for every cell in the registry and install cell-system.
# Idempotent: existing clusters are left alone.
source "$(dirname "$0")/lib.sh"
need docker k3d kubectl

wait_for_postgres
ensure_network

cells="$(psql_q <<'SQL'
SELECT id, kind, kube_context FROM cells ORDER BY id;
SQL
)"
[[ -n "$cells" ]] || die "no cells in the registry"

while IFS='|' read -r id kind ctx; do
  agents=1
  [[ "$kind" == "dedicated" ]] && agents=2
  create_cell "$id" "$agents"
  apply_cell_system "$id" "$ctx"
done <<<"$cells"

ok "all cells ready"
