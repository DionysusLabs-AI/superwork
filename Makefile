SHELL := /bin/bash
GO ?= go
COMPOSE := docker compose -f distro/compose/docker-compose.yml --env-file distro/compose/.env

.PHONY: verify test build web-build compose-up compose-down compose-logs e2e

verify: test build web-build

test:
	$(GO) test ./... 2>&1 | tail -40

build:
	CGO_ENABLED=0 $(GO) build -trimpath -o bin/superwork ./cmd/superwork
	CGO_ENABLED=0 $(GO) build -trimpath -o bin/swlic ./cmd/swlic

web-build:
	cd web && npm run build

compose-up:
	$(COMPOSE) up -d --build

compose-down:
	$(COMPOSE) down

compose-logs:
	$(COMPOSE) logs -f --tail=100

e2e:
	bash e2e/run_e2e.sh
