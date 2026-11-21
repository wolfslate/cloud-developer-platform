# Runbook: deploy, check, roll back

Scope: local stack (`make up`). The node stands in for the cluster
(ADR 0002); the Helm chart is rendered and checked on every deploy but not
installed (B1).

## Deploy

```sh
bin/platform create records                 # copy the template to services/records (refuses to overwrite)
bin/platform build records                  # ko build, push by digest, write the digest into service.yaml, record the image with the node
bin/platform validate services/records/service.yaml
bin/platform deploy services/records/service.yaml
```

`validate` and `deploy` refuse (exit 2) a manifest that fails the contract.
Each refusal names the field and the rule: unknown fields, inline secrets, a
tag instead of a digest, another registry, a reserved name (the platform
sets `LISTEN_ADDR`, `ADMIN_ADDR`, `DATABASE_*`, `GOMEMLIMIT` and
`GOMAXPROCS`), or another service's secret. The node re-checks everything,
whatever the CLI did.

`deploy` waits until the release serves or fails (default 180 s; `--timeout`).
Exit codes: 0 serving, 1 failed, 2 invalid input, 3 node unreachable, 4
locked (another operation or another run's lease holds the service).

A release moves `pending → pulling → starting → probing → switching →
serving`. The proxy moves to it only after readiness passes, and the release
record is written first. A failed release (`image_pull`, `secret_missing`,
`start_exit`, `readiness_timeout`, `node_restart`) leaves the previous
release serving.

## Check

```sh
bin/platform status records
```

It shows the serving release (digest, manifest hash, Helm hash, configuration
revision, slot, proxy target), the declared resources (`not enforced (local
node)`), and every release with its kind, phase, failure reason, source and
the run that made it.

## Roll back

```sh
bin/platform rollback records
```

It deploys the newest earlier release that served and was not itself rolled
back from (same digest and configuration revision) through the same
readiness gate. A second rollback goes one step further back.
`no_previous_release` means there is nothing to return to.

## Rotate the database credential

```sh
bin/platform secret rotate records records-db-app
```

It sets a new password on the inactive login member and deploys a
`rotation` release using it. Only when that release serves does the
previous member lose its login. The node then proves that member's old
password is refused (`GET /v1/secrets/records-db-app` shows `retiredLogin`).

## Remove

```sh
bin/platform destroy records
```

See `docs/runbooks/teardown.md`.
