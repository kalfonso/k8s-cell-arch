#!/usr/bin/env bash
# Delete every cell cluster, the edge services and their data.
source "$(dirname "$0")/lib.sh"
need docker k3d

cells=""
if "${COMPOSE[@]}" ps --status running postgres 2>/dev/null | grep -q postgres; then
  cells="$(psql_q <<'SQL' || true
SELECT id FROM cells ORDER BY id;
SQL
)"
fi
# Also catch clusters on the cells network the registry may not know about.
extra="$(k3d cluster list --no-headers 2>/dev/null | awk '{print $1}' |
  grep -E '^(shared-|dedicated-)' || true)"

for c in $(printf '%s\n%s\n' "$cells" "$extra" | sort -u); do
  [[ -n "$c" ]] || continue
  if cell_exists "$c"; then
    log "deleting cell $c"
    k3d cluster delete "$c" >/dev/null
  fi
done

log "stopping edge services and removing data"
"${COMPOSE[@]}" down -v --remove-orphans

if docker network inspect "$CELLS_NETWORK" >/dev/null 2>&1; then
  docker network rm "$CELLS_NETWORK" >/dev/null || warn "network $CELLS_NETWORK still in use"
fi
ok "teardown complete"
