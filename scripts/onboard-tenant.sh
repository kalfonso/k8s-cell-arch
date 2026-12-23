#!/usr/bin/env bash
# Onboard a new tenant onto a shared cell.
#
#   scripts/onboard-tenant.sh <tenant-id> [--name "Display Name"] [--tier standard|premium] [--cell <cell-id>]
#
# Without --cell the least-loaded active shared cell with free capacity is
# chosen. The workload is deployed BEFORE the registry row is written, so the
# router never sends traffic to a tenant whose app isn't running yet. Then the
# tenant gets its own root CA and a demo client certificate, and the edge trust
# bundle is regenerated (Envoy reloads it without a restart).
source "$(dirname "$0")/lib.sh"
need docker kubectl k3d

usage() { sed -n '2,9p' "$0" | sed 's/^# \{0,1\}//'; exit 1; }

tenant="${1:-}"; [[ -n "$tenant" ]] || usage; shift
name="$tenant"; tier="standard"; cell=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --name) name="$2"; shift 2 ;;
    --tier) tier="$2"; shift 2 ;;
    --cell) cell="$2"; shift 2 ;;
    *) usage ;;
  esac
done

valid_id "$tenant" || die "invalid tenant id '$tenant' (lowercase DNS label)"
[[ "$tier" == "standard" || "$tier" == "premium" ]] ||
  die "onboard to shared cells supports tier standard|premium; use promote-tenant.sh for dedicated"

wait_for_postgres

exists="$(psql_q -v tenant="$tenant" <<'SQL'
SELECT 1 FROM tenants WHERE id = :'tenant';
SQL
)"
[[ -z "$exists" ]] || die "tenant $tenant already exists"

if [[ -z "$cell" ]]; then
  cell="$(psql_q <<'SQL'
SELECT id FROM cell_capacity
WHERE kind = 'shared' AND status = 'active' AND (free_slots IS NULL OR free_slots > 0)
ORDER BY tenant_count, id
LIMIT 1;
SQL
)"
  [[ -n "$cell" ]] || die "no shared cell has free capacity; add one with scripts/add-shared-cell.sh"
fi

read -r kind ctx status < <(psql_q -v cell="$cell" <<'SQL' | tr '|' ' '
SELECT kind, kube_context, status FROM cells WHERE id = :'cell';
SQL
) || true
[[ -n "${kind:-}" ]] || die "unknown cell $cell"
[[ "$kind" == "shared" ]] || die "cell $cell is not a shared cell"
[[ "$status" == "active" ]] || die "cell $cell is $status; it is not accepting new tenants"

log "placing $tenant on $cell"
apply_tenant "$tenant" "$cell" "$ctx" "$tier"

psql_q -v tenant="$tenant" -v name="$name" -v tier="$tier" -v cell="$cell" <<'SQL'
INSERT INTO tenants (id, name, tier, cell_id) VALUES (:'tenant', :'name', :'tier', :'cell');
SQL

log "creating $tenant's root CA and $DEMO_USER client certificate ($PKI_ALG)"
pki_tenant "$tenant"
pki_bundle >/dev/null

sleep 2
read -r code served < <(probe "$tenant")
if [[ "$code" == "200" ]]; then
  ok "$tenant is live: https://$tenant.$BASE_DOMAIN:$EDGE_PORT  (cell: $served; try: scripts/tcurl.sh $tenant)"
else
  warn "router returned $code for $tenant; check 'make registry' and 'make logs'"
fi
