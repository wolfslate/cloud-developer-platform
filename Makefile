# Host entry points. The host needs only Docker, git and make; every
# toolchain command runs in the dev container.

# Every recipe line runs in bash with errexit, nounset and pipefail, so a
# failing command in a pipeline or a list fails the target.
SHELL := bash
.SHELLFLAGS := -euo pipefail -c

export UID := $(shell id -u)
export GID := $(shell id -g)

COMPOSE := docker compose
DEV := $(COMPOSE) run --rm dev

.PHONY: build up ports down shell check-compose test test-integration toolchain build-check lint backups-volume \
        demo failure-deploys interrupted-destroy clean purge-backups fresh-clone fresh-clone-abort-check fresh-clone-restart-check \
        incident-drill restore-drill fault-drill drill-interrupt-check helm-check actionlint rules-test ci

build:
	$(COMPOSE) --profile tools build

# Generates credentials (once), starts the stack, waits for health checks and
# mirrors the pinned base image into the local registry (skipped when present).
up: backups-volume
	./scripts/stack-baseline.sh up
	$(DEV) scripts/mirror-base.sh

# The external backups volume (KTD15), created once with the repo's labels.
BACKUPS := $${COMPOSE_PROJECT_NAME:-ch-cloud-developer-platform}-backups
backups-volume:
	@docker volume inspect $(BACKUPS) >/dev/null 2>&1 || docker volume create \
	  --label jobs.team=ch --label jobs.repo=cloud-developer-platform --label jobs.retained=backups $(BACKUPS) >/dev/null

# Same stack with Grafana and Prometheus published on 127.0.0.1 only.
ports:
	$(COMPOSE) -f compose.yaml -f compose.ports.yaml up -d --wait

# Stops the stack and keeps every volume.
down:
	$(COMPOSE) --profile tools down

shell: backups-volume
	$(DEV) bash

check-compose: backups-volume
	./scripts/check-compose.sh

# Unit tests, then the drill's bad build (-tags drillbad) of the record service.
test: backups-volume
	$(DEV) sh -c 'go test -count=1 -v ./... && go test -count=1 -v -tags drillbad ./templates/go-records/internal/api/'

test-integration: backups-volume
	$(DEV) go test -count=1 -v -tags integration ./tests/integration/... ./templates/...

# Prints every pinned tool version from inside dev.
toolchain: backups-volume
	$(DEV) go test -count=1 -v ./tests/toolchain/

# Two ko builds of the same commit give one digest; the drillbad build differs;
# images pull by digest from the local registry. Needs `make up`.
build-check: backups-volume
	$(DEV) go test -count=1 -v -tags e2e ./tests/e2e/

lint: backups-volume
	$(DEV) sh -c 'out=$$(gofmt -l .); test -z "$$out" || { echo "gofmt needed: $$out"; exit 1; }; go vet -tags integration,e2e ./... && go vet -tags drillbad ./templates/... && golangci-lint run --build-tags integration,e2e ./...'

# create, build, validate, deploy, second deploy, rollback, destroy under the
# node's run lease; log in runs/<run-id>/demo.log (U9).
demo: up
	./scripts/one-runner.sh $(DEV) scripts/demo.sh

# A deploy each of a bad image, a missing secret and a failing readiness
# check, with a probe client that must see no failed request (M2 exit).
failure-deploys: up
	./scripts/one-runner.sh $(DEV) go test -count=1 -v -tags e2e -run TestFailedDeploysKeepServing ./tests/e2e/

# A destroy interrupted by killing the node finishes on rerun (AE6).
interrupted-destroy: up
	./scripts/one-runner.sh ./scripts/interrupted-destroy.sh

# Destroy, inventory, down -v; the backups volume is retained (KTD15).
clean:
	./scripts/one-runner.sh ./scripts/clean.sh

# Removes the retained backups volume, only if its labels say it is this
# repo's backups volume.
purge-backups:
	@test "$$(docker volume inspect --format '{{index .Labels "jobs.repo"}} {{index .Labels "jobs.retained"}}' $(BACKUPS) 2>/dev/null)" = "cloud-developer-platform backups" \
	  || { echo "purge-backups: $(BACKUPS) is not this repo's backups volume; not removing it" >&2; exit 1; }
	docker volume rm $(BACKUPS)

# make demo and make clean from a fresh clone of HEAD under project
# ch-cdp-fresh-<time>-<pid>, unique per run (KTD19, ID95).
fresh-clone:
	./scripts/one-runner.sh ./scripts/fresh-clone.sh

# A second fresh-clone run refuses while one is running, and SIGTERM leaves
# nothing of the interrupted run's project (ID95).
fresh-clone-abort-check:
	./scripts/one-runner.sh ./scripts/fresh-clone-abort-check.sh

# After a fresh clone the main stack's next make up succeeds (ID97).
fresh-clone-restart-check:
	./scripts/one-runner.sh ./scripts/fresh-clone-restart-check.sh

# promtool: the Prometheus configuration and rules, and the rule unit tests
# (plan U11).
rules-test: backups-volume
	$(DEV) sh -c 'promtool check rules observability/prometheus/rules/records.yml && cd observability/prometheus/rules && promtool test rules records_test.yml'

# The operational drills (plan U12-U14). Each runs its driver detached in dev
# and performs the host steps it asks for (scripts/drill.sh); outputs in
# runs/<run-id>/.
incident-drill: up
	./scripts/one-runner.sh ./scripts/drill.sh incident

restore-drill: up
	./scripts/one-runner.sh ./scripts/drill.sh restore

fault-drill: up
	./scripts/one-runner.sh ./scripts/drill.sh fault-outage
	./scripts/one-runner.sh ./scripts/drill.sh fault-rotation

# A drill interrupted as Ctrl-C would leaves nothing behind (ID91).
drill-interrupt-check: up
	./scripts/one-runner.sh ./scripts/drill-interrupt-check.sh

# The Helm chart rendered from the known-good manifest and validated with
# kubeconform (strict) against the vendored Kubernetes 1.34 schemas, plus
# the chart's failure cases (KTD8).
helm-check: backups-volume
	$(DEV) go test -count=1 -v -run 'TestKnownGoodManifestRendersAndValidates|TestUnknownValueFailsAtRender|TestLimitBelowRequestFailsPolicyFirst|TestTamperedSchemaFailsTheChecksum|TestSchemaValidationRejectsABadObject|TestLongSecretNamesKeepVolumeNamesShort|TestChartSetsTheDatabaseEndpoint' ./internal/contracts/

# The workflow that mirrors make ci, checked offline (it never runs: B3).
actionlint: backups-volume
	$(DEV) actionlint .github/workflows/ci.yml

# Everything above except the drills and the fresh clone (plan U15).
ci: up
	./scripts/one-runner.sh ./scripts/ci.sh
