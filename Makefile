SHELL := /bin/bash
.DEFAULT_GOAL := help

COMPOSE := docker compose
PSQL    := $(COMPOSE) exec postgres psql -U registry -d registry
ADMIN   := http://127.0.0.1:9090

.PHONY: help up prereqs network images db pki cells tenants router edge smoke \
        onboard promote add-cell cell-stop cell-start cell-drain cell-down cell-up \
        suspend resume curl cert registry metrics logs psql events \
        test test-integration stop start clean pki-clean

help: ## Show targets
	@awk 'BEGIN{FS=":.*## "} /^[a-zA-Z_-]+:.*## /{printf "  \033[36m%-18s\033[0m %s\n",$$1,$$2}' $(MAKEFILE_LIST)

# ---------------------------------------------------------------- bring-up
up: prereqs network images db pki cells tenants router edge smoke ## Create everything: registry, PKI, cells, tenants, router, edge
	@echo
	@echo "Try:  make curl T=tenant-a"
	@echo "      make curl T=acme AS=tenant-a      # another tenant's certificate -> 403"
	@echo "      make registry"

prereqs: ## Check required tools
	@for c in docker k3d kubectl curl; do command -v $$c >/dev/null || { echo "missing: $$c"; exit 1; }; done
	@docker info >/dev/null 2>&1 || { echo "docker is not running (start OrbStack)"; exit 1; }
	@echo "prerequisites ok"

network:
	@docker network inspect cells >/dev/null 2>&1 || docker network create cells >/dev/null

images: ## Build the tools image (OpenSSL 3.5, curl) and the demo tenant app image
	docker build -q -t cell-router/tools:dev tools >/dev/null
	docker build -q -t cell-router/tenant-app:dev apps/tenant-app >/dev/null
	@echo "images built"

db: network ## Start PostgreSQL (tenant registry)
	$(COMPOSE) up -d --wait postgres

pki: db ## Edge cert + a root CA and demo client cert per tenant (PKI_ALG=ML-DSA-65|P-384)
	scripts/pki.sh sync

cells: db ## Create a k3d cluster for every cell in the registry (imports the app image)
	scripts/create-cells.sh

tenants: db ## Deploy every tenant to its cell
	scripts/deploy-tenants.sh

router: network db ## Build and start the tenant router (internal only)
	$(COMPOSE) up -d --build --wait router
	@curl -sf $(ADMIN)/readyz >/dev/null && echo "router ready (admin :9090)"

edge: router ## Start the Envoy edge on :8443 (TLS 1.3, mTLS, tenant check)
	$(COMPOSE) up -d edge
	@for i in $$(seq 1 30); do curl -sf http://127.0.0.1:9901/ready >/dev/null && break; sleep 1; done
	@curl -sf http://127.0.0.1:9901/ready >/dev/null && echo "edge ready on :8443 (admin 127.0.0.1:9901)"

smoke: ## Check routing and tenant isolation through the edge (Go: smoke/)
	@if command -v go >/dev/null && go version >/dev/null 2>&1; then cd smoke && go run .; \
	else docker run --rm --network cell-router_edge -v "$$PWD":/src -w /src/smoke \
	  -e EDGE_ADDR=edge:8443 -e PKI_DIR=/src/pki \
	  -e DATABASE_URL="postgres://router_ro:router_ro@postgres:5432/registry?sslmode=disable" \
	  golang:1.27-alpine go run .; fi

# ---------------------------------------------------------------- operations
onboard: ## Onboard a tenant: make onboard T=globex [TIER=premium] [CELL=shared-2]
	@test -n "$(T)" || { echo "usage: make onboard T=<tenant> [TIER=standard|premium] [CELL=<cell>]"; exit 1; }
	scripts/onboard-tenant.sh $(T) $(if $(TIER),--tier $(TIER)) $(if $(CELL),--cell $(CELL))

promote: ## Move a tenant to its own dedicated cell: make promote T=tenant-c
	@test -n "$(T)" || { echo "usage: make promote T=<tenant>"; exit 1; }
	scripts/promote-tenant.sh $(T)

add-cell: ## Add a shared cell: make add-cell CELL=shared-3
	@test -n "$(CELL)" || { echo "usage: make add-cell CELL=<cell>"; exit 1; }
	scripts/add-shared-cell.sh $(CELL)

cell-stop: ## Simulate a cell outage: make cell-stop CELL=shared-1
	@test -n "$(CELL)" || { echo "usage: make cell-stop CELL=<cell>"; exit 1; }
	k3d cluster stop $(CELL)

cell-start: ## Recover a stopped cell: make cell-start CELL=shared-1
	@test -n "$(CELL)" || { echo "usage: make cell-start CELL=<cell>"; exit 1; }
	k3d cluster start $(CELL)

cell-drain: ## Stop placing new tenants on a cell: make cell-drain CELL=shared-1
	scripts/set-state.sh cell $(CELL) draining

cell-down: ## Take a cell out of service (503): make cell-down CELL=shared-1
	scripts/set-state.sh cell $(CELL) down

cell-up: ## Put a cell back in service: make cell-up CELL=shared-1
	scripts/set-state.sh cell $(CELL) active

suspend: ## Suspend a tenant (403): make suspend T=tenant-b
	scripts/set-state.sh tenant $(T) suspended

resume: ## Resume a tenant: make resume T=tenant-b
	scripts/set-state.sh tenant $(T) active

# AS is also a make built-in (the assembler, "as"): only honour one the user set.
curl: ## Call a tenant through the edge: make curl T=acme [AS=tenant-a] [P=/path]
	@test -n "$(T)" || { echo "usage: make curl T=<tenant> [AS=<cert-tenant>] [P=/path]"; exit 1; }
	@scripts/tcurl.sh $(T) $(if $(filter-out default,$(origin AS)),--as $(AS)) $(if $(P),$(P)) -i

cert: ## Issue a client certificate: make cert T=acme U=alice
	@test -n "$(T)" -a -n "$(U)" || { echo "usage: make cert T=<tenant> U=<user>"; exit 1; }
	scripts/pki.sh user $(T) $(U)

# ---------------------------------------------------------------- inspection
registry: ## Show the router's live view: cells, health, tenants
	@curl -s $(ADMIN)/debug/registry | (command -v jq >/dev/null && jq . || cat)

metrics: ## Show router metrics
	@curl -s $(ADMIN)/metrics

logs: ## Tail router logs
	$(COMPOSE) logs -f router

psql: ## Open psql on the registry
	$(PSQL)

events: ## Show the tenant audit trail
	@$(PSQL) -c "SELECT at, tenant_id, event, from_cell, to_cell, from_state, to_state FROM tenant_events ORDER BY at DESC LIMIT 30;"

# ---------------------------------------------------------------- tests
test: ## Unit tests: router, tenant app, smoke (uses local Go, else a Go container)
	@for m in router apps/tenant-app smoke; do \
	  if command -v go >/dev/null && go version >/dev/null 2>&1; then (cd $$m && go test ./...) || exit 1; \
	  else docker run --rm -v "$$PWD/$$m":/src -w /src golang:1.27-alpine go test ./... || exit 1; fi; \
	done

test-integration: ## Registry tests against a throwaway Postgres with the real schema
	@docker rm -f cell-router-it >/dev/null 2>&1 || true
	docker run -d --name cell-router-it -e POSTGRES_DB=registry -e POSTGRES_USER=registry \
	  -e POSTGRES_PASSWORD=registry -p 127.0.0.1:55432:5432 \
	  -v "$$PWD/db/init":/docker-entrypoint-initdb.d:ro postgres:17-alpine >/dev/null
	@until docker exec cell-router-it psql -U registry -d registry -c 'select 1 from tenants limit 1' >/dev/null 2>&1; do sleep 1; done
	@set -e; trap 'docker rm -f cell-router-it >/dev/null' EXIT; \
	if command -v go >/dev/null; then \
	  cd router && TEST_DATABASE_URL="postgres://registry:registry@127.0.0.1:55432/registry?sslmode=disable" go test -count=1 -v ./internal/registry/; \
	else \
	  docker run --rm --network host -v "$$PWD/router":/src -w /src \
	    -e TEST_DATABASE_URL="postgres://registry:registry@127.0.0.1:55432/registry?sslmode=disable" \
	    golang:1.27-alpine go test -count=1 -v ./internal/registry/; \
	fi

# ---------------------------------------------------------------- lifecycle
stop: ## Stop cells and edge services, keep data
	-@for c in $$(k3d cluster list --no-headers 2>/dev/null | awk '{print $$1}' | grep -E '^(shared-|dedicated-)'); do k3d cluster stop $$c; done
	$(COMPOSE) stop

start: network ## Start everything again after 'make stop'
	$(COMPOSE) up -d --wait postgres
	-@for c in $$(k3d cluster list --no-headers 2>/dev/null | awk '{print $$1}' | grep -E '^(shared-|dedicated-)'); do k3d cluster start $$c; done
	$(COMPOSE) up -d --wait router
	$(COMPOSE) up -d edge

clean: ## Delete all cells, containers and registry data (keeps pki/)
	scripts/teardown.sh

pki-clean: ## Delete all demo CAs and certificates in pki/ (e.g. to switch PKI_ALG)
	rm -rf pki
