# cloud-developer-platform

A local developer platform for one stateful Go record service: create,
validate, deploy, observe, roll back, restore and remove it through one
workflow. Every result is **local**: Kubernetes install (B1), AWS (B2) and
hosted CI (B3) are pending; see `../BLOCKERS.md` and the plan in
`docs/plans/`.

Status: milestone M0 (environment). Later milestones add the CLI lifecycle,
the local node, telemetry and the drills.

## Requirements

The host needs only Docker (with Compose v2), git and make. Everything else
runs in containers of the compose project `ch-cloud-developer-platform`,
capped at about 3 CPUs and 4.3 GB in total. No host ports are published
unless you run `make ports` (127.0.0.1 only).

## Quick start

```sh
make build          # dev, registry, postgres and prometheus images
make up             # generate credentials once, start the stack, mirror the base image
make toolchain      # print every pinned tool version from inside dev
make check-compose  # allowlist, caps, track budget, users, privilege, mounts, ports
make test           # unit tests in dev
make test-integration
make build-check    # two ko builds of one commit give one digest; drillbad differs
make down           # stop; volumes (credentials, data) are kept
```

`bin/platform <command>` runs the platform CLI inside `dev`.

`scripts/check-compose-negctl.sh <dir>` proves check-compose can fail: it runs
it against each fixture in `tests/fixtures/compose/negative-*.yaml` in a
separate project (stop the main stack first with `make down`).

## Credentials

`secrets-init` generates every credential once, with `crypto/rand`, into the
`bootstrap-secrets`, `node-secrets` and `ops-secrets` volumes, and never
overwrites one. Its binary is built into the `dev` image, so after changing
`cmd/secretsinit` run `make build` before `make up`.

Partial resets are not supported. If a credential volume is lost while the
database volume survives, `secrets-init` refuses to start (new values would
not match what PostgreSQL holds) and points to a full reset:

```sh
docker compose --profile '*' down -v   # removes every volume of this project, including the database
make up
```

## Services

| Service | Runs as | Cap | Notes |
|---|---|---|---|
| `secrets-init` | host UID | 0.1 CPU, 64 MB | one-shot; generates credentials, never overwrites |
| `dev` | host UID | 1.25 CPU, 2 GB | toolchain; only service with the repo bind mount; sees only `ops-secrets` (read-only) |
| `registry` | host UID | 0.1 CPU, 128 MB | `registry:3`, plain HTTP on the compose network |
| `postgres` | image `postgres` (999) | 0.4 CPU, 512 MB | PostgreSQL 17 |
| `prometheus` | host UID | 0.25 CPU, 384 MB | |
| `grafana` | image `grafana` (472) | 0.2 CPU, 256 MB | anonymous Viewer; no login form, no basic auth |
