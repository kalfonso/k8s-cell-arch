#!/usr/bin/env bash
# Change a cell's status or a tenant's state. The router picks it up via NOTIFY.
#
#   scripts/set-state.sh cell   <cell-id>   active|draining|down
#   scripts/set-state.sh tenant <tenant-id> active|suspended
source "$(dirname "$0")/lib.sh"
need docker

kind="${1:-}" id="${2:-}" value="${3:-}"
[[ -n "$kind" && -n "$id" && -n "$value" ]] || { sed -n '2,5p' "$0" | sed 's/^# \{0,1\}//'; exit 1; }

case "$kind" in
  cell)
    [[ "$value" =~ ^(active|draining|down)$ ]] || die "cell status must be active|draining|down"
    n="$(psql_q -v id="$id" -v v="$value" <<'SQL'
WITH u AS (UPDATE cells SET status = :'v' WHERE id = :'id' RETURNING 1) SELECT count(*) FROM u;
SQL
)" ;;
  tenant)
    [[ "$value" =~ ^(active|suspended)$ ]] || die "tenant state must be active|suspended (migrating is set by promote)"
    n="$(psql_q -v id="$id" -v v="$value" <<'SQL'
WITH u AS (UPDATE tenants SET state = :'v' WHERE id = :'id' RETURNING 1) SELECT count(*) FROM u;
SQL
)" ;;
  *) die "first argument must be 'cell' or 'tenant'" ;;
esac

[[ "$n" == "1" ]] || die "no $kind named '$id'"
ok "$kind $id -> $value"
