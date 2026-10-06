# Host entry points. The host needs only Docker, git and make; every
# toolchain command runs in the dev container.

export UID := $(shell id -u)
export GID := $(shell id -g)

COMPOSE := docker compose
DEV := $(COMPOSE) run --rm dev

.PHONY: build up ports down shell check-compose test test-integration toolchain build-check lint \
        demo incident-drill restore-drill fault-drill helm-check rules-test ci clean purge-backups

build:
	$(COMPOSE) --profile tools build

# Generates credentials (once), starts the stack, waits for health checks and
# mirrors the pinned base image into the local registry (skipped when present).
up:
	$(COMPOSE) up -d --wait
	$(DEV) scripts/mirror-base.sh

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

# Unit tests, then the drill's bad build (-tags drillbad) of the record service.
test:
	$(DEV) sh -c 'go test -count=1 -v ./... && go test -count=1 -v -tags drillbad ./templates/go-records/internal/api/'

test-integration:
	$(DEV) go test -count=1 -v -tags integration ./tests/integration/... ./templates/...

# Prints every pinned tool version from inside dev.
toolchain:
	$(DEV) go test -count=1 -v ./tests/toolchain/

# Two ko builds of the same commit give one digest; the drillbad build differs;
# images pull by digest from the local registry. Needs `make up`.
build-check:
	$(DEV) go test -count=1 -v -tags e2e ./tests/e2e/

lint:
	$(DEV) sh -c 'out=$$(gofmt -l .); test -z "$$out" || { echo "gofmt needed: $$out"; exit 1; }; go vet -tags integration,e2e ./... && go vet -tags drillbad ./templates/... && golangci-lint run --build-tags integration,e2e ./...'

demo incident-drill restore-drill fault-drill helm-check rules-test ci clean purge-backups:
	@echo "make $@: not implemented in this milestone (M0)" >&2; exit 2
