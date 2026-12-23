#!/usr/bin/env bash
# curl a tenant through the edge with a tenant client certificate.
#
#   scripts/tcurl.sh <tenant> [--as <cert-tenant>] [--user <user>] [path] [curl args...]
#
# Examples:
#   scripts/tcurl.sh acme                      # acme's demo certificate, GET /
#   scripts/tcurl.sh acme /orders -X POST -H 'Content-Type: application/json' -d '{"id":1}'
#   scripts/tcurl.sh acme --as tenant-a        # another tenant's certificate -> 403
#
# Runs curl (OpenSSL 3.5: ML-KEM key exchange, ML-DSA certificates) in the
# tools image. With your own OpenSSL >= 3.5 curl, the equivalent is:
#   curl --cacert pki/edge/ca.crt --cert pki/tenants/acme/users/demo.crt \
#        --key pki/tenants/acme/users/demo.key https://acme.app.localhost:8443/
source "$(dirname "$0")/lib.sh"
need docker

tenant="${1:-}"; [[ -n "$tenant" ]] || { sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'; exit 1; }
shift
as="$tenant"; user="$DEMO_USER"; path="/"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --as) as="$2"; shift 2 ;;
    --user) user="$2"; shift 2 ;;
    /*) path="$1"; shift ;;
    *) break ;;
  esac
done

cert=()
if [[ "$as" != "-" ]]; then
  [[ -f "$ROOT/pki/tenants/$as/users/$user.crt" ]] || die "no certificate pki/tenants/$as/users/$user.crt (scripts/pki.sh user $as $user)"
  cert=(--cert "/pki/tenants/$as/users/$user.crt" --key "/pki/tenants/$as/users/$user.key")
fi
exec docker run --rm --network "$EDGE_NETWORK" -v "$ROOT/pki":/pki:ro "$TOOLS_IMAGE" \
  curl -sS --cacert /pki/edge/ca.crt --connect-to "::edge:8443" ${cert[@]+"${cert[@]}"} "$@" \
  "https://$tenant.$BASE_DOMAIN:$EDGE_PORT$path"
