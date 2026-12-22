#!/usr/bin/env bash
# Promote a high-load tenant from a shared cell to its own dedicated cell.
#
#   scripts/promote-tenant.sh <tenant-id> [--keep-old]
#
# Steps:
#   1. create k3d cluster dedicated-<tenant> and install cell-system
#   2. register the cell, deploy the tenant there with the dedicated tier
#   3. mark the tenant 'migrating' (router answers 503 + Retry-After)
#   4. run scripts/hooks/migrate-data.sh if present (copy state)
#   5. atomically point the tenant at the new cell and mark it 'active'
#   6. verify through the router, then remove the old namespace
# If the new cell never turns healthy the script stops before step 3, so the
# tenant sees no downtime. On failure after step 3 it is put back on its old cell.
source "$(dirname "$0")/lib.sh"
need docker k3d kubectl curl

tenant="${1:-}"; [[ -n "$tenant" ]] || { sed -n '2,14p' "$0" | sed 's/^# \{0,1\}//'; exit 1; }
keep_old=false; [[ "${2:-}" == "--keep-old" ]] && keep_old=true
valid_id "$tenant" || die "invalid tenant id '$tenant'"

new_cell="dedicated-$tenant"
[[ ${#new_cell} -le 32 ]] || die "cell id '$new_cell' is longer than 32 characters"
new_ctx="k3d-$new_cell"

wait_for_postgres
read -r old_cell old_kind old_ctx state old_tier < <(psql_q -v tenant="$tenant" <<'SQL' | tr '|' ' '
SELECT t.cell_id, c.kind, c.kube_context, t.state, t.tier
FROM tenants t JOIN cells c ON c.id = t.cell_id WHERE t.id = :'tenant';
SQL
) || true
[[ -n "${old_cell:-}" ]] || die "unknown tenant $tenant"
[[ "$old_kind" == "shared" ]] || die "$tenant is already on dedicated cell $old_cell"
[[ "$state" == "active" ]] || die "$tenant is '$state'; only active tenants can be promoted"

log "promoting $tenant: $old_cell -> $new_cell"

# 1. new cluster
create_cell "$new_cell" 2
apply_cell_system "$new_cell" "$new_ctx"

# 2. register cell + deploy (no traffic yet: tenant still points at old cell)
psql_q -v cell="$new_cell" -v ctx="$new_ctx" -v ep="http://k3d-$new_cell-serverlb:80" <<'SQL'
INSERT INTO cells (id, kind, endpoint, kube_context)
VALUES (:'cell', 'dedicated', :'ep', :'ctx')
ON CONFLICT (id) DO UPDATE SET status = 'active';
SQL
apply_tenant "$tenant" "$new_cell" "$new_ctx" dedicated

# Give the router time to probe the new cell before cut-over.
# Abort here (tenant untouched, no downtime) if the router can't reach it.
log "waiting for the router to see $new_cell as healthy"
healthy=false
for _ in $(seq 1 30); do
  if curl -sf --max-time 2 "http://127.0.0.1:9090/debug/registry" 2>/dev/null |
     tr -d ' \n' | grep -q "\"$new_cell\":{[^}]*\"health\":{\"healthy\":true"; then
    healthy=true
    break
  fi
  sleep 1
done
[[ "$healthy" == true ]] || die "router reports $new_cell unhealthy; $tenant was not touched.
       Inspect: make registry   Clean up: scripts/remove-cell.sh $new_cell"

# 3. freeze
finished=false
rollback() {
  [[ "$finished" == true ]] && return 0
  warn "promotion failed; restoring $tenant on $old_cell"
  psql_q -v tenant="$tenant" -v cell="$old_cell" -v tier="$old_tier" <<'SQL' || true
UPDATE tenants SET cell_id = :'cell', tier = :'tier', state = 'active' WHERE id = :'tenant';
SQL
}
trap rollback EXIT

psql_q -v tenant="$tenant" <<'SQL'
UPDATE tenants SET state = 'migrating' WHERE id = :'tenant';
SQL
log "$tenant is migrating (router returns 503)"

# 4. data
hook="$ROOT/scripts/hooks/migrate-data.sh"
if [[ -x "$hook" ]]; then
  log "running data migration hook"
  "$hook" "$tenant" "$old_cell" "$old_ctx" "$new_cell" "$new_ctx"
fi

# 5. cut over in one transaction (also moves the tenant out of the shared cell's capacity)
psql_q -v tenant="$tenant" -v cell="$new_cell" <<'SQL'
BEGIN;
UPDATE tenants SET cell_id = :'cell', tier = 'dedicated', state = 'active' WHERE id = :'tenant';
COMMIT;
SQL

# 6. verify through the router
served="-"; code="000"
for _ in $(seq 1 20); do
  read -r code served < <(probe "$tenant")
  [[ "$code" == "200" && "$served" == "$new_cell" ]] && break
  sleep 1
done
[[ "$code" == "200" && "$served" == "$new_cell" ]] ||
  die "router check failed (status $code, cell $served)"   # EXIT trap rolls back
finished=true
trap - EXIT
ok "$tenant now served by $new_cell"

if [[ "$keep_old" == false ]]; then
  log "removing $tenant namespace from $old_cell"
  kubectl --context "$old_ctx" delete namespace "$tenant" --wait=false >/dev/null || true
fi
ok "promotion complete"
