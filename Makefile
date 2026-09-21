# Host entry points. The host needs only Docker, git and make; every
# toolchain command runs in the dev container.

export UID := $(shell id -u)
export GID := $(shell id -g)

COMPOSE := docker compose
DEV := $(COMPOSE) run --rm dev

.PHONY: build up ports down shell check-compose test test-integration toolchain lint \
        demo incident-drill restore-drill fault-drill helm-check rules-test ci clean purge-backups

build:
	$(COMPOSE) --profile tools build

# Generates credentials (once), starts the stack and waits for health checks.
up:
	$(COMPOSE) up -d --wait

# Same stack with Grafana and Prometheus published on 127.0.0.1 only.
ports:
	$(COMPOSE) -f compose.yaml -f compose.ports.yaml up -d --wait

# Stops the stack and keeps every volume.
down:
	$(COMPOSE) --profile tools down

shell:
	$(DEV) bash

check-compose:
	./scripts/check-compose.sh

test:
	$(DEV) go test ./...

test-integration:
	$(DEV) go test -count=1 -tags integration ./tests/integration/...

# Prints every pinned tool version from inside dev.
toolchain:
	$(DEV) go test -count=1 -v ./tests/toolchain/

lint:
	$(DEV) sh -c 'out=$$(gofmt -l .); test -z "$$out" || { echo "gofmt needed: $$out"; exit 1; }; go vet -tags integration,e2e ./... && golangci-lint run --build-tags integration,e2e ./...'

demo incident-drill restore-drill fault-drill helm-check rules-test ci clean purge-backups:
	@echo "make $@: not implemented in this milestone (M0)" >&2; exit 2
