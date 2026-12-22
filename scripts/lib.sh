#!/usr/bin/env bash
# Shared helpers for the ops scripts. Source it; don't run it.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BASE_DOMAIN="${BASE_DOMAIN:-app.localhost}"
ROUTER_URL="${ROUTER_URL:-http://localhost:8080}"
CELLS_NETWORK="cells"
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
    return 0
  fi
  ensure_network
  cfg="$(mktemp -t "k3d-${cell}.XXXXXX")"
  render "$ROOT/k3d/cell.yaml.tmpl" CELL="$cell" AGENTS="$agents" >"$cfg"
  log "creating k3d cluster for cell $cell ($agents agents)"
  k3d cluster create --config "$cfg"
  rm -f "$cfg"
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
    REPLICAS="$replicas" CPU="$cpu" MEM="$mem" |
    kubectl --context "$ctx" apply -f - >/dev/null
  kubectl --context "$ctx" -n "$tenant" rollout status deploy/app --timeout=180s >/dev/null
  ok "tenant $tenant running in $cell"
}

# probe <tenant> -> prints "<http-code> <x-cell-id>"
probe() {
  local tenant="$1" headers code cell
  headers="$(curl -s -o /dev/null -D - --max-time 5 \
    -H "Host: $tenant.$BASE_DOMAIN" "$ROUTER_URL/" 2>/dev/null || true)"
  code="$(printf '%s' "$headers" | awk 'NR==1{print $2}')"
  cell="$(printf '%s' "$headers" | tr -d '\r' | awk -F': ' 'tolower($1)=="x-cell-id"{print $2}')"
  echo "${code:-000} ${cell:--}"
}
