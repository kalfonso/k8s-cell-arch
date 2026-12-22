#!/usr/bin/env bash
# Send one request per tenant through the router and show where it landed.
source "$(dirname "$0")/lib.sh"
need docker curl

wait_for_postgres
rows="$(psql_q <<'SQL'
SELECT id, cell_id, state FROM tenants ORDER BY cell_id, id;
SQL
)"

printf '%-16s %-18s %-10s %-6s %-18s %s\n' TENANT EXPECTED_CELL STATE HTTP SERVED_BY POD
fail=0
while IFS='|' read -r tenant cell state; do
  body="$(curl -s --max-time 5 -H "Host: $tenant.$BASE_DOMAIN" "$ROUTER_URL/" || true)"
  read -r code served < <(probe "$tenant")
  pod="$(printf '%s' "$body" | awk -F': ' '/^Hostname:/{print $2}' | tr -d '\r')"
  printf '%-16s %-18s %-10s %-6s %-18s %s\n' "$tenant" "$cell" "$state" "$code" "$served" "${pod:--}"
  if [[ "$state" == "active" && ( "$code" != "200" || "$served" != "$cell" ) ]]; then
    fail=1
  fi
done <<<"$rows"

echo
code="$(curl -s -o /dev/null -w '%{http_code}' -H "Host: nobody.$BASE_DOMAIN" "$ROUTER_URL/")"
printf 'unknown tenant -> %s (expect 404)\n' "$code"
[[ "$code" == "404" ]] || fail=1

if [[ $fail -eq 0 ]]; then ok "smoke test passed"; else die "smoke test found problems"; fi
