---
title: The platform, not the manifest, decides which database a release touches, on every launch path
date: 2026-10-12
category: architecture-patterns
module: local node launch paths (internal/node), manifest contract, Helm chart
problem_type: architecture_pattern
component: service_layer
severity: high
applies_when:
  - "A release, its migrate run, or a restore or test instance connects to a stateful resource (database, bucket, queue)"
  - "A second instance of a service (records-restore, a later second service, a model-serving variant) shares code and a manifest shape with the first"
symptoms:
  - "M3 review P1: records-restore was not pinned to restore-db; its manifest's DATABASE_HOST decided where it connected, so a restore check could have written to the live database"
  - "After DATABASE_* became platform-set, a live restore drill found the migrate run had no endpoint at all: only the release's start path had been changed"
tags: [manifest, reserved-env, database-endpoint, restore-instance, migrate, launch-path, authority, helm, isolation]
---

# The platform, not the manifest, decides which database a release touches, on every launch path

## Context

The restore drill deploys `records-restore`, the same service code and manifest shape as `records`, against the isolated `restore-db`. Its verification writes (the acknowledged-write replay and a new write) must land on the restored copy, never on the live database. Until the M3 review, the endpoint came from the manifest's `DATABASE_HOST`, `DATABASE_PORT` and `DATABASE_NAME`. The node pinned the *credentials* to the right identity (KTD9), but the *server* was whatever the manifest said. A `records-restore` manifest copied from `records` would have pointed at the live `postgres`. The restore checks would then have passed, against the wrong database (plan ID87).

The first fix reserved the names and made the node set them when it started the release. A live restore drill then failed because the release's `migrate` pre-step, a separate subprocess launch, still got no endpoint (ID87, amended).

## Guidance

1. **Whatever decides which stateful resource a process touches is platform-owned.** `DATABASE_HOST`, `DATABASE_PORT`, `DATABASE_NAME` and `DATABASE_USER` are reserved env names, like `LISTEN_ADDR`, `ADMIN_ADDR`, `GOMEMLIMIT` and `GOMAXPROCS` (ID67). A manifest that sets one is `reserved_env_name`: `platform validate` and `deploy` refuse it (exit 2), and so does the node (400).
2. **One function computes the value from the service's identity, and every launch path uses it.** `(*Secrets).Endpoint` in `internal/node/secrets.go` returns the service's database target host, port 5432, and its identity's database name: `restore-db` for `records-restore`, `postgres` for `records`. Both the release start and the `migrate` run take it from there. The Helm chart sets the same names from the platform's `database` value (`TestChartSetsTheDatabaseEndpoint`).
3. **Test each launch path, not only the main one.** `TestRestoreTargetUsesItsIdentityOnItsServer` covers the mapping. `TestMigrateGetsThePinnedEndpoint` runs the migrate path with a helper process that dumps its environment. It failed on the previous runtime. An e2e case deploys a `records-restore` manifest aimed at the live server and expects CLI exit 2, node 400, and no `records-restore` state.

## Why This Matters

A manifest is developer input. Anything in it that chooses *which* data a process can change makes that input an authority over isolation. A restore check that verifies the wrong database is worse than no check: it reports a usable restore that was never tested. The fix has to cover every place a process is started, because the processes that touch the schema first (migrations) are the ones most easily forgotten, and the drill only exercised them once the manifest stopped carrying the value.

## When to Apply

- Adding any new instance kind: the second sample service (source milestone 5), restore or test instances, and a model-serving variant in `ml-serving-platform`.
- Adding any new subprocess the node launches for a release (another pre-start job, a backup sidecar): it gets `Endpoint`, and its own test.
- Adding any new stateful dependency (object storage, a queue): its location is reserved in the manifest and set by the platform from the service's identity.

## Examples

Refused (fixture `tests/fixtures/manifests/policy/reserved_env_name--database-host.yaml`):

```yaml
env:
  DATABASE_HOST: postgres   # reserved_env_name: the platform sets the database endpoint
```

Allowed configuration is limited to what the service reads that is not location: `LOG_LEVEL` in the template manifest, `LOG_LEVEL`/`REGION` in the fixtures.

## Related

- Plan ID67 and ID87, KTD9 (credentials by identity), KTD14 (restore drill).
- `docs/solutions/security-issues/destroy-must-not-delete-what-a-record-merely-references.md`: the same "input must not carry authority over shared state" principle, applied to deletion.
- Workspace `CLAUDE.md`, "Untrusted text never gains authority".
