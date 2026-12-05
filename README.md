# cloud-developer-platform

A developer platform for one stateful Go record service. You create, validate, deploy, observe, roll back, restore and remove the service through one CLI and one release record. This first release (`v0.1.0-local`) runs **locally only**:

- **Kubernetes install** is pending (B1). The Helm chart is rendered and schema-checked on every deploy but never installed.
- **AWS** is pending (B2).
- **Hosted CI** is pending (B3). `make ci` runs the same steps locally.

The blockers are listed in `../BLOCKERS.md`, the plan in `docs/plans/`, and the release report in `docs/release/v0.1.0-local.md`.

## What it does

- **Service contract.** A manifest (`service.yaml`, contract `platform.ch/v1`) declares the image digest, port, readiness path, resources, configuration and secret references. `platform validate` checks it strictly: unknown fields, inline secrets, tags instead of digests, foreign registries, reserved names, and secrets of other services are all refused. It also resolves the image and secrets against the live registry and node.
- **Lifecycle on a local node.** The node is an unprivileged Go process that stands in for the cluster (ADR 0002).
  - It pulls the image by digest and runs it in one of two slots.
  - It moves traffic only after readiness passes, and writes the release record before it moves traffic.
  - It keeps the previous release serving when a deploy fails, rolls back to the last good release, and destroys only what it created.
- **Record service template.** Idempotent writes: a record and its receipt are written in one transaction, and a retry with the same key returns the same receipt.
- **Telemetry and drills.** An open-loop synthetic client feeds Prometheus. Two alerts are unit-tested with promtool, and a Grafana dashboard shows them. Four drills build their reports from raw data:
  - an incident (bad deploy, alert, rollback);
  - a restore (backup, restore into a separate server, verify, RTO and RPO);
  - a database outage;
  - a credential rotation.

## Status

| | |
|---|---|
| Implemented and verified locally | M1 contracts and the record service; M2 local lifecycle (CLI, node, Helm render, destroy, clean, fresh clone); M3 load client, alerts, dashboard, incident, restore, outage and rotation drills; R1 `make ci` |
| Evidence | `docs/evidence/m0.md`, `m1.md`, `m2.md`, `m3.md`, `r1.md` |
| Pending | Kubernetes install of the chart (B1), AWS milestone 4 (B2), hosted CI run (B3); per-release CPU/memory enforcement and credential isolation (local node, see Limitations) |

## Requirements

- The host needs only Docker (with Compose v2), git and make. Everything else runs in containers of the compose project `ch-cloud-developer-platform`.
- Resources: the long-running stack caps at 1.55 CPU and 2.2 GB. The `dev` toolchain container adds 1.25 CPU and 2 GB while a command runs, and `restore-db` adds 0.2 CPU and 256 MB during a restore drill. Everything stays within 3 CPUs and 5 GiB, which `make check-compose` asserts.
- No host ports are published unless you run `make ports` (Grafana and Prometheus, on 127.0.0.1 only).

## Quick start

```sh
make build          # images: dev, registry, node, postgres, prometheus, grafana, loadgen, restore-db
make up             # generate credentials once, start the stack, mirror the base image
make demo           # create, build, validate, deploy, deploy again, roll back, destroy
make ci             # check-compose, lint, unit and integration tests, Helm, rules, actionlint, e2e smoke
```

Expected output: `make demo` ends with

```
demo: passed (run demo-…): records/r1, records/r2, rollback records/r3 to records/r1, destroyed; outputs in runs/demo-…
```

and `make ci` ends with `ci: exit status 0; outputs in runs/ci-…`, each step's exit status on its own line.

`bin/platform <command>` runs the CLI inside `dev`:

```sh
bin/platform create records
bin/platform build records
bin/platform validate services/records/service.yaml
bin/platform deploy services/records/service.yaml
bin/platform status records
bin/platform rollback records
bin/platform secret rotate records records-db-app
bin/platform destroy records
```

The full deploy flow is in `docs/runbooks/deploy.md`.

## Drills

| Target | What it measures | Report |
|---|---|---|
| `make incident-drill` | Deploys a bad revision under fixed load (2 valid requests per second), waits for the failure alert, rolls back, observes recovery | `runs/incident-…/report.md` |
| `make restore-drill` | Backs up at a quiet boundary, restores into a separate empty server, deploys a test instance, verifies it; measures RTO and RPO against the declared targets | `runs/restore-…/report.md` |
| `make fault-drill` | A 30 s PostgreSQL outage, then a credential rotation, both under load: bounded errors and recovery time | `runs/fault-outage-…`, `runs/fault-rotation-…` |
| `make drill-interrupt-check` | Interrupts a drill as Ctrl-C would and checks it left nothing behind | `runs/drill-interrupt-check-…/check.log` |

- One drill, demo or CI run uses the stack at a time: `scripts/one-runner.sh` holds a host lock, and the node holds a run lease.
- A drill works only on a service it creates.
- Every figure in a report is a drill measurement, not an SLO result. The proposed targets (99.9% success; 99% within 250 ms; 30-day windows) are stated, never claimed as met.

## Cleanup

```sh
make clean          # destroy every service through the node, then remove the stack and its volumes; prints an inventory
make purge-backups  # remove the retained backups volume (only if its labels mark it as this repo's)
```

`make clean` reports every object as `owned-removed`, `retained` (with its removal command) or `failed-to-delete`, and exits non-zero on any `failed-to-delete`. See `docs/runbooks/teardown.md`.

## Limitations

- **The local node is not a cluster.** Release processes share the node's user, so credentials are `not isolated (local node)`. CPU and memory limits are `declared, not enforced`; only `GOMEMLIMIT` and `GOMAXPROCS` are set from them. `platform status` prints both notes.
- **The Helm chart is never installed (B1).** Each deploy renders it and validates it with kubeconform, strict, against vendored Kubernetes 1.34 schemas.
- **The registry runs no garbage collection.** Blobs are removed with the registry volume by `make clean`.
- **The incident drill's bad revision fails only reads**, because the client alternates creates and reads. The outage drill shows failed writes.
- More, with the evidence for each, in `docs/release/v0.1.0-local.md`.

## Credentials

`secrets-init` generates every credential once with `crypto/rand` and never overwrites one. The values go into the `bootstrap-secrets`, `node-secrets` and `ops-secrets` volumes. Mounts are restricted:

- `dev` sees only `ops-secrets`, read-only;
- `restore-db` and `loadgen` each see a single file of it;
- PostgreSQL receives SCRAM verifiers, never a plaintext password.

After changing `cmd/secretsinit`, run `make build`. Partial resets are not supported: `docker compose --profile '*' down -v` removes every volume, the database included, and `make up` starts over.

## Layout

| Path | What |
|---|---|
| `cmd/platform`, `cmd/node`, `cmd/loadgen`, `cmd/drill`, `cmd/secretsinit` | the CLI, the local node, the synthetic client, the drill driver, credential generation |
| `internal/contracts` | manifest contract, Helm values and rendering, backup verification |
| `internal/node`, `internal/drill`, `internal/report` | node runtime and API, drill harness, report builders |
| `drills/` | the incident, restore and fault drills and their declared configuration |
| `templates/go-records` | the record service template that `platform create` copies |
| `deploy/helm`, `observability/` | the chart and schemas; Prometheus rules and tests, Grafana provisioning |
| `scripts/` | check-compose and its negative controls, drills' host side, evidence and CI runners |
| `docs/` | plan, decisions (ADRs), runbooks, evidence, release report |

## License

MIT, see `LICENSE`.
