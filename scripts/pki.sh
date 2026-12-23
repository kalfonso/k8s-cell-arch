#!/usr/bin/env bash
# Demo PKI for the Envoy edge (see specs/tenant-isolation).
#
#   scripts/pki.sh sync              edge cert + a root CA and demo cert for every
#                                    registry tenant, then the edge trust bundle
#   scripts/pki.sh user <t> <user>   issue another client certificate for tenant <t>
#
# Output goes to pki/ (git-ignored). PKI_ALG=ML-DSA-65 (default) or P-384.
# OpenSSL runs in the tools image, because macOS LibreSSL has no ML-DSA.
source "$(dirname "$0")/lib.sh"
need docker

docker image inspect "$TOOLS_IMAGE" >/dev/null 2>&1 || die "image $TOOLS_IMAGE not found; run: make images"
mkdir -p "$ROOT/pki"

case "${1:-}" in
  sync)
    wait_for_postgres
    tools_offline pki edge
    ids="$(psql_q <<'SQL'
SELECT id FROM tenants ORDER BY id;
SQL
)"
    for t in $ids; do
      pki_tenant "$t"
      ok "tenant $t: CA + $DEMO_USER certificate ($PKI_ALG)"
    done
    pki_bundle
    ;;
  user)
    t="${2:?usage: scripts/pki.sh user <tenant> <user>}"; u="${3:?usage: scripts/pki.sh user <tenant> <user>}"
    tools_offline pki user "$t" "$u"
    echo "cert: pki/tenants/$t/users/$u.crt  key: pki/tenants/$t/users/$u.key"
    ;;
  *) sed -n '2,10p' "$0" | sed 's/^# \{0,1\}//'; exit 1 ;;
esac
