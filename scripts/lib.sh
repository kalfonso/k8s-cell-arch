#!/usr/bin/env bash
# Shared helpers for the ops scripts. Source it; don't run it.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BASE_DOMAIN="${BASE_DOMAIN:-app.localhost}"
EDGE_PORT="${EDGE_PORT:-8443}"
EDGE_NETWORK="cell-router_edge"          # compose project "cell-router", network "edge"
CELLS_NETWORK="cells"
PKI_ALG="${PKI_ALG:-ML-DSA-65}"          # ML-DSA-65 | P-384 (see specs/tenant-isolation)
TOOLS_IMAGE="cell-router/tools:dev"      # OpenSSL 3.5 + curl + jq (tools/Dockerfile)
APP_IMAGE="cell-router/tenant-app:dev"   # demo tenant workload (apps/tenant-app)
DEMO_USER="demo"                         # client certificate minted for every tenant
COMPOSE=(docker compose -f "$ROOT/docker-compose.yml")

log()  { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
ok()   { printf '\033[1;32m ok\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mwarn\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

need() {
  local c
  for c in "$@"; do command -v "$c" >/dev/null 2>&1 || die "'$c' is required but not installed"; done
}

valid_id() { [[ "$1" =~ ^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$ ]]; }

# psql against the registry as the owner role. SQL comes on stdin; pass
# values with -v name=value and reference them as :'name' (safely quoted).
#   psql_q -v tenant=acme <<'SQL'
#   SELECT cell_id FROM tenants WHERE id = :'tenant';
#   SQL
psql_q() {
  "${COMPOSE[@]}" exec -T postgres \
    psql -U registry -d registry -X -q -v ON_ERROR_STOP=1 -At -F '|' "$@"
}

wait_for_postgres() {
  for _ in $(seq 1 60); do
    if "${COMPOSE[@]}" exec -T postgres pg_isready -U registry -d registry >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  die "postgres did not become ready"
}

ensure_network() {
  if ! docker network inspect "$CELLS_NETWORK" >/dev/null 2>&1; then
    log "creating docker network '$CELLS_NETWORK'"
    docker network create "$CELLS_NETWORK" >/dev/null
  fi
}

cell_exists() { k3d cluster get "$1" >/dev/null 2>&1; }

# render <template> KEY=VALUE... : replace __KEY__ placeholders.
render() {
  local tmpl="$1"; shift
  local expr=() kv
  for kv in "$@"; do
    expr+=(-e "s|__${kv%%=*}__|${kv#*=}|g")
  done
  sed "${expr[@]}" "$tmpl"
}

# create_cell <cell-id> <agents>
create_cell() {
  local cell="$1" agents="$2" cfg
  if cell_exists "$cell"; then
    ok "cell $cell already exists"
  else
    ensure_network
    cfg="$(mktemp -t "k3d-${cell}.XXXXXX")"
    render "$ROOT/k3d/cell.yaml.tmpl" CELL="$cell" AGENTS="$agents" >"$cfg"
    log "creating k3d cluster for cell $cell ($agents agents)"
    k3d cluster create --config "$cfg"
    rm -f "$cfg"
  fi
  import_app_image "$cell"
}

# The demo app image is built locally (make images) and imported into each
# cell's nodes; manifests use imagePullPolicy: Never.
app_image_id() { docker image inspect -f '{{.Id}}' "$APP_IMAGE" 2>/dev/null | sed 's/^sha256://' | cut -c1-12; }

import_app_image() {
  local cell="$1"
  [[ -n "$(app_image_id)" ]] || die "image $APP_IMAGE not found; run: make images"
  log "importing $APP_IMAGE into $cell"
  k3d image import "$APP_IMAGE" -c "$cell" >/dev/null
}

# apply_cell_system <cell-id> <kube-context>
apply_cell_system() {
  local cell="$1" ctx="$2"
  log "installing cell-system in $cell"
  render "$ROOT/k8s/cell-system/cell-system.yaml.tmpl" CELL="$cell" |
    kubectl --context "$ctx" apply -f - >/dev/null
  wait_for_ingress_crd "$ctx"
  kubectl --context "$ctx" -n cell-system rollout status deploy/cell-health --timeout=180s >/dev/null
  ok "cell $cell health endpoint ready"
}

# Traefik is installed by k3s' helm controller a little after the API is up.
wait_for_ingress_crd() {
  local ctx="$1"
  for _ in $(seq 1 90); do
    if kubectl --context "$ctx" -n kube-system get deploy traefik >/dev/null 2>&1 &&
       kubectl --context "$ctx" -n kube-system rollout status deploy/traefik --timeout=5s >/dev/null 2>&1; then
      return 0
    fi
    sleep 2
  done
  warn "traefik not ready in $ctx yet; ingress may take a moment"
}

# tier_sizing <tier> -> "replicas cpu mem"
tier_sizing() {
  case "$1" in
    standard)  echo "1 1 1Gi" ;;
    premium)   echo "2 2 2Gi" ;;
    dedicated) echo "3 8 8Gi" ;;
    *) die "unknown tier '$1'" ;;
  esac
}

# apply_tenant <tenant> <cell-id> <kube-context> <tier>
apply_tenant() {
  local tenant="$1" cell="$2" ctx="$3" tier="$4" replicas cpu mem
  read -r replicas cpu mem < <(tier_sizing "$tier")
  log "deploying tenant $tenant to $cell (tier=$tier replicas=$replicas)"
  render "$ROOT/k8s/tenant/tenant.yaml.tmpl" \
    TENANT="$tenant" CELL="$cell" TIER="$tier" HOST="$tenant.$BASE_DOMAIN" \
    REPLICAS="$replicas" CPU="$cpu" MEM="$mem" \
    APP_IMAGE="$APP_IMAGE" APP_IMAGE_ID="$(app_image_id)" |
    kubectl --context "$ctx" apply -f - >/dev/null
  kubectl --context "$ctx" -n "$tenant" rollout status deploy/app --timeout=180s >/dev/null
  ok "tenant $tenant running in $cell"
}

# ---------------------------------------------------------------- tools / PKI

# tools <cmd...> : run a command in the tools image (OpenSSL 3.5, curl, jq) on
# the edge network, with pki/ mounted at /pki.
tools() {
  docker run --rm --network "$EDGE_NETWORK" -v "$ROOT/pki":/pki \
    -e PKI_ALG="$PKI_ALG" -e BASE_DOMAIN="$BASE_DOMAIN" "$TOOLS_IMAGE" "$@"
}

# tjq <jq args...> : jq from the tools image, reading JSON on stdin. Needs -i,
# which tools() must not have: inside a `while read` loop docker -i would
# swallow the loop's remaining input.
tjq() { docker run --rm -i "$TOOLS_IMAGE" jq "$@"; }

# tools_offline <cmd...> : same, without the edge network (works before compose is up).
tools_offline() {
  docker run --rm -v "$ROOT/pki":/pki \
    -e PKI_ALG="$PKI_ALG" -e BASE_DOMAIN="$BASE_DOMAIN" "$TOOLS_IMAGE" "$@"
}

# pki_tenant <tenant> : ensure the tenant's root CA and a fresh demo client cert.
pki_tenant() {
  mkdir -p "$ROOT/pki"
  tools_offline pki tenant "$1" >/dev/null
  tools_offline pki user "$1" "$DEMO_USER" >/dev/null
}

# pki_bundle : regenerate the edge trust bundle from the tenants in the registry.
pki_bundle() {
  local ids
  ids="$(psql_q <<'SQL'
SELECT id FROM tenants ORDER BY id;
SQL
)"
  [[ -n "$ids" ]] || die "no tenants in the registry"
  # shellcheck disable=SC2086 # one argument per tenant id
  tools_offline pki bundle $ids
}

# edge_curl <cert-tenant|-> <host-tenant> [curl args...] : one request through the
# edge as <cert-tenant>'s demo user ("-" = no client certificate).
edge_curl() {
  local as="$1" host="$2"; shift 2
  local cert=()
  if [[ "$as" != "-" ]]; then
    cert=(--cert "/pki/tenants/$as/users/$DEMO_USER.crt" --key "/pki/tenants/$as/users/$DEMO_USER.key")
  fi
  tools curl -s --max-time 5 --cacert /pki/edge/ca.crt --connect-to "::edge:8443" \
    ${cert[@]+"${cert[@]}"} "$@" "https://$host.$BASE_DOMAIN:$EDGE_PORT/"
}

# probe <tenant> [cert-tenant] -> prints "<http-code> <x-cell-id>"
probe() {
  local tenant="$1" as="${2:-$1}" out
  out="$(edge_curl "$as" "$tenant" -o /dev/null -w '%{http_code} %header{x-cell-id}' 2>/dev/null || true)"
  read -r code cell <<<"$out"
  echo "${code:-000} ${cell:--}"
}
