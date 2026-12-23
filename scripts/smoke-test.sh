#!/usr/bin/env bash
# Send requests through the edge (Envoy, mTLS) and router, and check:
#   * every tenant, with its own client certificate, is served by its cell;
#   * tenant isolation (specs/tenant-isolation, Requirement 6).
source "$(dirname "$0")/lib.sh"
need docker

wait_for_postgres
rows="$(psql_q <<'SQL'
SELECT id, cell_id, state FROM tenants ORDER BY cell_id, id;
SQL
)"

printf '%-16s %-18s %-10s %-6s %-18s %s\n' TENANT EXPECTED_CELL STATE HTTP SERVED_BY POD
fail=0
while IFS='|' read -r tenant cell state; do
  out="$(edge_curl "$tenant" "$tenant" -w '\n%{http_code} %header{x-cell-id}' 2>/dev/null || true)"
  read -r code served <<<"$(tail -n1 <<<"$out")"
  pod="$(sed '$d' <<<"$out" | tools jq -r '.pod // "-"' 2>/dev/null || echo -)"
  printf '%-16s %-18s %-10s %-6s %-18s %s\n' "$tenant" "$cell" "$state" "${code:-000}" "${served:--}" "${pod:--}"
  if [[ "$state" == "active" && ( "$code" != "200" || "$served" != "$cell" ) ]]; then
    fail=1
  fi
done <<<"$rows"

# Isolation checks use the seed pair tenant-a / acme when both are active.
active() { grep -q "^$1|[^|]*|active$" <<<"$rows"; }
if active tenant-a && active acme; then
  echo
  echo "tenant isolation:"
  check() { # check <description> <expected> <actual>
    if [[ "$3" == "$2" ]]; then printf '  ok    %-58s %s\n' "$1" "$3"
    else printf '  FAIL  %-58s got %s, want %s\n' "$1" "$3" "$2"; fail=1; fi
  }

  edge_curl - acme -o /dev/null >/dev/null 2>&1 && got=accepted || got=refused
  check "no client certificate -> TLS handshake refused" refused "$got"

  got="$(edge_curl tenant-a acme 2>/dev/null | tools jq -r '.error' 2>/dev/null || true)"
  check "tenant-a certificate, Host acme -> 403 tenant_mismatch" tenant_mismatch "$got"

  got="$(edge_curl tenant-a tenant-a -H 'X-Tenant-ID: acme' 2>/dev/null | tools jq -r '.tenant' 2>/dev/null || true)"
  check "forged X-Tenant-ID: acme -> served as tenant-a" tenant-a "$got"

  # HTTP/1.1: Envoy answers 400. (Over HTTP/2 it resets the stream instead.)
  got="$(edge_curl tenant-a tenant-a --http1.1 -H 'x_tenant_id: acme' -o /dev/null -w '%{http_code}' 2>/dev/null || true)"
  check "header x_tenant_id -> 400 (rejected by Envoy)" 400 "$got"
fi

echo
if [[ $fail -eq 0 ]]; then ok "smoke test passed"; else die "smoke test found problems"; fi
