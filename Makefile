# Fugu developer shortcuts. Run `make help` for the list.
#
# Go code is Linux-only (openat2, pty, ...), so Go tests run inside Docker.

SHELL := /bin/bash

COMPOSE      ?= docker compose -f demo/compose.yaml
GO_IMAGE     ?= golang:1.27
DEMO_URL     ?= http://localhost:$(or $(FUGU_DEMO_PORT),8080)
DEMO_USER    ?= admin@fugu.local
DEMO_PASS    ?= fugudemo
VITE_PORT    ?= 5173

GO_DOCKER = docker run --rm \
	-v "$(CURDIR)":/src \
	-v pp-gomod:/go/pkg/mod \
	-v pp-gocache:/root/.cache/go-build \
	-w /src $(GO_IMAGE)

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

## ---- demo instance -------------------------------------------------------

.PHONY: demo
demo: ## Build and start the demo panel on http://localhost:8080 (seeded, sqlite, single container)
	$(COMPOSE) up -d --build --wait
	@echo ""
	@echo "  Fugu demo is up: $(DEMO_URL)"
	@echo "  Login:           $(DEMO_USER) / $(DEMO_PASS)"
	@echo "  Other accounts:  operator@, moderator@, player@, newbie@fugu.local (same password)"
	@echo "  API client:      fugu-demo-admin / fugu-demo-secret (grant_type=client_credentials)"
	@echo "  Stop: make demo-down   Wipe data: make demo-reset   Logs: make demo-logs"
	@echo ""

.PHONY: demo-down
demo-down: ## Stop the demo (keeps its data volume)
	$(COMPOSE) down

.PHONY: demo-reset
demo-reset: ## Stop the demo, delete its data and start fresh
	$(COMPOSE) down -v
	$(MAKE) demo

.PHONY: demo-logs
demo-logs: ## Follow the demo container logs
	$(COMPOSE) logs -f

.PHONY: demo-dev
demo-dev: demo client/node_modules ## Demo backend in Docker + vite dev server with hot reload on http://localhost:5173
	cd client && yarn --cwd api build
	@echo ""
	@echo "  Vite dev server: http://localhost:$(VITE_PORT) (proxying API calls to $(DEMO_URL))"
	@echo ""
	cd client/frontend && FUGU_DEV_BACKEND=$(DEMO_URL) yarn vite --port $(VITE_PORT) --strictPort

client/node_modules: client/yarn.lock
	cd client && yarn install --frozen-lockfile
	@touch client/node_modules

## ---- build & test --------------------------------------------------------

.PHONY: build-frontend
build-frontend: client/node_modules ## Build the frontend into client/frontend/dist (embedded by the Go binary)
	cd client && yarn build

client/frontend/dist/index.html:
	$(MAKE) build-frontend

.PHONY: test
test: test-go ## Run all tests

.PHONY: test-go
test-go: client/frontend/dist/index.html ## Run Go vet and tests inside Docker (golang image)
	$(GO_DOCKER) sh -c 'go vet ./... && go test ./...'

.PHONY: test-migration
test-migration: client/frontend/dist/index.html ## End-to-end Debian migration test: upstream PufferPanel .deb -> Fugu .deb -> rollback, real systemd (E2E_DISTROS="debian:bookworm ubuntu:24.04")
	docker run --rm -v "$(CURDIR)":/mnt:ro -w /mnt koalaman/shellcheck:stable -x \
		scripts/*.sh scripts/test/*.sh scripts/test/fake-systemctl packaging/*.sh packaging/scripts/*.sh test/e2e/migration/*.sh
	test/e2e/migration/run.sh

.PHONY: test-network-e2e
test-network-e2e: client/frontend/dist/index.html ## Network spin-up end-to-end test: real Velocity + Paper (fill.papermc.io), spin-up, power, teardown (BLV_JAR=... for runtime registration)
	docker run --rm -v "$(CURDIR)":/mnt:ro -w /mnt koalaman/shellcheck:stable -x test/e2e/network/*.sh
	test/e2e/network/run.sh

.PHONY: test-server-move
test-server-move: client/frontend/dist/index.html ## Move a server between two real fugu nodes and back inside Docker
	scripts/test/run-server-move-e2e.sh

.PHONY: test-upstream-compat
test-upstream-compat: client/frontend/dist/index.html ## Mix fugu with upstream PufferPanel (UPSTREAM_REF, WITH_POSTGRES=1) inside Docker
	scripts/test/run-upstream-compat.sh

## ---- packages ------------------------------------------------------------

PKG_GO_IMAGE ?= golang:1.27-bookworm
NFPM_IMAGE   ?= goreleaser/nfpm:v2.49.2
PKG_ARCHES   ?= amd64 arm64
PKG_FORMATS  ?= deb rpm
PKG_VERSION  ?= $(shell packaging/version.sh)
PKG_HASH     ?= $(shell git rev-parse --short=8 HEAD 2>/dev/null || echo unknown)

.PHONY: packages
packages: client/frontend/dist/index.html ## Build the fugu .deb and .rpm for amd64 and arm64 into out/ (Docker, nfpm)
	docker run --rm \
		-v "$(CURDIR)":/src -v pp-gomod:/go/pkg/mod -v pp-gocache:/root/.cache/go-build -w /src \
		-e VERSION="$(PKG_VERSION)" -e HASH="$(PKG_HASH)" -e ARCHES="$(PKG_ARCHES)" \
		$(PKG_GO_IMAGE) sh packaging/build-binaries.sh
	@set -e; for arch in $(PKG_ARCHES); do for fmt in $(PKG_FORMATS); do \
		echo "### fugu $(PKG_VERSION) $$arch $$fmt"; \
		docker run --rm -v "$(CURDIR)":/src -w /src -e VERSION="$(PKG_VERSION)" -e ARCH="$$arch" \
			$(NFPM_IMAGE) pkg -f packaging/nfpm.yaml -p "$$fmt" -t out/; \
	done; done
	@ls -l out/*.deb out/*.rpm

.PHONY: test-install
test-install: client/frontend/dist/index.html ## Test scripts/install.sh in debian, ubuntu, fedora and rocky against a local release server and repo
	bash scripts/tests/install.sh

.PHONY: test-packages
test-packages: client/frontend/dist/index.html ## Install/upgrade/remove the packages in debian, ubuntu, fedora and rocky containers
	bash scripts/tests/packages.sh
