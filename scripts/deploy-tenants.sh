#!/usr/bin/env bash
# (Re)apply every tenant's manifests to the cell the registry says it lives in.
# Idempotent: safe to run after changing the templates.
source "$(dirname "$0")/lib.sh"
need docker kubectl

wait_for_postgres
rows="$(psql_q <<'SQL'
SELECT t.id, t.tier, c.id, c.kube_context
FROM tenants t JOIN cells c ON c.id = t.cell_id
ORDER BY c.id, t.id;
SQL
)"
[[ -n "$rows" ]] || { warn "no tenants in the registry"; exit 0; }

while IFS='|' read -r tenant tier cell ctx; do
  cell_exists "$cell" || die "cell $cell has no k3d cluster; run: make cells"
  apply_tenant "$tenant" "$cell" "$ctx" "$tier"
done <<<"$rows"

ok "all tenants deployed"
