---
title: Local Platform Lifecycle First Release - Plan
type: feat
date: 2026-10-12
topic: local-platform-lifecycle
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# Local Platform Lifecycle First Release - Plan

## Goal Capsule

- **Objective:** From a fresh checkout on this host, a developer can create, validate, deploy, observe, roll back, restore and remove one stateful Go record service through one documented workflow. A bad revision is caught by an alert and recovered by the runbook with a reproducible timeline, and a backup is proven usable by restoring it into an isolated target and checking data and API behavior. Every claim is labelled local; Kubernetes and AWS checks stay visibly pending.
- **Means:** The contracts, test matrix, SLI definitions and restore drill in `Docs/Requirements/CH/Projects/cloud-developer-platform.md` (workspace-relative), milestones 1-3, run on a compose-based local platform instead of `kind`.
- **Product authority:** The requirement docs are read-only and govern. This plan records only the deltas this host forces and the decisions the team lead took autonomously, because the user is unreachable until the track finishes. Milestone 4 (AWS) is pending; milestone 5 (second service) and milestone 6 (serving handoff) are not active scope.
- **Execution profile:** Milestone by milestone (M0, M1, M2, M3, R1), test-first per unit, local commits on `feat/local-lifecycle-release`, every toolchain command through `docker compose run --rm dev`. The host runs only `git`, `make` and `docker compose`. One drill or end-to-end run on the stack at a time (R28).
- **Stop conditions:** Two serious failed attempts at the same exit check stop that milestone with evidence (workspace `CLAUDE.md`). A drill that cannot produce its measured timeline is reported as failed, never as passed. Any need for privileged mode, the Docker socket, host networking or a host install stops the unit and becomes a blocker.
- **Open blockers:** None for the local release. Real Kubernetes deployment is pending on approval for privileged containers (`CH/BLOCKERS.md` B1). AWS checks are pending on an account and credentials (B2). The hosted CI run is pending on a remote (B3).

---

## Product Contract

Product Contract preservation: no scope change. The four questions deferred to planning were resolved (KTD1, KTD6, KTD7, KTD9, KTD11) and the Outstanding Questions section was removed. Document review clarified wording only: R11 names the source doc's deployment record as the release record, and R26 states the three services that keep their images' own non-root users.

### Summary

Build a Go `platform` CLI, a Go record service template, and a compose-based local platform that deploys the service by image digest, keeps the previous release serving when a new one fails, and records every release. Add a deterministic load client, Prometheus/Grafana telemetry with one alert and a no-data alert, an incident drill and a restore drill that each produce a measured report. The Helm chart remains the deployment contract and is rendered and schema-checked from the same release inputs, but it is not installed on a cluster in this release.

### Problem Frame

The source doc asks for one repeatable lifecycle around a stateful service, with evidence that recovery and restore actually work rather than that commands exit zero. Its local path assumes a `kind` cluster. On this host, `kind` and `k3d` need privileged containers, which the workspace rules reserve for user approval, there is no Kubernetes tooling on the host, and no container may mount the Docker socket. There is also no AWS account. The track shares about 3 CPUs and 5 GB with other teams' builds.

So the first release has to prove the lifecycle, incident and restore behavior on a platform that can run unprivileged inside Docker, while keeping the Kubernetes and AWS contracts intact and honestly unexecuted. The risk is a release that quietly swaps the stack or reports a Helm or AWS behavior it never ran.

### Key Decisions

All entries below were decided by team lead (autonomous), because the user is unreachable and asked for recommended defaults. Significant ones are logged in `CH/BLOCKERS.md` (B4).

- **The first release is milestones 1-3 plus a local release step (fresh-checkout run, local CI, release report).** Milestone 4 is recorded as pending, as the source doc allows for a local-only release; milestones 5 and 6 follow in a later plan. Governs R1, R2.
- **The local target is a compose-based local node, not `kind`.** An unprivileged runtime service on the compose network pulls the service image by digest from a local registry and supervises its entrypoint, with readiness gating and release switching. It stands in for the cluster only for the behaviors this release claims. Rejected: `kind`/`k3d` (privileged, user-gated); running the CLI on the host against host Docker (breaks "toolchains run in containers" and puts lifecycle code outside Docker); a kwok control plane plus a home-made kubelet (much more code and memory for no extra claim the release can verify). Governs R10, R12, R13.
- **The Helm chart is still the deployment contract.** Each deploy renders it from the same manifest and digest and validates the output against pinned Kubernetes schemas, and the release record keeps the rendered hash. Installing it on a cluster is pending (B1). Governs R16.
- **Everything the CLI does runs inside the `dev` container; the host only runs `make` and `docker compose`.** Images are built without a Docker daemon and pushed to the local registry, so deploys always reference a digest. Governs R10, R26.
- **Local secrets are references resolved by the local node from a store whose values are generated at bootstrap.** Values never appear in the repo, images, manifests, release records or ordinary logs. AWS Secrets Manager is part of the pending AWS path. Governs R5, R21.
- **Alert evidence comes from Prometheus rule state; reported SLI numbers come from the client's raw attempt log.** No Alertmanager in this release, which keeps the stack inside the budget. Governs R18, R19, R20.
- **The restore target is a separate PostgreSQL instance that exists only during the drill.** The live database is never touched; backup artifacts sit in a retained, inventoried volume outside the repo. Governs R22, R25, R14.
- **Drill parameters are fixed and declared before each run:** a constant valid-request rate of 2 per second, a bad revision that is a distinct image built from the same source with a drill-only build flag, an RTO target of 10 minutes and an RPO target of 5 minutes. They are proposed demo settings, not SLO claims. Governs R20, R24.
- **"CI" means a local Docker job plus a hosted workflow file that is checked but not executed.** There is no remote. Governs R2, R6.
- **Declared-resource policy checks (Terraform) belong to the pending AWS milestone.** This release's policy fixtures are manifest schema and policy fixtures. Governs R6.
- **No host ports are published by default.** Grafana and Prometheus are reachable through an opt-in profile bound to `127.0.0.1`, because other tracks share the host. Governs R26.

### Requirements

**Release scope and labelling**

- R1. Deliver source milestones 1-3 and a local release step, each with exit evidence saved under `docs/evidence/`.
- R2. Every report and status line labels its scope as local; Kubernetes install, AWS and hosted-CI checks appear as pending with the blocker that holds them.

**Contracts and the sample service**

- R3. The service manifest carries the source doc's fields (contract version, service ID, image digest, port, readiness path, resources, configuration references, secret references, telemetry settings).
- R4. Validation rejects unknown fields, missing required fields and unresolvable image or secret references with actionable messages, and an invalid manifest never reaches a deploy.
- R5. Manifests and release records contain secret references only; a plaintext secret value in a manifest is a validation failure.
- R6. A known-good manifest fixture passes and each invalid or policy-violating fixture fails, in CI.
- R7. The record service exposes create and read for synthetic records with a documented schema version, readiness and metrics endpoints; schema changes are explicit ordered steps and the first release uses one schema.
- R8. A write with a known idempotency key and identical canonical request returns the original receipt without a second record; the same key with different content returns a conflict and mutates nothing.
- R9. A write is acknowledged only after the transaction holding both the record and its receipt commits, so a retry after a lost response yields one committed record and the same receipt.

**Local lifecycle**

- R10. `platform create`, `validate`, `deploy --target local`, `status`, `rollback` and `destroy --target local` drive real operations on the local platform and return useful errors.
- R11. Each deploy produces a release record (the source doc's deployment record) with environment, service ID, manifest hash, image digest, release ID, previous release, phase and timestamps.
- R12. A new release receives traffic only after it passes readiness; a release with a bad image, a missing secret or failing readiness is reported as failed while the previous release keeps serving.
- R13. Rollback restores the recorded previous compatible release (same digest and configuration revision).
- R14. Destroy and `make clean` remove owned resources, are safe to rerun after interruption, and report an inventory naming every retained or failed-to-delete object and why it remains.
- R15. A fresh clone runs create, validate, deploy, rollback and destroy without manual edits.
- R16. The Helm chart renders from the same manifest and digest as the local deploy and passes schema validation; the rendered hash is part of the release record.

**Telemetry and incident drill**

- R17. A deterministic synthetic client records every valid attempt, including timeouts and connection failures, with time, operation, outcome and latency; health probes and deliberate invalid requests are counted separately.
- R18. The success and latency SLIs, the 99.9% and 99%/250 ms proposed targets and their 30-day windows follow the source doc; drill reports give their own counts and never claim an SLO was met.
- R19. One alert fires when failures exceed 5% in a five-minute window with at least 100 valid attempts, with its evaluation cadence declared; a separate no-data alert fires when client telemetry is missing or stale.
- R20. `make incident-drill` deploys a bad revision under fixed load, waits for the alert, follows the rollback runbook, and records fault time, first failed request, alert time, recovery action and the end of five consecutive one-minute windows with zero valid-request failures and at least 20 attempts each, plus per-phase counts and latency.
- R21. Database outage and credential rotation produce bounded, observable errors and a recorded recovery.

**Restore drill**

- R22. `make restore-drill` follows the source doc's eight backup and restore steps, restoring into a separate empty database and deploying a test instance of the service against it.
- R23. Verification covers schema version, record identities, sequence state, row count, logical checksum, matching idempotency receipts, an acknowledged-write replay and a new write, before recovery is declared.
- R24. RTO and RPO targets are declared before the drill; the report gives the restore point, measured recovery time, and the acknowledged records missing after restore with their time window.
- R25. A corrupted backup or a wrong schema version fails verification before recovery is declared, and the restore target is removed and inventoried afterwards.

**Environment and evidence**

- R26. All services run under the track caps with the workspace labels and no privileged mode, host network or Docker socket; they run as the host UID except `postgres`, `restore-db` and `grafana`, which run as their images' own non-root users.
- R27. Each report records commit, manifest, image and fixture hashes, tool and image versions, hardware, traffic rate, concurrency, warm-up, observation interval, raw counts, failed operations and repeated-run variation; each claimed condition is proven from inside the run.
- R28. Only one drill or end-to-end run uses the shared stack at a time, and a second one refuses to start.

### Acceptance Examples

- AE1. **Covers R8, R9.** Given a write committed but its response dropped, when the client retries with the same key and body, then one record exists and the same receipt returns; when it retries with the same key and a different body, then it gets a conflict and the record is unchanged.
- AE2. **Covers R4, R6.** Given a manifest with an unknown field or a digest not in the registry, when it is validated or deployed, then the command fails with the field or reference named and no release record is created.
- AE3. **Covers R12, R13.** Given release 2 serving, when release 3 fails readiness, then status shows release 3 failed and release 2 serving, and client requests keep succeeding; when release 3 instead passes readiness but fails requests and rollback runs, then release 2's digest and configuration serve again.
- AE4. **Covers R19.** Given the client stops emitting telemetry, when the no-data window passes, then the no-data alert fires and the failure-ratio alert does not report a healthy value.
- AE5. **Covers R25.** Given a backup artifact with one flipped byte or a manifest naming another schema version, when the restore drill verifies it, then it fails and declares no recovery.
- AE6. **Covers R14.** Given destroy is interrupted midway, when it reruns, then it completes and the inventory lists every remnant and retained backup.

### Scope Boundaries

- Deferred for later: AWS integration (Terraform, state backend, identities, ingress, RDS, Secrets Manager, drift and lock tests); installing the Helm chart on a real cluster; the second sample service; the serving handoff; online backup, PITR and managed snapshot recovery; autoscaling; additional environments and templates.
- Not in this release: Alertmanager or paging; container isolation and enforced per-service CPU and memory limits on the local node (declared resources are recorded and reported as not enforced locally); any claim about long-term availability.

### Dependencies / Assumptions

- Base images, Go modules and tool binaries can be pulled over the network during image builds.
- The host Docker daemon (29.x, Compose v2.32) is shared with other tracks; the track keeps to about 3 CPUs and 5 GB in total.
- The workspace is an NTFS (fuseblk) mount, so executable bits must be set in the git index.

### Sources / Research

- `Docs/Requirements/CH/Projects/cloud-developer-platform.md`, `Docs/Requirements/CH/Github.md` section 1 and `Docs/Requirements/CH/Projects/README.md` (workspace-relative): contracts, test matrix, SLIs, restore drill, release checklist.
- Lessons carried from other tracks (workspace-relative): `KW/agentic-code-reviewer/docs/solutions/build-errors/ntfs-mount-hides-missing-exec-bit.md`, `KW/agentic-code-reviewer/docs/solutions/workflow-issues/evidence-must-prove-what-it-claims.md`, `JH/workflow-management-app/docs/solutions/workflow-issues/one-playwright-runner-at-a-time-on-the-shared-e2e-database.md`, `JH/workflow-management-app/docs/solutions/database-issues/retries-hide-lock-order-deadlocks-in-concurrency-tests.md`.

---

## Planning Contract

### Key Technical Decisions

All KTDs were decided by team lead (autonomous); B4 in `CH/BLOCKERS.md` lists the significant ones. Tool versions are the latest stable releases found on 2026-10-12 and are re-confirmed and pinned by digest or checksum in U1.

**Local node (the stand-in for the cluster)**

- KTD1. **The `node` service is one Go binary that pulls, extracts and supervises releases.** It pulls a release image by digest from the local registry, flattens it into `/var/lib/node/rootfs/<release>/` on its own volume, and execs the image's entrypoint re-rooted into that directory as a child process (no chroot, no namespaces, no root). Extraction skips device and FIFO entries, masks modes to 0o777 without setuid bits, rejects paths that escape the root (`os.Root`), and caps total bytes and file count. Each service has two slots. The node gives each slot a main and an admin port pair on `127.0.0.1` from a fixed range and passes them as `LISTEN_ADDR` and `ADMIN_ADDR`; the service binds only those. The manifest `port` becomes the Helm `containerPort` and is recorded, but it is not used for binding on the local node. A reverse proxy on the compose network (`node:8080` for `records`, `node:8081` for the restore test instance) forwards to whichever slot is serving. The admin API listens on `node:7070` and rejects any call without the admin token from `ops-secrets` (KTD9). It re-runs manifest validation (strict decoding, digest form, secret-reference pattern, inline-secret policy) on every deploy request instead of trusting the CLI. Declared CPU and memory go into the release record and status as `declared`; locally only `GOMEMLIMIT` and `GOMAXPROCS` are set from them, and status reports them `not enforced (local node)`. Release processes share the node's UID, so they could read the node's secret store; status, ADR 0002 and the release report label credential separation `not isolated (local node)`. Covers R10, R12; Scope Boundaries.
- KTD2. **Releases move through an explicit state machine, and the record is written before traffic moves.** Phases: `pending → pulling → starting → probing → switching → serving`, and terminal `failed(reason)`, `superseded`, `rolled-back`. `failed` reasons are fixed codes: `image_pull`, `secret_missing`, `start_exit`, `readiness_timeout`, `node_restart`. Helm render and schema failures never reach the node (KTD8). The `switching` step writes the record (temp file, fsync, rename) and then flips the proxy. On boot the node trusts the record: it relaunches the release recorded as `serving` and answers on the proxy only after it passes readiness, and it marks any non-terminal release `failed(node_restart)`. After the switch the node keeps probing for status, but it never removes the only serving release from the proxy. Covers R11, R12.
- KTD3. **Lifecycle calls are asynchronous operations, serialized per service on the node.** `deploy`, `rollback` and `destroy` return an operation ID at once. The CLI polls until a terminal phase or its own timeout (default 180 s), and stopping the CLI does not cancel the operation. A second mutating call for the same service while one is running gets `409 operation_in_progress` with the holder's operation ID; `status` never takes the lock. A deploy whose manifest hash, digest and current secret versions all equal the serving release's is a no-op that returns the existing release ID. A rotation always creates a new release (`kind: rotation`, `source: rN`) through the readiness gate (KTD9). Release IDs are per-service monotonic integers (`records/r7`). Covers R10, R11.
- KTD4. **Rollback targets the newest release that reached `serving` and was not itself rolled back from.** A rollback creates a new release record (`kind: rollback`, `source: rN`) that goes through the same readiness gate. The release it leaves becomes `rolled-back` and is never a rollback target again, so a second rollback goes one step further back instead of returning to the bad release. With no eligible target, rollback fails with `no_previous_release`. A configuration revision is the hash of the non-secret configuration plus the secret references; secret values are always the current version (KTD9). Destroy and registry cleanup never delete the digest of the current rollback target while the service exists. Covers R13.
- KTD5. **A run lease on the node makes one drill or end-to-end run exclusive.** `make demo`, `incident-drill`, `restore-drill`, `fault-drill`, the end-to-end part of `make ci` and `make clean` first check on the host that no other container from this repo's drill set is running (`docker ps` by label), then acquire the node lease (run ID, owner, 15 s heartbeat, 60 s expiry, stale takeover logged). While a lease is held, `deploy`, `rollback` and `destroy` refuse unless they carry the holder's run ID. Each run writes its output to files and is read after it exits (JH lesson on single runners). A drill runs as one detached `dev` driver process (`docker compose run -d`) that holds the lease heartbeat, the run ID and every timed clock for the whole run. Steps only the host can do (start or remove `restore-db`, stop or start `postgres`) are requested by the driver as a request file under `runs/<run-id>/host/`; the Makefile's wait loop performs the step and writes a done file with a UTC timestamp, which the report uses as that step's time. Covers R28.

**Images, registry and the Helm contract**

- KTD6. **Service images are built daemonless with `ko` in `dev` and pushed to `registry:5000/ch/...`.** `ko` 0.19.x uses `--insecure-registry` because the registry speaks plain HTTP on a compose hostname. The base image (`gcr.io/distroless/static-debian12:nonroot`, pinned by digest) is mirrored into the local registry once with `crane copy`, so later builds and pulls stay local. Builds use `CGO_ENABLED=0`, `-trimpath`, a fixed `SOURCE_DATE_EPOCH` and no build-time stamps, and `--image-refs` captures the digest, so the same commit gives the same digest (checked in U2). The incident drill's bad revision is a separate `ko` build ID compiled with `-tags drillbad`, so it is a different digest from the same source. The `node`, `loadgen` and `dev` images are ordinary Dockerfile targets built by `docker compose build` on the host, because compose needs them at `up`. Covers R10, R20.
- KTD7. **The registry is CNCF Distribution 3.x (`registry:3`), unauthenticated HTTP, delete enabled, data on a labelled volume.** Destroy deletes the manifests it owns by digest. Blob garbage collection is not run in this release (it needs the registry read-only); the destroy inventory reports the blob storage as retained, and `make clean` removes it with the registry volume (`owned-removed`). Covers R14.
- KTD8. **The Helm chart lives in `deploy/helm/records-service` and is checked on every deploy with Helm 4.3.x and kubeconform 0.8.x.** `platform deploy` renders the chart with `helm template` from the manifest and digest. It validates the output in strict mode against Kubernetes 1.34 JSON schemas vendored in `deploy/helm/schemas/` with a checksum file, so validation works offline. A render or schema failure is a CLI input failure: exit 2, no node request and no release record. The rendered output's SHA-256 goes into the release record. Covers R16.

**Secrets and the database**

- KTD9. **Generated credentials live in three volumes with listed mounts; `dev` gets only operator credentials.**
  1. A one-shot `secrets-init` compose service (the `dev` image running `go run ./cmd/secretsinit`, available from U1) runs first in `make up` and generates every value with `crypto/rand`. It writes into `bootstrap-secrets` (the live PostgreSQL superuser password; mounted by `postgres` through `POSTGRES_PASSWORD_FILE` and by `node`), `node-secrets` (the application credentials; mounted only by `node`) and `ops-secrets` (the `platform_ops` password, the `restore-db` superuser password and the node admin token; mounted read-only by `dev`, by `restore-db` for its password file, and by `node`). Existing values are never overwritten.
  2. A `postgres` init script (`deploy/compose/postgres-init/`) creates `platform_ops` with `CREATEDB` and `pg_read_all_data`. `dev` uses it for the integration tests, `pg_dump` and the source-side checksum, and uses the `restore-db` superuser for `pg_restore` and the target-side checksum. `dev` never receives the application, owner or live superuser credentials.
  3. The node creates the application roles and database on first use: `records_owner` owns the schema and runs migrations; `records_app` is a `NOLOGIN` group role with DML on the application tables only, with two login members `records_app_a` and `records_app_b`, one active at a time.
  4. Passwords reach PostgreSQL only as SCRAM-SHA-256 verifiers computed by the node, so a failed `CREATE` or `ALTER ROLE` cannot log the plaintext.
  5. `validate` asks the node whether a reference exists and gets its current version, never its value. At start the node writes the release's app credential into a file under the release directory and passes its path in an environment variable. The owner credential is written only for the `migrate` subprocess, into a directory outside the release root that is deleted when `migrate` exits. Values never go into environment variables, logs or records.
  6. Rotation (`platform secret rotate records-db-app`) sets a new password on the inactive login member and deploys a `kind: rotation` release with it through the readiness gate (KTD2, KTD3). Only when that release is `serving` does the previously active member become `NOLOGIN` with a random password and its version get recorded as retired. If the rotation release fails, rotation stops and the active member is unchanged.

  Covers R5, R21.
- KTD10. **Record data and idempotency use two tables and one unique key, in a single transaction.** `records` has a `bigint` identity ID, the synthetic payload as `jsonb`, `schema_version` and `created_at`. `receipts` has the idempotency key as primary key, the request hash, the record ID, the stored response and `created_at`. A write inserts the record, then inserts the receipt with `ON CONFLICT DO NOTHING`. When the receipt insert reports a conflict, the transaction rolls back (discarding the new record) and the stored receipt is read. If its hash matches, the original response is returned; if not, `409 idempotency_conflict` is returned. The unique index is the only lock a write takes, so there is no second lock to order (JH lock-order lesson). The request hash is SHA-256 over method, path and the body in canonical JSON (sorted keys, no insignificant whitespace, UTF-8). A POST without an `Idempotency-Key` header is a `400` and counts as an invalid request. Migrations are ordered SQL files embedded in the binary and run by the `migrate` subcommand under `records_owner`; the node runs it as a pre-start step of each release. Readiness (`/readyz`) checks a DB ping within 1 s and that the schema version matches the binary's. Covers R7, R8, R9.

**Load, telemetry and drills**

- KTD11. **The load client is open-loop: a fixed 2 valid attempts per second, whatever the latency.** Concurrency is capped at 8, the timeout is 2 s, and there are no retries. Odd ticks create a record with key `<run-id>-<seq>`; even ticks read a random previously acknowledged ID (a create while none exists). One deliberately invalid request (no idempotency key) every 30 s is counted as `invalid` and excluded from the SLI. Every attempt is one JSONL line in `runs/<run-id>/attempts.jsonl` on the `runs` volume with `start_ts`, `end_ts` (RFC 3339 UTC, ms), op, key, HTTP status, outcome class (`ok`, `http_error`, `timeout`, `conn_error`, `invalid`), latency and record ID. Pause, resume and phase markers are events in the same file. The client's control API (`loadgen:7071`) starts a run under a run ID, pauses, resumes and stops it. Metrics: counters per outcome, a latency histogram with a 0.25 s bucket, and a last-attempt timestamp gauge, all initialised to zero at start. Covers R17.
- KTD12. **Prometheus scrapes every 5 s and evaluates every 15 s; both alerts are unit-tested with `promtool test rules`.** The failure alert is: valid failures over valid attempts in the last 5 minutes is above 0.05, and there were at least 100 valid attempts in that window, `for: 1m`. The no-data alert fires when the client's last-attempt timestamp is older than 60 s or the series is absent for 1 minute, `for: 1m`. When there is no data, the failure ratio produces no series (never 0), which is AE4's check. Prometheus keeps its data on a volume, and a drill records `process_start_time_seconds` at start and end; if it changed, the run is invalid. Alert time in reports is the first poll of `/api/v1/alerts` (every 5 s) that shows `firing`, reported next to the rule's `activeAt`. Grafana gets a provisioned dashboard (SLI panels, phases, alert state), anonymous Viewer access, and no login form or basic auth, so it has no default admin login on the `ports` profile; `check-compose.sh` asserts those settings. Covers R18, R19.
- KTD13. **`platform report` builds each drill report from raw sources and checks itself.** Clock authority: fault time is the node's `switching` timestamp for the bad release; first failed request is the earliest `start_ts` of a non-`ok` valid attempt after it; alert time per KTD12; recovery action is the rollback release's `switching` timestamp. All containers share the host kernel clock, and durations inside one process use monotonic time. Recovery windows are consecutive 60 s windows starting at the rollback switch; a window with a valid failure or fewer than 20 attempts resets the count; five clean windows in a row complete recovery, and 15 minutes without them fails the drill. The report cross-checks JSONL counts against the Prometheus counters for the same interval and flags a mismatch above 1%. Covers R18, R20, R27.
- KTD14. **The restore drill runs its negative cases first, then the timed restore.** Order:
  1. The corrupted copy (one flipped byte) and the wrong-schema manifest each fail verification as separate sub-runs, before any recovery is declared, and outside the RTO clock.
  2. The loadgen pauses first, then the service's write gate closes (writes get 503), then the drill waits for the in-flight write counter to reach 0 within 10 s (abort otherwise).
  3. The drill records the boundary: maximum acknowledged ID, row counts and the logical checksum, which is SHA-256 over records and receipts streamed in ID order in canonical form, computed the same way on source and target.
  4. `pg_dump -Fc` takes the backup; the drill writes the artifact checksum and the backup manifest; the gate opens and the loadgen resumes.
  5. The simulated failure is declared 60 s after resume, so about 60 acknowledged writes (one create per second) fall after the restore point.
  6. The driver requests `restore-db` from the host (KTD5). The node creates `records_owner` and the `records_app` roles on it with the current secret versions (the same setup as KTD9 step 3), because `pg_dump` does not carry roles. `pg_restore --exit-on-error --single-transaction` then loads the artifact, with ownership and grants preserved, into an empty database created from `template0`. The node deploys service ID `records-restore` against it on `node:8081`, connecting as the active `records_app` member. All of this is inside the RTO clock and in the restore runbook.
  7. Verification (R23) runs, including replaying an acknowledged write with its original key and expecting the original receipt.
  8. RTO runs from the declared failure to the end of verification. RPO is measured from the restore point to the declared failure, with the missing acknowledged IDs listed.
  9. `records-restore` and `restore-db` are removed and inventoried.

  The pause stays under 30 s, so the no-data alert is not expected to fire; if it does, the report records it. Covers R22, R23, R24, R25.
- KTD15. **Backups live on an external volume that `make clean` keeps.** `ch-cloud-developer-platform-backups` is created by `make` with the repo labels and mounted only into `dev` at `/backups`. `make clean` removes the compose project's volumes and reports the backup volume as retained, with `make purge-backups` as its removal command. The inventory combines the node's view (releases, slots, rootfs directories, secrets, registry manifests) with a host-side listing of labelled containers, volumes and networks that `make` writes to a file, since `dev` cannot see Docker. `make clean` saves the node's inventory to the repo's `runs/` output directory before `docker compose down -v`, and afterwards merges it with the host listing by running the built `dev` image through `docker run --rm --network none` with only the repo bind-mounted, so the merge recreates no volume or network. Destroy records a per-resource phase so a rerun continues where it stopped. Covers R14.

**Environment, tooling and evidence**

- KTD16. **Compose project `ch-cloud-developer-platform` holds the whole stack within 3 CPUs and about 4.5 GB.** Caps (each service's `memswap_limit` equals its `mem_limit`, so swap adds nothing; see the M1 carry-in): `dev` 1.25 CPU and 2 GB; `node` 0.5 CPU and 640 MB; `postgres` 0.4 and 512 MB; `restore-db` 0.2 and 256 MB (profile `restore`); `registry` 0.1 and 128 MB; `loadgen` 0.1 and 128 MB; `prometheus` 0.25 and 384 MB; `grafana` 0.2 and 384 MB; `secrets-init` (one-shot) 0.1 and 64 MB. The memory caps of all nine services sum to 4,544 MB (about 4.4 GiB), including the not-yet-built `node`, `loadgen` and `restore-db`; `restore-db` runs only during the restore drill, and `dev` only during `docker compose run`. Changed in M1 by the team lead (autonomous): Grafana went from 256 MB to 384 MB because, once swap was capped, its `memory.events` showed `max` 1123 at startup (M1 evidence, `docs/evidence/m1.md`), the same finding DC recorded in `DC/streaming-reference-platform/docs/solutions/performance-issues/docker-default-swap-hides-memory-limit-breaches.md` (workspace-relative). See `CH/BLOCKERS.md` B5. Named volumes include `bootstrap-secrets`, `node-secrets` and `ops-secrets` with the mounts listed in KTD9, and `check-compose.sh` asserts that `dev` mounts only `ops-secrets` of the three, read-only. Every service, volume and network carries `jobs.team: ch` and `jobs.repo: cloud-developer-platform`. Every service runs as `${UID:-1000}:${GID:-1000}` except `postgres`, `restore-db` and `grafana`, whose images manage their own non-root users (`postgres` is pinned to its image's `postgres` user). No service is privileged, uses host networking, or mounts the Docker socket. Only the repo is bind-mounted, into `dev`. No host ports by default; profile `ports` publishes Grafana and Prometheus on `127.0.0.1`. `scripts/check-compose.sh` asserts all of this with `docker inspect` (KW pattern). Covers R26.
- KTD17. **`dev` is `golang:1.27.x` on Debian trixie, pinned by digest, and the database is PostgreSQL 17.** Debian trixie ships `postgresql-client-17`, and `pg_dump` must be the same major as the server or newer, so PG 17 avoids an extra apt repository (PG 17 is supported until 2029-11). If no trixie tag exists for the pinned Go release, U1 uses bookworm plus the PGDG repository and records why. Tools added with pinned versions and checksums: `ko`, `crane`, `helm`, `kubeconform`, `promtool`, `golangci-lint` 2.x, `actionlint`. Go modules: `pgx/v5`, `go-containerregistry`, `prometheus/client_golang`, and a YAML parser that can reject unknown fields. Covers R26.
- KTD18. **The CLI runs only inside `dev`; `make` is the host entry point.** `bin/platform` is a small POSIX script that runs `docker compose run --rm dev platform "$@"`. Every script in `bin/` and `scripts/` is committed with its exec bit set in the git index and checked with `git ls-files -s` (KW NTFS lesson). Covers R10, R26.
- KTD19. **Evidence proves its own conditions.** Each `docs/evidence/<milestone>.md` names the commit, shows a clean tree (`git status --porcelain` empty), and includes `check-compose.sh` output for caps, user, labels, privilege and socket. Each drill keeps its report and digests under `docs/evidence/runs/<run-id>/`, with raw JSONL compressed when it is over 1 MB. A fresh-clone run first runs `make down` on the main project (keeping volumes), refuses to start while any `jobs.repo: cloud-developer-platform` container runs, clones to a scratch directory under the compose project `ch-cdp-fresh`, and proves it with `git rev-parse`, the project label on its containers, and a listing showing only that project was up (KW evidence lesson). Covers R15, R27.
- KTD20. **CI is `make ci` on this host; `.github/workflows/ci.yml` mirrors it and is only checked by `actionlint`.** There is no remote, so the hosted run is pending (B3). Covers R6.

### Implementation Decisions

Decisions made during implementation that the KTDs above did not fix. Each one is labelled with who made it. Where an entry refines a KTD, the KTD still governs and the entry records how it was carried out. Implementers add new entries here or in `docs/decisions/` (see Process Notes).

**M0 (U1, U2), implementer (autonomous), commits c23f103 to 378a560**

| ID | Decision | Reason | Refines |
|---|---|---|---|
| ID1 | `postgres`, `registry` and `prometheus` get thin Dockerfile targets on their pinned upstream images (`Dockerfile`, targets `postgres`, `registry`, `prometheus`) | Only `dev` may bind-mount the repo, so the postgres init script is copied into the image. The registry and Prometheus data directories are re-owned so a fresh named volume is writable by the host UID | KTD16 |
| ID2 | `secrets-init` runs a binary built into the `dev` image (stage `secretsinit-build`), not `go run` | No compiler or module download at `make up`. Cost: changing `cmd/secretsinit` needs `make build` | KTD9 step 1 |
| ID3 | `secrets-init` writes `platform_ops` to `bootstrap-secrets` only as a SCRAM-SHA-256 verifier (`cmd/secretsinit/main.go`, `scramVerifier`); the init script sets that verifier as the password | PostgreSQL never receives the plaintext, so it cannot appear in a postgres log. The plaintext exists only in `ops-secrets` | KTD9 steps 2 and 4 |
| ID4 | Secret files are 0640 and the secret directories 0750, owned by the host UID and GID. `postgres` (uid 999) joins the host GID through `group_add` so it can read its password file | The narrowest mode that lets `postgres` read its file without making any secret world-readable | KTD9 step 1, KTD16 |
| ID5 | The init script creates `platform_canary`, a table owned by the superuser with one row (`deploy/compose/postgres-init/10-platform-ops.sh`) | Gives the integration test a concrete table that `platform_ops` must fail to write (42501, row count unchanged), so "cannot write a table it does not own" is proven rather than assumed | U1 test scenario |
| ID6 | `dev` is in the `tools` compose profile, so `make up` does not start it; it is used through `docker compose run --rm dev` | A long-running idle toolchain container would hold 1.25 CPU and 2 GB of caps for nothing | KTD16, KTD18 |
| ID7 | Opt-in host ports come from an override file, `compose.ports.yaml` (`make ports`, 127.0.0.1 only), not a `ports` profile | A compose profile can include or exclude services but cannot add `ports` to a service that is otherwise always present | KTD16 |
| ID8 | `records-drillbad` is selected in `scripts/ko-build.sh` (adds `-tags=drillbad` to `GOFLAGS`, own repo), not as a second `.ko.yaml` entry | ko keys build configs by main package, so a second entry for the same package silently replaces the first (`docs/solutions/build-errors/ko-images-absolute-paths-config-keys-and-digest-inputs.md`). The script route builds the same image as a `.ko.yaml` entry carrying `-tags=drillbad` in `flags`: both give `sha256:91edbf48…` (`docs/evidence/m0/16-id8-drillbad-config-equivalence.txt`, commit d32ec9c) | KTD6 |
| ID9 | `scripts/ko-build.sh` sets both `SOURCE_DATE_EPOCH` and `KO_DATA_DATE_EPOCH` to the commit time | Both feed the digest; digests are comparable only between builds made through the script (same learning doc) | KTD6 |
| ID10 | Go module path `ch.local/cloud-developer-platform` | No remote exists (B3), so a hosting-style path would claim a location that does not exist; `.local` cannot collide with a real module | none |
| ID11 | `restore-db` is not defined in compose until U13 | Nothing before the restore drill uses it, and U13 owns its file list | KTD16, U13 |
| ID12 | golangci-lint's errcheck excludes `(*os.File).Close` and `fmt.Fprint`/`Fprintf`/`Fprintln` (`.golangci.yml`). Amended after the M0 review (team lead): `os.Remove` is no longer exempt; an ignored removal error takes an explicit `_ =` | Best-effort closes and CLI output. A close whose error matters (a file just written) is checked explicitly where the write happens. Removal errors must surface, because M2 destroy reports what it failed to delete | none |

**M0 review fixes, commit "fix: M0 review findings"**

| ID | Decision | Who | Reason | Refines |
|---|---|---|---|---|
| ID13 | `platform_ops` gets no `pg_read_all_data`. It keeps `CREATEDB` and receives read access table by table: `SELECT` on `platform_canary` now, and from U6 the node's role setup grants it `USAGE` on the records schema, `SELECT` on its tables and `ALTER DEFAULT PRIVILEGES ... GRANT SELECT` for tables `records_owner` creates later. `pg_dump` of the records database must keep working with those grants (checked in U13). A test asserts `SELECT FROM pg_authid` fails with 42501 | team lead (review decision) | `pg_read_all_data` also covers system catalogs, so `platform_ops` could read every role's SCRAM verifier in `pg_authid`, against KTD9 step 2's credential separation | KTD9 steps 2 and 3 |
| ID14 | PostgreSQL's `PGDATA` is the subdirectory `pgdata` of the `pg-data` volume. `secrets-init` mounts `pg-data` read-only at `/pgdata` and treats an existing `/pgdata/pgdata` as an initialised cluster. It then refuses to generate `bootstrap/postgres-superuser` or `ops/platform-ops`, and points to `docker compose --profile '*' down -v`. When `bootstrap/platform-ops.scram` exists it is verified against `ops/platform-ops`, and a mismatch or a verifier without its password is refused | implementer (autonomous), from review findings | A lost credential would otherwise be regenerated silently and never reach PostgreSQL, which keeps the old value. `PG_VERSION` sits inside the 0700 cluster directory, which only uid 999 can search, so the directory's existence is the signal; the entrypoint creates it right before `initdb`, so a failed `initdb` errs towards refusing | KTD9 step 1 |
| ID15 | `secretsinit` requires each secret directory and `/pgdata` to be a separate mount (device number differs from the parent's) | implementer (autonomous), from review findings | The dev image pre-creates the mount points, so a volume dropped from compose would leave a plain directory and the values would vanish with the container | KTD9 step 1 |
| ID16 | The init script reads the verifier into a variable, refuses an empty one, and hands it to `psql` through the environment (`\getenv`), not argv | implementer (autonomous), from review findings | An empty file would create a role with no usable password; argv is readable by every process in the container, the environment only by the same uid | KTD9 step 4, ID3 |
| ID17 | `scripts/ko-build.sh` tags a build from a modified tree `<commit>-dirty`; it does not refuse | implementer (autonomous), from review findings | Development builds from a dirty tree stay possible, but never land under the clean commit's tag. Evidence runs record the tree state themselves | KTD6, ID9 |
| ID18 | `check-compose.sh` keeps one row per service (profile, how to start it, caps, user, observed uid, mounts) and enumerates services with `--profile '*'`. It allowlists the rendered config's keys (services: `build command cpus depends_on environment group_add healthcheck image init labels mem_limit networks profiles user volumes working_dir`; volumes and networks: `labels name`), compares privilege-related inspect fields, requires every project volume to be `local` with no options, sums the caps of all running `jobs.team=ch` containers against 3 CPUs and 5 GiB, and checks `compose.ports.yaml` statically from `docker compose config` (only Grafana 3000 and Prometheus 9090, both on 127.0.0.1) | implementer (autonomous), from review findings and the workspace rule on judging the stack in total | Starting the ports override would collide with other tracks' host ports, so that pass reads the merged config. A new key or service needs a reviewed change to the script | KTD16 |
| ID19 | `scripts/check-compose-negctl.sh` runs check-compose once per `tests/fixtures/compose/negative-*.yaml` in project `ch-cdp-negctl`, refuses while the main stack runs, asserts exit 1 and that the FAIL lines are exactly the fixture's `# expect-fail:` patterns, keeps raw output, and checks no container, volume, network or image of that project is left | implementer (autonomous), from review findings | Each check-compose rule gets a rendered negative control. Running both stacks at once would exceed the track budget | KTD16, KTD19 |
| ID20 | Grafana's admin password is not provisioned from `secrets-init` | implementer (autonomous) | Optional in the review. The login form and basic auth are disabled and check-compose proves `admin:admin` is refused, so the default password is unusable. Revisit if Grafana's API is ever used with credentials | KTD12 |

**M1 (carry-in, U3-U5), implementer (autonomous) unless noted**

| ID | Decision | Reason | Refines |
|---|---|---|---|
| ID21 | `check-compose.sh` reads `memory.events` with `docker exec <container> cat /sys/fs/cgroup/memory.events` (a one-shot container that has exited reports `-`) and fails when it cannot be read. Amended after the M1 review (team lead decision): it fails on `oom` > 0, `oom_kill` > 0, `State.OOMKilled` (set for any OOM kill in the container on cgroup v2) and `RestartCount` > 0 (a restart resets the counters), none of which can be waived, and on `max` > 0 unless the service has a waiver. Amended again in M2 (team lead decision): a waiver line is `service\|cap bytes\|image\|measured anon\|reason\|retire when`; it applies only while the container has that cap and image (otherwise it lapses and `max` > 0 fails), and for a waived service check-compose always reads `memory.stat` `anon` and fails above 80% of the cap. Grafana's waiver: cap 402653184, `grafana/grafana:13.2.3@sha256:b28bae15…`, measured over 5 minutes after a forced recreate on 2026-10-12, first with the commands typed inline (`max` 17131 within the first minute, then held; `anon` 187-231 MiB, 49-60% of the cap; `oom=0`; the figures in the waiver line), then with the committed `scripts/sample-memory.sh` (`docs/evidence/m2/16-sample-memory-grafana.txt`: `max` 22218, then held; `anon` 181-227 MiB, 47-59%; `oom=0`); it retires when a fresh start keeps `max` at 0 over an hour. Negative control: `negative-waiver-anon-bound` | Inside the container the cgroup v2 namespace shows the container's own cgroup, so no host path or cgroup driver assumption is needed. OOM means a process died at the cap; reaching the cap is page-cache reclaim, safe only while anonymous memory stays well under the cap, which the bound makes a checked condition instead of a stated one. Matches DC and the workspace rule | M1 carry-in, KTD16 |
| ID22 | The manifest layout is `contractVersion`, `serviceId`, `image`, `port`, `readinessPath`, `resources.{requests,limits}.{cpu,memory}`, optional `env` (configuration) and `secretRefs` (`NAME: secret://<name>`, delivered as a file path in `NAME`), and `telemetry.metricsPath`. It is parsed with `go.yaml.in/yaml/v3` v3.0.5 as a node tree and compared with the Go types before decoding: no aliases, merge keys, custom tags, duplicate keys or implicit type changes. Full rules and codes: `docs/decisions/0001-service-manifest-v1.md` | One explicit field per source-doc item maps 1:1 to Helm values (U8). `go.yaml.in/yaml/v3` is the maintained successor of the archived `gopkg.in/yaml.v3`; its decoder alone cannot report unknown-field paths, so the node walk does | KTD17, U3 |
| ID23 | In M1, "no deployment is attempted" is proven as "no call leaves the process": references are checked only after every parse, schema and policy check passes, and the fixture table asserts the resolver is never called for those failures. The deploy-path assertion (the node receives no request) belongs to U7 | `deploy` does not exist before U7; the resolver is the only outward path in M1 | U3, U7 |
| ID24 | The CLI asks the node `GET /v1/secrets/<name>` with `Authorization: Bearer <node admin token>`; 200 means it exists (the body may carry the version, never the value), 404 means it does not, anything else is `node_unreachable`. `platform validate` exits 0 (one success line), 2 (invalid manifest) or 3 (reference not checkable) | Fixes the contract U6 implements on the node side; exit codes follow U7's list | KTD1, KTD9 step 5, U7 |
| ID25 | The template manifest (`templates/go-records/service.yaml`) carries a placeholder all-zero digest that `platform build` replaces (U7); its reference check fails with `image_not_found` until then. It sets `DATABASE_HOST`, `DATABASE_PORT`, `DATABASE_NAME` and `secretRefs.DATABASE_PASSWORD_FILE`; the node sets `LISTEN_ADDR`, `ADMIN_ADDR` and `DATABASE_USER` (the active login member) | U4 requires the template manifest to pass U3, and the contract requires a digest; the user name changes with rotation, so it cannot live in the manifest | U4, U7, KTD1, KTD9 |
| ID26 | Record API details: `Idempotency-Key` is 1-128 of `A-Za-z0-9._:-`; the body is at most 64 KiB and must be a JSON object; canonical JSON accepts only integers within ±(2^53-1), no duplicate keys, unpaired surrogates or `\u0000`; the receipt stores the exact response bytes (`bytea`), and a replay returns them with `201` and `Idempotent-Replay: true`. Store errors map to `503 database_unavailable` with `Retry-After` or `500 internal_error`, never with the error text; after the M1 review every store error goes through one classifier: an error that is not a PostgreSQL error (network, closed connection, deadline) and SQLSTATE classes 08 and 57 mean unavailable. Handlers give the store 5 s (create) and 2 s (read); the commit and the deferred rollback run on a context detached from the request, each bounded to 5 s, so a client leaving mid-commit cannot race the outcome; a write that reaches its deadline (in practice, waiting on another transaction holding the same idempotency key) answers `503 write_timeout` with `Retry-After`, not `database_unavailable` (M2 review P3); servers set read, write and idle timeouts; unknown paths and wrong methods answer JSON 404/405. The pool connects lazily, so the service starts and reports `/readyz` 503 while PostgreSQL is down | Untrusted JSON rule (CLAUDE.md); jsonb cannot hold `\u0000`; a replay must be byte-identical to the original answer (R8, AE1); the outage drill (U14) needs bounded 503s rather than crashes | KTD10, U4, U14 |
| ID27 | The drill fault is per server instance (`faults.Injector`), counting valid creates and reads; requests rejected by validation do not count | Tests stay independent, and the drill's "every fourth valid request" is exact per process | KTD6, U4 |
| ID28 | Migrations create tables only; they grant nothing. The node's role setup (U6) runs `ALTER DEFAULT PRIVILEGES FOR ROLE records_owner` granting `records_app` `SELECT, INSERT` on tables and `USAGE, SELECT` on sequences (and `platform_ops` `SELECT` on tables and sequences, ID13) before it runs `migrate` | The roles do not exist in the per-test databases, so grants inside migrations would fail there; default privileges keep later migrations covered without editing grants | KTD9 step 3, U6 |
| ID29 | U5's "failure between the record insert and the receipt insert" is injected by a trigger created only in the test database: `BEFORE INSERT ON receipts` for keys `inject-fail-%`, which first checks the record row exists in the same transaction and then raises. The production store has no test hook | The real write path is exercised end to end, the trigger proves the record insert had happened, and no fault switch ships in the binary | U5 |

**M1 review fixes, commit "fix: M1 review findings"**

| ID | Decision | Who | Reason | Refines |
|---|---|---|---|---|
| ID30 | No validation message carries a value from the manifest: messages name the path and the rule; the YAML decoder's and the resolvers' own error text is replaced by fixed messages; `TestNoProblemEchoesAValue` plants a canary in every field and code path. `Problem.String` escapes every C* and Z* character (and invalid UTF-8) in path, message and hint as `\u{XXXX}` | team lead (review) | A misplaced value can be a credential (secretRefs plaintext, credentials in an image URL), and keys reach the terminal through the path | ID22, CLAUDE.md untrusted text |
| ID31 | YAML strictness: every key is a plain `!!str` scalar (no alias, merge key or tag); no node carries an explicit tag, and resolved tags must be YAML core tags; integers must be plain decimal (`^(0\|[1-9][0-9]*)$`, no quotes or tag), so YAML 1.1 octal, hex and underscore forms are refused; a second document is refused | team lead (review) | A reader must see what the platform reads: `017620` or a `!!binary` key would otherwise change values silently | ID22 |
| ID32 | Go RE2 in `internal/contracts` is the authority for every validation pattern; the JSON Schema copies them for editors and says so. All patterns are `^...$` anchored and `TestPatternsRefuseAdversarialCorpus` checks each against line breaks, NUL, U+0085, U+2028/9, tab and space before, inside and after a valid value | implementer (autonomous), from review | CLAUDE.md: regex anchors differ by engine | ID22 |
| ID33 | check-compose also compares `HostConfig.GroupAdd` per service, allowlists `build` sub-keys (`args context dockerfile labels target`), and fails when a service cannot be inspected, when fewer services are inspected than listed, or when no running track container is found. `check-compose-negctl.sh` uses a project name unique to its run, checks the fixtures on disk against a pinned list, and runs 15 controls | implementer (autonomous), from review | Build options run with the daemon's privileges; a check that inspects nothing must not pass | ID18, ID19 |
| ID34 | No client in the platform retries a request on its own. U10's load client and U6's reverse proxy use transports with keep-alives disabled or with `GetBody` cleared, and each of those units adds a test that drops the connection after the server answered and asserts the server saw the request exactly once | team lead (review) | Go's transport replays requests carrying `Idempotency-Key` on a failed reused connection, which would hide lost responses from the SLI and the drills (`docs/solutions/`) | U6, U10 |
| ID35 | Because a commit is detached from its request (ID26), a write can commit after its client gave up. The restore drill therefore takes its boundary (maximum acknowledged ID, counts, checksum) from the database after the drain, not from the load client's acknowledgements | implementer (autonomous), from review | The client's view can lag the database by writes it never saw acknowledged | KTD14, U13 |

**M2 (U6-U9), implementer (autonomous)**

| ID | Decision | Reason | Refines |
|---|---|---|---|
| ID36 | The node re-validates every deploy with schema and policy checks only (`contracts.Check`); whether the image and secrets exist is part of the deploy, where a missing one becomes a recorded failed release (`secret_missing` before any process, `image_pull`). The CLI runs the full validation, references included, before it calls the node | KTD2's failure reasons must be reachable and recorded; validating references on the node would turn them into 400s with no release record | KTD1, KTD2, U3 |
| ID37 | Manifest hash: SHA-256 of the JSON encoding of the parsed manifest (sorted keys), so comments and YAML formatting do not count. Configuration revision: SHA-256 of `{env, secretRefs}` | KTD3's no-op check and KTD4's "same digest and configuration" compare content, not text | KTD3, KTD4 |
| ID38 | A rollback target is the newest release that reached `serving`, is not the serving content, and whose content (digest and configuration revision) no rolled-back release has; so a second rollback goes one step further back and never returns to content that was rolled back from | KTD4's rule stated on content, since a rollback release copies its target's content | KTD4 |
| ID39 | Release images must have one static ELF entrypoint; extraction goes through `os.Root`, writes permission bits only, skips devices, FIFOs, symlinks and hard links, and stops at 512 MiB or 20 000 files | Without a chroot, links and interpreters would resolve on the node's filesystem | KTD1 |
| ID40 | Database objects derive from the service ID: database `<db>` (dashes become underscores) owned by `<db>_owner`, group `<db>_app`, members `<db>_app_a` (LOGIN) and `<db>_app_b` (NOLOGIN until a rotation). Release images implement `migrate`; the node runs it when the manifest references `secret://<service>-db-app`. The node records the objects it created and drops only those | One naming rule for every created service; "delete only what you provably created" | KTD9, KTD10 |
| ID41 | Slot ports are on 127.0.0.1: `NODE_SLOT_BASE` (20000) + 10 × the service's position in `NODE_SERVICES`, +2 for slot b, admin port +1. The node runs only the services in `NODE_SERVICES` (`records=8080`, `records-restore=8081`) and refuses others with `unknown_service` | Fixed ports avoid conflicts between the two slots and the restore instance (U6 test) | KTD1 |
| ID42 | The node image is `debian:trixie-slim` (pinned digest) with the node binary; its health check is `node healthcheck` | check-compose reads `memory.events` with `cat`, which a distroless image lacks | KTD16, ID21 |
| ID43 | Node API: `POST /v1/services/{id}/deploy|rollback|destroy`, `POST /v1/services/{id}/rotate/{secret}`, `GET /v1/services/{id}`, `GET /v1/operations/{id}`, `GET /v1/secrets/{name}`, `GET /v1/inventory`, `POST|DELETE /v1/lease`, `POST /v1/lease/heartbeat`; unauthenticated `GET /healthz` and `/metrics`. Mutations send the run ID in `X-Run-ID`; the lease answers 423 with the holder | Fixes the contract between the CLI, drills and node | KTD3, KTD5, ID24 |
| ID44 | `platform deploy`, `rollback`, `destroy` and `secret rotate` poll the operation every second up to `--timeout` (180 s); `PLATFORM_RUN_ID` becomes `X-Run-ID`; 409 and 423 exit 4 naming the holder | KTD3, U7 exit codes | KTD3, U7 |
| ID45 | `services/` is git-ignored: it is the demo's working output. `platform create` refuses to overwrite; `platform build` rewrites only the `image:` line of `services/<id>/service.yaml`, and `--variant drillbad` writes `service.drillbad.yaml` | A fresh clone must stay clean through `make demo`; the drill (U12) needs the bad revision without editing the good manifest | U7, KTD6 |
| ID46 | Helm: see `docs/decisions/0003-helm-contract-unexecuted.md` (schemas vendored from a pinned commit with checksums, `helm template` then `kubeconform -strict`, render failures exit 2) | | KTD8 |
| ID47 | Destroy plans its steps once and saves after each: processes of slots a and b, one rootfs per release (removed only when its marker names that release), one registry manifest per deployed image (amended after the M2 evidence run: only images in the service's own repositories `ch/<service>` and `ch/<service>-drillbad` are deleted; any other image a release referenced, such as the shared base in the failure check, is `retained` with the reason), the database. A failed step is `failed-to-delete` with its error and the operation fails `destroy_incomplete`; a rerun continues with the steps not removed. When all are removed the service's state is deleted and its inventory written to `inventory/<service>.json` | AE6, R14, "delete only what you provably created", remove errors never ignored | KTD15, U9 |
| ID48 | The backups volume is the external volume `<project>-backups`, created by `make up` (and by `clean.sh`) with labels `jobs.team`, `jobs.repo` and `jobs.retained=backups`, mounted only into `dev` at `/backups`. `make purge-backups` removes it only when those labels match. check-compose checks it by name, since it has no compose project label | KTD15; the compose project label would let `down -v` remove it | KTD15 |
| ID49 | `make clean` (`scripts/clean.sh`): destroy every service, save the node's inventory, list the project's containers, volumes, networks and backups volume (`scripts/inventory-host.sh`), `down -v`, list again, then merge in a container with no network and only the repo mounted, running a CLI binary built into `runs/clean-*/` before the teardown (the Go caches are volumes that `down -v` removes). Each object is `owned-removed`, `retained` (reason and removal command) or `failed-to-delete` (reason); any failure exits non-zero | KTD15 and R14: an inventory that names every object, without recreating a volume or network | KTD15 |
| ID50 | `platform create` writes `services/<id>/.platform-created`; `make demo` and the M2 checks refuse to start when `services/<id>` exists and remove it at the end only when that marker names the service. The demo's second deploy uses `runs/<run-id>/service-v2.yaml`, the built manifest plus `DEMO_REVISION: "2"`, and the demo asserts a new release ID and that the rollback serves from the first release | No manual edits and a repeatable demo, while deleting only what the demo provably created | U9, R15 |
| ID51 | Runs are exclusive twice over: `scripts/one-runner.sh` refuses while a one-off `dev` container of the project runs, and drivers hold the node lease (`platform lease`), heartbeating every 15 s. A destroy drains the serving slot (5 s) like any other stop; the interrupted-destroy check kills the node (`docker compose kill node`) inside that window, restarts it, and reruns the destroy | KTD5, AE6; the drain is also what a real destroy owes requests in flight | KTD5, KTD15 |
| ID52 | The M2 failure check (`make failure-deploys`, `tests/e2e/lifecycle_test.go`) uses: a bad image = the mirrored distroless base, which the registry has but the node cannot run (index digest, no entrypoint), so it passes the CLI and fails `image_pull`; a missing secret = a deploy sent straight to the node (the CLI would refuse it earlier); a failing readiness = `readinessPath: /not-ready` with a 10 s readiness timeout. A probe client reads one record through the proxy every 50 ms | Each failure reason must be reached through the path that can actually produce it | KTD2, AE3, U6 |
| ID53 | `make fresh-clone` stops the main project (volumes kept), refuses while any container of the repo runs, clones HEAD with `git clone --no-local` into `mktemp -d "${TMPDIR:-/tmp}/ch-cdp-fresh.XXXXXX"`, runs `make build up demo clean purge-backups` there as project `ch-cdp-fresh`, records the commit, tree, filesystem, exec bits and the projects with running containers, and removes the clone, its images and its backups volume | KTD19; a clone on a real Linux filesystem also proves the exec bits | KTD19 |
| ID54 | The node sets `lock_timeout = '4s'` and `statement_timeout = '10s'` on each application login role. The record service maps the request deadline, `55P03` (lock_not_available) and `57014` (query_canceled) to `503 write_timeout`; other class 57 and 08 errors stay `database_unavailable`. The TEMPORARY privilege is not granted to PUBLIC, the app role or `platform_ops` on the service database (`REVOKE ALL ON DATABASE ... FROM PUBLIC`); the e2e check asserts both on the live database | CLAUDE.md PostgreSQL privilege hygiene; the lock timeout fires before the 5 s write deadline so the client gets a retryable answer | KTD9, ID26 |
| ID55 | The M2 evidence run caught a destroy that deleted the shared base image from the registry, because a failed release in the failure check referenced it (fixed in ID47; `TestDestroyKeepsImagesOutsideTheServiceRepositories`). The base mirror is restored by `make up` | Delete only what you provably created | ID47, KTD7 |
| ID56 | Every command whose output is cited in `docs/evidence/` from M2 on runs through committed scripts: `scripts/evidence.sh` (step runner with exit statuses), `scripts/validate-live.sh`, `scripts/sample-memory.sh`, and the `make` targets. The M1 live-validate block, run ad hoc then, is now `scripts/validate-live.sh` | CLAUDE.md: evidence scripts live in the repo | KTD19 |
| ID57 | The manifest fixtures (`tests/fixtures/manifests/`) and compose fixtures are hand-maintained sources: each was written once (some with a shell one-liner in the session) and is edited by hand since; the table test, not a generator, keeps them honest. No generator is kept, so there is no drift test | The generator rule covers generated outputs; these are inputs reviewed as written | U3, ID19 |
| ID58 | Secret ownership (M2 review P1, team lead decision). `contracts.SecretAllowed(service, name)` admits `<service>-db-app` and `<service>-<rest>` where `<rest>` neither starts with `db-`, contains `-db-` nor ends in `db-app`; so the owner credential, a member of the pair and another service's database pair (`records-restore-db-app` for `records`) are `secret_not_allowed` in `platform validate`, `platform deploy` and the Helm values. The node also gives each name to the longest of its service IDs that admits it (`OwnerOf`) and refuses a deploy whose reference belongs to another service; `GET /v1/secrets/{name}` answers 404 for any name no service of the node may reference, so it never confirms that an owner or member secret exists. The review's live reproduction (`OWNER_PW_FILE: secret://records-db-owner`) is an e2e negative case for the CLI and for the node | Only the node hands out the owner and member credentials (KTD9); a name check at the boundary is the only control the local node has, since release processes share its user | KTD9, ID24 |
| ID59 | Credential rotation keeps its member logged in (M2 review P1). `BeginRotation` records `rotating[<pair>] = <letter>` before it writes the new password; `EnsureDatabase` gives LOGIN to the active member and to the rotating one, so the new release's start no longer revokes the member it is about to use. `FinishRotation` clears it, sets the active member and the version, and retires the other member (NOLOGIN, random password). An interrupted rotation resumes with the same member. The e2e check rotates against the live database under the probe and asserts that only `records_app_b` can log in afterwards and that the release writes | The rotation could never succeed before; the state must survive a node restart between the two steps | KTD9 |
| ID60 | A drill, demo or e2e check works only on a service it creates (M2 review P1). It refuses unless `platform status <id>` answers `404 unknown_service`, both before it takes the lease and again under it, and right before each destroy it requires every release of the service to carry its run ID (`Release.runId`, set from `X-Run-ID` by the operation that made it; `platform status` prints ` run <id>` per release). Shared shell helpers live in `scripts/lib.sh` (sourced, 100644): `step`, `expect`, `fail`, `require_unknown_service`, `require_own_releases`, `release_of`; the e2e test has the same two checks in Go | A demo must never destroy a `records` service someone else deployed | U9, ID50 |
| ID61 | Images are owned by record, not by name (M2 review must-fixes 6 and 7, merged; design confirmed by the reviewer and the team lead; amends ID47). After a successful push `platform build` registers the image: `POST /v1/services/{id}/images {"digest", "repository", "variant"}` with the admin token and the run's lease; the repository must be `registry:5000/ch/<id>` (variant `""`) or `registry:5000/ch/<id>-drillbad` (variant `drillbad`). The node saves it in the service state before it answers (200, an operation of kind `record-image` that holds the service while it writes). A destroy plans a registry deletion only for recorded digests; every other referenced digest is `retained`, "not built by platform build for this service". Before deleting a recorded digest it checks that no other stored service references it (in a release or its build record); otherwise `retained`, "still referenced by <service> (…)". Deletes go to `registry:5000` only (ID62). The inventory prints a removal command for each retained image. Service IDs `base` and `*-drillbad` are reserved in `contracts.Check`, and `NODE_SERVICES` refuses those and any ID that is another's, or names another's drill repository | Delete only what you provably created; the shared-base incident (ID55) showed name-based ownership is not enough. `TestDestroyDeletesOnlyRecordedImagesNoOtherServiceUses` retains a digest `ko-build.sh` pushed under `ch/records`, a `base` reference and a digest shared with `records-restore`, and deletes only the recorded build | ID47, ID55, KTD7 |
| ID62 | Images come only from `registry:5000` (M2 review). `contracts.Check` reports `image_registry_not_allowed` for any other host, and the node's pull and manifest delete refuse any other registry (`ErrForeignRegistry`) | The node must never pull from, or delete in, a registry it does not own | KTD7 |
| ID63 | The serving release is watched (M2 review). The runtime notices a release process that exits without being stopped, closes the proxy if it served it, and tells the engine, which relaunches it as an operation of kind `relaunch` that holds the service like any other (`busy[service]`); boot reconcile uses the same path. A relaunch retries up to 3 times, 5 s apart (stop, start, probe, switch), and on the last failure stops the release and fails `relaunch_failed`. An exit while another operation holds the service is relaunched when that operation ends. Redeploying the serving content is a no-op only while its process is alive | A dead serving process must not be reported as serving, and a relaunch must not race a deploy | KTD3, KTD4 |
| ID64 | Crash safety and bounds in the node (M2 review). The node records each role and database it is about to create before the `CREATE`; `DropDatabase` drops only recorded objects and returns the service's objects that exist without a record, which the destroy step records as `retained` with the names (never `removed`). Each destroy step has a 2 min timeout and each database step 30 s; the secrets mutex guards only the state file, never a network call. Image extraction counts directories toward the entry cap and bounds paths at 1024 bytes and 32 levels. `Process.Stop` sends a final SIGKILL to the process group, so a child that outlived the leader dies with it. After migrate the app group loses INSERT, UPDATE, DELETE and TRUNCATE on `schema_migrations`. Leftover owner-password directories from a node that died during migrate are removed at boot | Delete only what you provably created; a step must never hang a destroy | ID47, ID28 |
| ID65 | Untrusted text and JSON (M2 review). The CLI escapes every node, registry and tool text it prints (`contracts.EscapeText`: C*, Z* except space, invalid UTF-8, backslash) and prints JSON with non-ASCII control, format and separator characters as `\u` escapes. Helm and kubeconform output is never echoed: a render failure has a fixed message and a schema failure shows only kubeconform's summary line. Node request bodies, node state files, CLI answers from the node and the host inventory listings go through `internal/safejson` (valid UTF-8, no duplicate keys, integers only, depth 32, nothing after the value; strict decoding refuses unknown fields). The host listing is split on `\n` only, with no line-length limit. A repo test fails on any raw Cc (other than tab and newline), Cf, Zl or Zp character in a tracked text file | Text from outside must never reorder or hide what an operator or reviewer sees | U7, ID24 |
| ID66 | Runner exclusivity and baselines (M2 review; amends ID51 and ID53). `scripts/one-runner.sh CMD...` runs the command under a host-wide `flock` (`$XDG_RUNTIME_DIR` or `/tmp`, `ch-cloud-developer-platform.one-runner.lock`) and then refuses while a one-off dev container of the project runs; a nested call (fresh-clone's `make demo`) runs under the lock it holds. `make up` goes through `scripts/stack-baseline.sh up`, adopted from DC (KTD45 there), which records each service container's Id and StartedAt; check-compose fails `container_replaced` when a running container is not the recorded one (negative control `negative-container-replaced`, 17 controls now), and interrupted-destroy records a pre-action check of the node and accepts its deliberate restart (same Id, new StartedAt) into the baseline with the reason. `make fresh-clone` goes through one-runner, refuses unless project `ch-cdp-fresh` has no containers, volumes, networks, images or backups volume, refuses a clone on `fuseblk`, and checks `git ls-files -s` gives 100755 for `bin/platform` and every script but `scripts/lib.sh`. `inventory-host.sh` checks each docker listing's own exit status, and `validate-live.sh` stops when the ko build fails or prints no digest reference | A check followed by a separate run is not a lock; a restart must never silently reset the memory counters check-compose relies on | KTD5, KTD19, ID21 |
| ID67 | The chart names secret volumes `secret-<index>` over the sorted unique secret names (a secret name may be 63 characters; volume names are DNS labels). `LISTEN_ADDR`, `ADMIN_ADDR`, `DATABASE_USER`, `GOMEMLIMIT` and `GOMAXPROCS` are reserved: a manifest may not set them in `env` or `secretRefs` (`reserved_env_name`) | The node and the chart set them; a manifest value would be ignored on one and duplicated on the other | U8 |
| ID68 | The errexit trap (cross-track audit, team lead; CLAUDE.md). A shell function called from `if`, `&&`, `||` or `!` runs with `set -e` off. `scripts/lib.sh`'s `step` runs its command as `( set -e; "$@" )` outside any condition and reads `$?` after (restoring the caller's `set -e`); `TestDrillStepFailsWhenAnInnerCommandFails` is the mutation check (a function failing mid-way records exit status 1; the same function called from `\|\|` is shown to lose the failure, and the previous `step` recorded 0). Audit of the other scripts: `evidence.sh` has no `set -e` and calls no function in a condition; its context step now runs in `( set -e; … )` so a failing command is not masked by the last one, and the `negctl` step records `make down`'s status. `one-runner.sh`, `check-compose*.sh`, `clean.sh`, `inventory-host.sh` and `validate-live.sh` call only `fail`/`note`-style one-line reporters in conditions. Pipelines that hid a docker failure behind `awk`, `wc` or `grep` (in `stack-baseline.sh` and `fresh-clone.sh`'s emptiness check) now capture the docker output by assignment first | A check that cannot fail proves nothing | KTD19, ID56 |
| ID69 | M2 acceptance fixes (team lead, after the delta review). (a) `scripts/evidence.sh`'s context step assigns every command substitution to a variable before it uses it and runs as `( set -e; context )`; the end-of-run `git status` is checked too. `TestEvidenceContextFailsWhenGitOrDockerFails` shims `git` and `docker`: with `git status` or `docker ps` failing the step exits nonzero, with nothing failing it exits 0, and the previous script exited 0 in both failing cases. (b) The Makefile runs every recipe with `SHELL := bash` and `.SHELLFLAGS := -euo pipefail -c`. (c) `NODE_SERVICES` refuses an ID outside the service ID pattern (`contracts.ValidServiceID`) and any ID equal to another plus `-db` or `-db-app` (under longest-prefix ownership `records-db` would own `records-db-app`, and `records-db-app` would own `records-db-app-<x>`), besides the same ID and `<id>-drillbad`; `TestParseServicesRefusesBadAndCollidingIDs` | Argument substitutions are never checked by `set -e`; a configuration that lets one service own another's credentials must not start | ID58, ID61, ID68 |

**M3 (U10-U14), implementer (autonomous) unless noted**

| ID | Decision | Reason | Refines |
|---|---|---|---|
| ID70 | Grafana is a thin Dockerfile target on the pinned `grafana/grafana:13.2.3@sha256:b28bae15…`. It adds the provisioned Prometheus data source (uid `prometheus`) and the `records` dashboard, and labels the image `jobs.base-image=<that pin>`. check-compose keys a memory waiver to the `jobs.base-image` label when an image has one, and to `Config.Image` otherwise. The waiver's anon bound is still checked on every run, and the waiver line is re-measured with `scripts/sample-memory.sh` on the built image (M3 evidence). `observability/grafana/dashboards/records.json` is a hand-maintained source, written once by an inline script and edited by hand since (as ID57). `TestDashboardQueriesKnownRules` checks that every panel uses the provisioned data source and queries only defined recording rules. check-compose asserts that the dashboard and the data source's health answer 200 | Only `dev` may bind-mount the repo, so provisioning is baked into the image. A local tag does not pin content, while the base pin does | KTD12, ID21, ID57 |
| ID71 | Loadgen (U10). One active run per process (a second start is 409; a used run ID is refused, because its directory exists). The schedule is a ticker. Odd sequence numbers create with key `<run-id>-<seq>`; even ones read an acknowledged ID chosen by a PCG generator seeded from the run ID, so the choice is deterministic. One connection per attempt (keep-alives off). An attempt that would exceed the cap of 8 in flight is not sent: it is logged as `op: unsent`, `detail: concurrency_cap`, outcome `conn_error`, so a failed valid attempt is never dropped. Lines carry `type: attempt\|event`; the `detail` field holds only fixed codes, never response text. The JSONL stays on the `loadgen-runs` volume and the driver downloads it with `GET /runs/<id>/attempts.jsonl`, so `dev` mounts no new volume. Metrics: `loadgen_attempts_total{outcome}`, `loadgen_attempt_duration_seconds` (valid attempts only, with a 0.25 s bucket) and `loadgen_last_attempt_timestamp_seconds`, all at 0 at process start. The unit tests run the KTD11 load scaled down tenfold (50 ms interval, 200 ms timeout, server 300 ms)  Amended in the M3 review round: acknowledged IDs are kept sorted, so a read's choice does not depend on which of two concurrent creates finished first. The determinism test flaked under load in an evidence run on `4842b37`; it now uses a 30 ms interval and passed 10 runs in a row | The plan's test scenarios, at a speed that suits unit tests. Nothing about an attempt is lost or mislabelled | KTD11 |
| ID72 | Alert rules (U11). Recording rules publish the 5-minute valid and failed attempts, the failure ratio and the share within 250 ms, each `and on() loadgen:telemetry_fresh` (last attempt at most 60 s old), so with no fresh data there is no series, never 0 (AE4). The two alerts use their expressions inline, not through the recording rules, so they do not lag a rule evaluation. `TestRuleTestsPassAndCatchMutations` runs `promtool test rules` on the committed rules and on 11 mutations: threshold, floor, both `for` durations up and down, the stale age, the absent branch, the fresh guard, ratio-as-0 and counting invalid attempts. Each mutation must fail. The failure-alert onset is pinned: pending at 5m, firing at 5m30s on the test series | A rule test that cannot fail proves nothing (CLAUDE.md) | KTD12, R19 |
| ID73 | `stack-baseline.sh up` records the containers a failed `docker compose up` created before it exits non-zero. Found in M3: a `make up` that failed on Grafana exited before writing, and the next `make up` kept stale entries of removed containers, which check-compose then reported as `container_replaced`. `TestBaselineRecordsContainersOfAFailedUp` uses a docker shim; it fails on the previous script | The baseline must describe the containers make up made, including after a failure | ID66 |
| ID74 | The restore instance runs under its source's identity (KTD14 step 6). `NODE_DB_TARGETS=records-restore=restore-db:records:/secrets/ops/restore-db-superuser` gives `records-restore` the server `restore-db` (its superuser password from ops-secrets, which the node already mounts) and the identity `records`. The node's role setup there creates `records_owner`, `records_app`, `records_app_a` and `records_app_b` with the current versions of records' secrets, and a NOLOGIN `platform_ops` (the dump grants it SELECT). It creates the database `records` from `template0`. The secret names `records-restore-*` resolve to `records-*`, so the manifest references stay within ownership (ID58). Objects created on another server are recorded as `<host>/<kind>:<name>`, so a destroy of `records-restore` drops only what the node made on `restore-db` and never touches records' pair state. `POST /v1/services/{id}/database` (an operation of kind `database`) runs the role setup alone, so the drill can `pg_restore` before it deploys. Rotation of an aliased service is refused (`unsupported_secret`) | pg_restore preserves ownership and grants by role name, so the roles must be the source's. Unit tests: `TestRestoreTargetUsesItsIdentityOnItsServer`, `TestPrepareDatabaseIsAnOperation`, `TestRestoreInstanceCannotRotateItsIdentitysCredentials`, `TestParseDBTargets` | KTD14, KTD9 |
| ID75 | The restore drill reaches the serving release's admin listener only through the node API, with the admin token: `POST /v1/services/{id}/write-gate {"open": bool}` (under the lease) and `GET /v1/services/{id}/inflight`. Without a serving release the answer is 409 `not_serving` | The admin listener binds 127.0.0.1 inside the node (ID24); the drill runs in `dev` | KTD14 step 2 |
| ID76 | After a successful rotation the node itself tries to log in as the retired member with the password that member had. It records the result (`refused`, SQLSTATE class 28) in its secret state, and `GET /v1/secrets/<pair>` returns it as `retiredLogin`. A retired member that can still log in fails the rotation | `dev` never holds application credentials (KTD9), so the proof that "a connection with the retired password is refused" (U14) must come from the node | U14, KTD9 step 6 |
| ID77 | `restore-db` (profile `restore`, 0.2 CPU, 256 MB) is the plain PostgreSQL 17.11 image target without the live init script. It runs as the image's own `postgres` user and joins the host GID. It mounts only the file `restore-db-superuser` of ops-secrets, through a volume subpath (Docker 29), as the M0 note required, and check-compose asserts the subpath. Data lives on `restore-data`. check-compose removes a profile service it brought up, and `restore-data` too when it created that volume | At most one PostgreSQL password per container; check-compose must not leave a drill server running or a volume behind | KTD16, M0 note on U13 |
| ID78 | Drill harness (KTD5). `scripts/drill.sh <kind>` (run by `make incident-drill`, `restore-drill` and `fault-drill` under one-runner) starts `drill <kind> <run-id>` detached in `dev` (container `ch-cdp-drill-<run-id>`). That one process holds the lease (15 s heartbeat) and every clock, and runs the same `platform` commands a person would. Host steps go through `runs/<run-id>/host/NN-<action>.request`; the script performs only allowlisted actions (`restore-db-up`, `restore-db-remove`, `postgres-stop`, `postgres-start`), each in `( set -e; … )`, and writes `NN-<action>.done` with `status=<rc> at=<UTC>`, written atomically. The done time is the step's time in reports. After the driver exits the script records its exit status and puts back what a host step may have left (a running restore-db, a stopped postgres). The postgres stop and start go through `stack-baseline.sh pre-action/accept`. Every drill refuses a service the node already knows (before and under the lease) and destroys only one whose releases all carry its run ID (ID60). The incident drill also refuses unless both alert rules are loaded and healthy. A report is a function of the run directory's raw files (`attempts.jsonl`, `timeline.json`, `alert-polls.jsonl`); `drill report <kind> <dir>` rebuilds it. `timeline.json` is decoded strictly with encoding/json, and Prometheus API answers with encoding/json and `UseNumber`: both carry floats, which safejson refuses by design. The client's JSONL keeps the safejson parser | One driver owns the timeline; the host does only what `dev` cannot (no Docker socket); a report anyone can rebuild from raw data | KTD5, KTD13 |
| ID79 | Incident drill (U12). `drills/incident/config.yaml` declares a 360 s warm-up, a 600 s alert bound, 5 s polls, 60 s windows of at least 20 valid attempts, 5 clean in a row, a 900 s recovery bound and a 1% count tolerance. The bad revision is `platform build --variant drillbad` (every fourth valid request fails, ID27; with the client alternating creates and reads, those are always reads) deployed with `platform deploy`, so its switching timestamp is the fault time. Whether or not the alert fires within the bound, the drill runs `platform rollback records` (the runbook's command). It observes by re-reading the client's JSONL every poll until the recovery rule completes or its bound passes. Counters are compared from idle readings taken before the run and 12 s after it stops (two scrapes) | KTD13's clock rules, with no window left out of the measurement | R20, KTD13 |
| ID80 | Restore drill (U13). Its negative cases run first, outside the RTO clock, on a backup of their own: a copy with one flipped byte (`artifact_checksum_mismatch`), a manifest naming schema version 2 (`schema_version_mismatch`), and `pg_restore --single-transaction` into a fresh database on a fresh restore-db without the node's role setup. That one must exit non-zero and leave no table; restore-db is then removed. The timed part: pause the client, close the write gate, drain to 0 within 10 s, take the boundary summary (one repeatable-read, read-only transaction: counts, IDs, logical checksum, sequence, schema version), `pg_dump -Fc` as `platform_ops`, then the manifest, reopen and resume. Failure is declared 60 s later and the client pauses. Then: restore-db up (host), verify the artifact, the node's role setup, `pg_restore`, deploy `records-restore`, verify. Verification covers schema version, identities, counts, checksum, sequence, the replay of the newest acknowledged create (201, `Idempotent-Replay: true`, byte-equal to the source receipt) and a new write above the restored maximum. pg tools get a 0600 PGPASSFILE; no password is on a command line. The backup and the negative artifacts stay on the backups volume (retained, `make purge-backups`) | KTD14's order; recovery is declared only after every check passes | KTD14, R22-R25 |
| ID81 | Fault drills (U14). Outage: 60 s warm-up, `postgres-stop` (host), `/readyz` through the proxy once a second for 30 s, `postgres-start` (host, `up --wait`), then 60 s of observation. It checks that readiness answered 503 and that the serving release and the proxy target did not change. The fault's end is the start step's done time, which includes the health wait. Bounds: at most 120 failed valid attempts, none outside [stop, first success], and a first success within 60 s. Rotation: `platform secret rotate records records-db-app` under load. It checks that the release kind is rotation, that the version advanced by one, and that the node's retired-login check refused (ID76). Bound: 0 failures | R21 asks for bounded, observable errors and a measured recovery | R21, KTD9 |
| ID82 | `COPY --chmod=0644 <file> <new dir>/` also gives the created directory mode 0644. Prometheus then could not read its rules and ran with none: no error status and no alert. The first live incident drill found this: the alert never fired, and the report says `FAIL: alert_not_fired`, which is the designed outcome for that case. Fixed with 0755 on the Prometheus and Grafana copies. check-compose now asserts that both alert rules are loaded and healthy and that the loadgen, records and node targets exist, and the incident driver checks the rules before it starts | A configuration that is merely present proves nothing; check what the running service loaded | U11, KTD12 |
| ID83 | After `pg_restore` the restore drill reads restore-db's catalog, as its superuser, and adds the check "privilege hygiene after restore". The check requires that nobody but the owner has TEMPORARY on `records` (PUBLIC, the app members and `platform_ops` checked), that the members carry `lock_timeout=4s, statement_timeout=10s`, and that the owner carries `lock_timeout=10s` with a 60 s statement timeout. A dump carries no database ACLs and the new cluster has no role settings; the node re-applies both when it starts the restore instance (its role setup runs before every start). These are catalog facts. A login test as those roles would need application credentials, which `dev` never holds (KTD9); the live logins the check does prove are the restore instance serving and its replay and new write | CLAUDE.md, PostgreSQL privilege hygiene (re-apply after restore to a new cluster) | KTD14, ID54 |
| ID84 | Two corrections found by an M3 evidence run on `376f8e1`. (a) The outage drill's fault window starts when the driver requests `postgres-stop`, not at the host's done time. PostgreSQL goes down while `docker compose stop` runs, and that run's first 503 came 80 ms before the done time, so it was reported as a failure outside the fault (`FAIL: failures_outside_the_fault`). Both host times are recorded as steps. (b) `evidence.sh` copies a drill's run directories only if they did not exist before the step. That run's `fault-drill` step stopped after the outage failure, so the rotation drill never ran, yet the step copied a trial rotation run from earlier that day | A fault window must contain its cause; evidence must come from the step it is filed under | ID78, ID81, ID56 |
| ID85 | `scripts/rebuild-reports.sh` (in dev) rebuilds every drill report under `docs/evidence/runs/` from its raw files in a scratch copy and compares `report.json` and `report.md` byte for byte (exit 1 on any difference). The M3 evidence cites its output. Grafana's waiver line now cites the M3 measurement on the built image (`docs/evidence/m3/05-sample-memory-grafana.txt`); its cap, base image and 80% anon bound are unchanged | Evidence scripts live in the repo; a report must be reproducible from its raw data | KTD13, ID70 |
| ID86 | M3 review P1 (team lead): a drill's refusal path could delete a `services/records` it had not created. The cleanup was built before the refusals, and the marker held only the service ID, which every `platform create` writes. Now `platform create` writes `.platform-created` as `<svc> run=<PLATFORM_RUN_ID>` (`run=-` outside a run). All three drills go through one helper in `internal/drill`. `Env.Begin` refuses unless every owned service is unknown to the node, before and under the lease, and `services/<svc>` does not exist; it gives the lease back on any refusal and creates only afterwards. `Session.Close` removes the copy only if this run's create succeeded and the marker names this run, and reports a refused or failed removal instead of swallowing it. Each drill also destroys any node state of its services whenever it ends, including after a failed deploy (`DestroyIfKnown`). `make demo` and `make interrupted-destroy` compare the full marker. `TestBeginNeverTouchesAServiceCopyItDidNotCreate` (another run's marker, no marker, the node already knowing either service) and `TestCloseRemovesOnlyThisRunsCopy` test it, with a fake node and a fake `platform` | Delete only what you provably created: the proof must name the creator | ID50, ID60 |
| ID87 | M3 review P1 (team lead): `records-restore` was not pinned to `restore-db`, because its manifest's `DATABASE_HOST` decided where it connected. `DATABASE_HOST`, `DATABASE_PORT` and `DATABASE_NAME` are now reserved like `DATABASE_USER`: a manifest that sets one is `reserved_env_name`, refused by `platform validate` and `deploy` (exit 2) and by the node (400). The node sets them from the service's database target: host, port 5432, and its identity's database. The chart sets them from the platform's `database` value (the in-cluster `postgres`, the service's own database). The template's manifest now carries only `LOG_LEVEL` (the service reads it), and the manifest fixtures use `LOG_LEVEL`/`REGION` as their configuration lines. Tests: `TestRestoreTargetUsesItsIdentityOnItsServer` (`restore-db` for `records-restore`, `postgres` for `records`), `TestNodeRefusesADatabaseEndpointInTheManifest`, `TestChartSetsTheDatabaseEndpoint`, the fixture `reserved_env_name--database-host`, and an e2e case (CLI exit 2, node 400, no `records-restore` state)  Amended: the `migrate` run gets the same pinned endpoint (`Secrets.Endpoint`). A live restore drill found that it had none once the manifest stopped carrying one. `TestMigrateGetsThePinnedEndpoint` runs migrate with a helper process; it fails on the previous runtime, in a scratch clone | Which server a release uses is the platform's decision, not the manifest's | ID74, ID67, KTD14 |
| ID88 | M3 review P2: `scripts/drill.sh` undoes only what its run did. `restore-db-up` refuses an existing restore-db container or `restore-data` volume. The script records what its steps create or stop (`host/created-restore-db`, written before the create; `host/stopped-postgres`), and removes or restarts only what was recorded. Before removing restore-db it records restore-db's `OOMKilled`, `RestartCount` and `memory.events` (`host/restore-db-facts.txt`), and fails the step if restore-db was OOM-killed or restarted. An EXIT/INT/TERM trap removes the driver container this script started (saving its logs), starts postgres if this run stopped it, and removes the restore-db this run created. `TestDrillHostAbortRestoresWhatItChangedOnly` and `TestDrillHostAbortRemovesTheRestoreDBItCreated` use a docker shim and a SIGTERM mid-poll. They check that postgres is running again, that the driver is gone, and that a pre-existing restore-db and its volume are untouched (or that the run's own restore-db is removed). Both fail at their assertions on the previous script, run in a scratch clone | Teardown from a trap, acting only on objects carrying this run's record (CLAUDE.md) | ID78 |
| ID89 | M3 review should-fixes, part 1. (a) The restore drill's "restore without roles" negative also requires pg_restore's output to name the cause, `role "records_owner" does not exist`. (b) The fault report adds the first success after the last failure, and the impact from the fault start (the outage's stop request) to that success; recovery from the fault's end stays. (c) `GET /v1/secrets/<svc>-db-app` also answers `activeMember` (a role name). The rotation drill's retired-login check holds only if the node refused the member that was active before the rotation, at or after the rotation started (`RetiredCheckHolds`, tested). (d) Amends ID85. `TestCommittedReportsRebuildFromRawData` (in `make test`) rebuilds every committed drill report from its raw files and requires byte equality. A report format change therefore means rebuilding the committed reports with `drill report`; raw files are never edited. The three committed fault reports were rebuilt when (b) added fields. In a restore report, the verification checks and negative cases come from `timeline.json`, which records them as they were measured during the run; the rebuild copies them and recomputes everything else (RTO, RPO, missing writes, phases, count checks, outcome) | Each check must prove what it names, and reports stay functions of their raw data | ID85, ID76, ID80 |
| ID90 | M3 review should-fixes, part 2, and both P3s. (a) Rule tests add firing cases for `timeout` and `conn_error`, the 0/0 guard (fresh telemetry, no valid attempt: no ratio), both sides of the 60 s staleness bound (60 s fresh, 61 s stale), and the latency rule (0.9). The mutation test now has 17 mutations, each of which must fail the tests. (b) `TestRequireRules` checks four cases, with a no-rules control. (c) The post-restore hygiene check is the pure `Hygiene.Check`, with six failing controls. (d) Loadgen: a test of the concurrency cap (`unsent`, never more than the cap in flight, counted as `conn_error`). The pause check and the sequence increment share the run's lock, so the sequence is exact once `Pause` returns, and the test asserts equality. (e) A destroy whose database server is unreachable (postgres stopped, restore-db already removed) records the database step as `retained`, and the node keeps its record of what it created there, so a failed postgres start leaves no node state. (f) `stack-baseline.sh up` snapshots with `docker ps -a`, so a failed up's created-but-stopped containers are recorded (shim test; it fails on the previous script, in a scratch clone). (g) Three rendered negative controls (20 in all): Prometheus with an empty configuration (5 FAIL lines), Grafana without provisioning (2), and restore-db mounting the whole ops-secrets volume (1). (h) P3: loadgen's control API needs `Authorization: Bearer <token>` (constant-time; `/healthz` and `/metrics` stay open). The token `ops/loadgen-control-token` comes from `secrets-init`; loadgen mounts only that file through a subpath, the driver reads it from ops-secrets, and check-compose asserts both subpaths. loadgen and restore-db wait for `secrets-init` (a first `make up` created loadgen before its token existed). check-compose's identity check covers long-running services only; a one-shot such as `secrets-init` runs again on every up, and the `-a` snapshot takes only created-but-never-started containers besides running ones. check-compose polls Grafana's dashboard and data source for up to 30 s before judging them: Grafana's health check passes before its provisioning has loaded. An evidence run on `5be5c2f` saw a data-source 404 inside the `over-budget` control (an extra FAIL line, so that control failed) | Each finding with a test that fails without the fix | ID71, ID72, ID73, ID77, ID81, ID83 |

**R1 (U15), implementer (autonomous) unless noted**

| ID | Decision | Reason | Refines |
|---|---|---|---|
| ID91 | R1 P2 (team lead): a Ctrl-C left records serving, the run's copy, the lease and the load running, because `drill.sh` removed the driver with `docker rm -f` (SIGKILL) and its cleanup never ran. Now `driver_started` is set before `compose run -d`. On any exit, `drill.sh` sends the driver SIGTERM (through dev's init) and keeps serving its host steps while the driver unwinds, for up to 120 s. Only then does it remove the container. Further INT/TERM are ignored while cleanup runs. Last, `drill verify-clean <kind> <run-id>` (`Env.Leftovers`) checks from dev that the node knows none of the kind's services, that the lease is not held by the run, that the load run has stopped, and that the run's `services/records` copy is gone. Each leftover is logged as `LEFTOVER` and fails the run. Tests: shim tests (SIGTERM before removal before verify; leftovers fail the run), which fail on the previous script; `TestLeftovers`; and `make drill-interrupt-check`, a live test that interrupts a real `fault-rotation` drill with SIGINT during its load and verifies independently. The check starts the drill with `env --default-signal=INT`, because a background job of a non-interactive shell starts with SIGINT ignored | A drill must leave nothing behind however it ends; a cleanup that can be killed is not a cleanup | ID88, ID86 |
| ID92 | R1 P3s (team lead). (a) `TestDrillbadFailedCreateLeavesNoRow`: under the drillbad build, the create the fault fails never reaches the store (3 stored of 4 posted), and a retry with that key creates the record once, not as a replay. (b) The restore drill's hygiene check also requires that on the restored server only the member the node reports active (`activeMember`) can log in, so the other member, the one a rotation retired, is NOLOGIN there; three new failing controls cover it. This is a catalog fact (`rolcanlogin`). A real login as the retired member would need its password, which `dev` never holds (KTD9). On the live server the node's own login attempt proves the refusal (ID76) | Cheap proofs of the remaining review gaps | ID27, ID76, ID83 |
| ID93 | R1 packaging (U15). `make ci` runs `scripts/ci.sh` under one-runner. In order, with output files and one exit-status line per step, it runs: `check-compose`, `lint`, `test`, `test-integration`, `helm-check`, `rules-test`, `actionlint`, and `failure-deploys` (the e2e lifecycle smoke under the run lease). Every step runs, and it exits 1 if any failed. `make helm-check` runs the chart's render and kubeconform tests. `make actionlint` checks `.github/workflows/ci.yml`, which mirrors `make build` + `make ci` and has never run on a hosted runner (B3). `make fresh-clone` takes `FRESH_TARGETS` (default `build up demo`) and copies the clone's run directories into its output, so the release evidence runs `make ci` and every drill from a fresh clone. The license is MIT ("The cloud-developer-platform authors"), chosen by the implementer and to be confirmed at the release checkpoint. New docs: README rewritten; runbooks `deploy.md` and `interrupted-operations.md`; ADR 0004 (schema compatibility) and 0005 (ownership and controller boundaries); release report `docs/release/v0.1.0-local.md` | Plan U15; one command for every local check, with the hosted run honestly pending | KTD20, KTD19 |
| ID94 | `scripts/evidence.sh` copies a step's run directory recursively (`cp -r <dir>/.`) and records a failed copy in `steps.txt`. The R1 evidence run copied the fresh-clone directory without `-r`, which silently left out its `clone-runs/`; `docs/evidence/r1.md` says so and takes those files from the source run's own output | Evidence copied incompletely must say so | ID84, ID56 |
| ID95 | `scripts/fresh-clone.sh` uses a project name unique to each run, `ch-cdp-fresh-<time>-<pid>`, written to the run's `project.txt`. Before cloning it refuses while any container of this repo runs or any container project, volume or image named `ch-cdp-fresh*` exists. An EXIT trap set right after the name exists (INT and TERM exit through it) tears down only that project: `down -v --remove-orphans`, its `<project>-` images and `<project>-backups` volume, then re-counts and fails if anything is left. `make fresh-clone-abort-check` proves it live: a second run is refused while the first runs, and SIGTERM to the first leaves nothing of its project; then, with nothing running, a `ch-cdp-fresh-control-*` volume the check creates makes a third run refuse at the preflight and is left in place (the check removes it). With the preflight disabled (`if false`) the check fails at that assertion (negative control, `docs/evidence/r1/fresh-clone-abort-check-negctl/`). It is also an `evidence.sh` step, so the release evidence records it. The R1 release evidence run on 33e2840 (`runs/fresh-clone-20261012T230539Z-2127754`) used the fixed name `ch-cdp-fresh`; the evidence says so and the release evidence is rerun on the commit that has this fix | Unique compose project names per run, with a preflight (workspace rule) | KTD19, ID94 |
| ID96 | `drill.sh`'s cleanup starts postgres again (if this run stopped it) **before** it signals the driver, so the driver's destroy reaches the database and drops the run's database and roles; before, an interrupt right after `postgres-stop` let the destroy keep its database step (`retained`, server unreachable) while `verify-clean` said clean. `Env.Leftovers` (`drill verify-clean`) also reports any destroy of the run's services, finished since the run's start (taken from the run ID, to the second; a run ID without one counts every destroy), whose database step is not `removed`. Tests: the shim test `TestDrillHostStartsPostgresBeforeTheDriverUnwinds` (postgres up when the driver is signalled) and `TestLeftoversDatabaseKeptByTheRunsDestroy`; with the old `drill.sh` and `drill.go` both fail at their assertions (`docs/evidence/r1/id96-controls/`) | rev-ch R1 release review P2: verify-clean must not say clean while the run's database and roles remain | ID91, ID88 |
| ID97 | `fresh-clone.sh` takes the main project down (`docker compose --profile '*' down`, no `-v`: containers removed, every volume kept) instead of stopping it. The registry image exits 2 on SIGTERM, and `stack-baseline.sh up` refuses a recorded container that stopped with an exit other than 0 or 143, so after a fresh clone the main stack's next `make up` refused. The abnormal-exit rule is unchanged (a Go panic also exits 2). `make fresh-clone-restart-check` proves it live: main stack up, fresh clone (`build`), then `make up` must succeed, then `make down`; with `stop` restored it fails at that `make up` (`docs/evidence/r1/id97-control/`) | Found while running the ID96 live check; option (a), chosen by the team lead | ID95, KTD45 |

### High-Level Technical Design

Component topology (all on the compose network; arrows are calls):

```mermaid
flowchart LR
  subgraph host[Host: make + docker compose only]
    MK[make targets]
  end
  MK -->|compose run| DEV[dev: platform CLI, ko, helm, kubeconform, pg_dump]
  DEV -->|push by digest| REG[(registry:5000)]
  DEV -->|admin API :7070| NODE[node: pull, extract, supervise, proxy]
  NODE -->|pull by digest| REG
  NODE -->|slot A / slot B processes| SVC[records release]
  NODE -->|proxy :8080| SVC
  SVC --> PG[(postgres 17)]
  LG[loadgen 2 req/s] -->|node:8080| NODE
  PROM[prometheus] -->|scrape| LG
  PROM -->|scrape via proxy| SVC
  PROM -->|scrape| NODE
  GRAF[grafana] --> PROM
  DEV -->|pg_dump as platform_ops| PG
  DEV -->|pg_restore as restore-db superuser| RDB[(restore-db, drill only)]
  NODE -->|create roles| RDB
  NODE -->|records-restore :8081| RDB
  DEV --> BK[(backups volume, external, retained)]
```

Release state machine (KTD2):

```mermaid
stateDiagram-v2
  [*] --> pending
  pending --> pulling
  pending --> failed: secret_missing
  pulling --> starting
  pulling --> failed: image_pull
  starting --> probing
  starting --> failed: start_exit
  probing --> switching
  probing --> failed: readiness_timeout
  switching --> serving: record written, then proxy flipped
  serving --> superseded: newer release serving
  serving --> rolled_back: rollback away from it
  pending --> failed: node_restart
  pulling --> failed: node_restart
  starting --> failed: node_restart
  probing --> failed: node_restart
```

Deploy sequence (KTD3, KTD8, KTD9):

```mermaid
sequenceDiagram
  participant C as platform CLI (dev)
  participant N as node
  participant R as registry
  participant S as new slot
  C->>C: validate manifest, render Helm, kubeconform (failure: exit 2, no node call)
  C->>N: POST deploy with admin token (manifest, digest, rendered hash)
  N->>N: re-validate manifest
  N-->>C: 202 op id (409 if an op holds the service)
  N->>N: check secret refs exist
  N->>R: pull by digest
  N->>S: migrate (owner secret, deleted after), then start (app secret file, LISTEN_ADDR)
  loop until ready or timeout
    N->>S: GET /readyz
  end
  N->>N: write record (serving), flip proxy, drain and stop old slot
  C->>N: poll op until terminal
```

Restore drill timeline (KTD14):

```mermaid
flowchart TD
  A[Negative sub-runs: corrupt artifact, wrong schema: must fail] --> B[Pause loadgen, close write gate, drain in-flight to 0]
  B --> C[Record boundary: max acked ID, counts, logical checksum]
  C --> D[pg_dump -Fc, artifact checksum, backup manifest]
  D --> E[Open gate, resume loadgen]
  E --> F[Declare simulated failure at resume + 60 s: RTO clock starts]
  F --> G[Host starts restore-db, node creates roles, pg_restore into empty DB]
  G --> H[Deploy records-restore on :8081]
  H --> I[Verify schema, IDs, sequence, counts, checksum, receipts, replay, new write]
  I --> J[RTO clock stops; compute RPO and missing IDs]
  J --> K[Remove records-restore and restore-db; inventory]
```

### Output Structure

```text
cloud-developer-platform/
  Dockerfile                    dev, node and loadgen targets
  compose.yaml
  Makefile                      host entry points (demo, drills, ci, clean)
  .ko.yaml                      records and records-drillbad builds
  bin/platform                  wrapper: docker compose run --rm dev platform
  cmd/platform/                 CLI
  cmd/node/                     local node
  cmd/loadgen/                  synthetic client
  cmd/secretsinit/              one-shot credential generation
  deploy/compose/postgres-init/ role setup for platform_ops
  services/                     services created by `platform create` (inside the module)
  internal/contracts/           manifest schema, validation, release record, backup manifest
  internal/node/                registry pull, extract, supervisor, proxy, state, secrets, lease
  internal/report/              timeline and restore report builders
  templates/go-records/         service template: cmd, migrations, handlers, tests
  deploy/helm/records-service/  chart
  deploy/helm/schemas/          vendored Kubernetes JSON schemas + checksums
  observability/prometheus/     prometheus.yml, rules, rule tests
  observability/grafana/        provisioning and dashboard
  drills/                       incident, restore and fault drill drivers + configs
  tests/fixtures/manifests/     valid, invalid and policy fixtures
  tests/e2e/                    lifecycle smoke
  scripts/                      check-compose.sh, ci.sh, vendor-schemas.sh, inventory-host.sh
  docs/decisions/               ADRs (local node, ownership, schema compatibility, secrets)
  docs/runbooks/                deploy, incident, restore, teardown, interrupted operations
  docs/evidence/                per-milestone evidence and runs/
```

### Assumptions

- The registry hostname needs `--insecure-registry` in `ko` and `name.Insecure` in `go-containerregistry`. go-containerregistry 0.22 changed its SSRF guard; if that blocks private compose hostnames, U2 records the workaround it uses.
- Helm 4.3 renders `apiVersion: v2` charts like Helm 3 does. If U8 finds a blocking difference, it pins Helm 3.22 and records why.
- The `golang:1.27` trixie tag exists (the research confirmed only the alpine tag); KTD17 has the fallback.
- A static Go entrypoint runs from the extracted directory without chroot. Images whose entrypoint needs a shell or dynamic libraries are outside the local node's supported set, and validation rejects them.

### Sequencing

M0 (U1, U2) → M1 (U3, U4, U5) → M2 (U6, U7, U8, U9) → M3 (U10, U11, then U12, U13, U14) → R1 (U15). U8 can run in parallel with U6. U11 starts after U10, whose metrics its rules use. U12, U13 and U14 share the stack and run one at a time (KTD5).

### Process Notes

- Implementers record every non-product decision they make in this plan's Implementation Decisions section or in `docs/decisions/`, in the same commit as the code it governs, labelled with who made it (for example "implementer (autonomous)"). A decision that exists only in a chat report to the team lead does not count: reviewers and later implementers cannot see reports. The M0 decisions were recovered from a report after the M0 review could not find them (ID1-ID12).
- A decision that changes a KTD, a requirement or a product decision is not an implementation decision. It goes to the team lead as a plan change, and `CH/BLOCKERS.md` logs it when it is autonomous.

---

## Implementation Units

| U-ID | Title | Key files | Depends on |
|---|---|---|---|
| U1 | Docker dev environment and compose stack | `Dockerfile`, `compose.yaml`, `Makefile`, `scripts/check-compose.sh` | none |
| U2 | Local registry, base mirror and reproducible builds | `.ko.yaml`, `scripts/`, `tests/e2e/build_test.go` | U1 |
| U3 | Manifest contract and `platform validate` | `internal/contracts/`, `tests/fixtures/manifests/` | U1 |
| U4 | Record service template | `templates/go-records/` | U1 |
| U5 | Idempotency and transaction integration tests | `templates/go-records/internal/store/*_test.go` | U4 |
| U6 | Local node | `cmd/node/`, `internal/node/` | U2, U3 |
| U7 | CLI lifecycle commands and release records | `cmd/platform/` | U3, U6, U8 |
| U8 | Helm chart and offline schema validation | `deploy/helm/` | U3 |
| U9 | Destroy, inventory, clean, run lease and fresh-clone demo | `internal/node/lease.go`, `cmd/platform/`, `Makefile` | U7 |
| U10 | Load client | `cmd/loadgen/` | U4 |
| U11 | Prometheus rules, alert tests and Grafana | `observability/` | U10 |
| U12 | Incident drill and timeline report | `drills/incident/`, `internal/report/` | U9, U11 |
| U13 | Restore drill | `drills/restore/`, `internal/report/` | U9, U11 |
| U14 | Database outage and credential rotation drills | `drills/fault/` | U9, U11 |
| U15 | Local CI, runbooks, README and release report | `scripts/ci.sh`, `docs/`, `README.md` | U12, U13, U14 |

### Phase M0: environment

Exit evidence (`docs/evidence/m0.md`): `check-compose.sh` passes for every service; toolchain versions printed from inside `dev`; two `ko` builds of the same commit give the same digest; the dev image runs as the host UID.

### U1. Docker dev environment and compose stack

**Goal:** A pinned toolchain container and a compose stack skeleton that respect every workspace rule.

**Requirements:** R26; KTD16, KTD17, KTD18.

**Dependencies:** none.

**Files:** `Dockerfile`, `compose.yaml`, `Makefile`, `.gitignore`, `.dockerignore`, `bin/platform`, `scripts/check-compose.sh`, `go.mod`, `cmd/platform/main.go` (version command only), `cmd/secretsinit/main.go`, `cmd/secretsinit/main_test.go`, `deploy/compose/postgres-init/10-platform-ops.sh`, `tests/toolchain/toolchain_test.go`, `README.md` (skeleton).

**Approach:**
1. Multi-stage `Dockerfile` with base images pinned by digest and their tags in comments (KW pattern). The `dev` target creates the host user from build args and pre-creates every named-volume mount path owned by that user. Tool binaries are downloaded with pinned versions and checksums.
2. `compose.yaml` with `name: ch-cloud-developer-platform`, YAML anchors for labels and the toolchain block, the caps from KTD16, named volumes for Go caches (`gomodcache`, `gocache`), and the profiles `restore` and `ports`. Services that U6 and later units deliver (`node`, `loadgen`) get their definitions in those units; U1 defines `secrets-init`, `dev`, `registry`, `postgres`, `prometheus` and `grafana`, and the `bootstrap-secrets`, `node-secrets` and `ops-secrets` volumes with KTD9's mounts, so M1's integration tests have a `platform_ops` credential before the node exists.
3. `Makefile` targets on the host: `build`, `up`, `down`, `shell`, `check-compose`, and stubs for the later targets that fail with "not implemented in this milestone".
4. `scripts/check-compose.sh` starts each service briefly and asserts CPU, memory, labels, user, `Privileged=false`, network mode, and that no mount is `/var/run/docker.sock`. It also checks volume labels.

**Execution note:** Mostly environment setup; prove it with smoke checks rather than unit tests.

**Patterns to follow:** `KW/agentic-code-reviewer/compose.yaml` and `scripts/check-compose.sh` (workspace-relative).

**Test scenarios:**
- `tests/toolchain/toolchain_test.go` asserts that `go`, `ko`, `crane`, `helm`, `kubeconform`, `promtool`, `pg_dump` (major 17), `golangci-lint` and `actionlint` run and report the pinned versions.
- `check-compose.sh` fails when one service's `mem_limit` is removed (negative control, run once and recorded).
- `id -u` inside `dev` equals the host UID, and files created in the bind mount are owned by the host user.
- `secrets-init` run twice leaves every value unchanged; `dev` can read `ops-secrets` and cannot see `bootstrap-secrets` or `node-secrets`.
- `platform_ops` can create and drop a database and cannot write to a table it does not own.

**Verification:** `make check-compose` passes; the toolchain test passes; `git ls-files -s bin scripts` shows mode 100755.

### U2. Local registry, base mirror and reproducible builds

**Goal:** The registry runs, the base image is mirrored locally, and `ko` builds give stable digests.

**Requirements:** R10, R26; KTD6, KTD7.

**Dependencies:** U1.

**Files:** `.ko.yaml`, `scripts/mirror-base.sh`, `compose.yaml` (registry config), `tests/e2e/build_test.go`, `templates/go-records/cmd/records/main.go` (minimal hello handler for the build check).

**Approach:**
1. Configure `registry:3` with delete enabled and its data on the `registry-data` volume.
2. `make up` runs `scripts/mirror-base.sh` inside `dev`: `crane copy` of the pinned distroless digest into `registry:5000/ch/base`, skipped when the digest is already present.
3. `.ko.yaml` sets the mirrored base, `CGO_ENABLED=0`, flags and ldflags without timestamps, and the two build IDs `records` and `records-drillbad`.

**Test scenarios:**
- Two builds of the same commit produce identical digests.
- The `records-drillbad` build produces a different digest from `records`.
- A pull by digest through `go-containerregistry` with `name.Insecure` succeeds from `dev`, and a pull of an unknown digest fails with a not-found error.

**Verification:** Digests and the mirror check are recorded in `docs/evidence/m0.md`.

### Phase M1: contracts and the sample service

Exit evidence (`docs/evidence/m1.md`, source milestone 1): every invalid manifest fixture fails with its expected code and no deployment is attempted; a retried write after a lost response leaves one record and the same receipt; a key reused with different content returns a conflict and changes nothing.

Carry-in from M0 (team lead, from the new workspace rule in `CLAUDE.md`), done before U3:

- Set `memswap_limit` equal to `mem_limit` on every service, including `secrets-init`, `dev` and later services such as `node`, `loadgen` and `restore-db`. With only `mem_limit`, Docker allows the same amount again in swap, which doubles the track's memory budget and hides breaches.
- `scripts/check-compose.sh` fails any service whose swap is uncapped (`HostConfig.MemorySwap` not equal to `HostConfig.Memory`). Its negative-control fixture gains a case with `memswap_limit` removed.
- `check-compose.sh` reads each container's cgroup `memory.events` and reports `max` and `oom_kill` counts, so evidence shows whether a run hit its limit. Each milestone's evidence records those counts from then on.

### U3. Manifest contract and `platform validate`

**Goal:** A versioned manifest schema and a validator with actionable, stable error codes.

**Requirements:** R3, R4, R5, R6; AE2; KTD9.

**Dependencies:** U1.

**Files:** `internal/contracts/manifest.go`, `internal/contracts/manifest_test.go`, `internal/contracts/record.go` (release record and backup manifest types), `internal/contracts/schema/service-manifest.v1.json`, `cmd/platform/validate.go`, `tests/fixtures/manifests/{valid,invalid,policy}/`, `docs/decisions/0001-service-manifest-v1.md`.

**Approach:**
1. `contractVersion: platform.ch/v1` with the fields in R3. Image is `registry/repo@sha256:<64 hex>`; tags are rejected.
2. Strict decoding rejects unknown fields at every level. Each error carries a code, the field path and a hint.
3. Policy checks (local release): the readiness path starts with `/`; the port is 1024-65535; resources have both request and limit and request is not above limit; secret references match `secret://<name>`; no field name or value looks like an inline credential (keys such as `password`, `token`, `secret` outside `secretRefs`).
4. Reference checks go through a resolver interface. In unit tests it is a fake; in the CLI it asks the registry for the digest and the node for each secret reference. An unreachable registry or node is a hard failure, never a pass.

**Test scenarios:**
- Covers AE2. A manifest with an unknown top-level field and one with an unknown nested field each fail with `unknown_field` and the path.
- A missing image digest, a tag instead of a digest, and a digest of the wrong length each fail with their codes.
- A plaintext value under `env.DB_PASSWORD` fails with `inline_secret`.
- Covers AE2. A digest the registry does not have fails with `image_not_found`, and a secret reference the node does not have fails with `secret_not_found`.
- The registry being unreachable fails with `registry_unreachable`, not success.
- The known-good fixture passes and validation prints nothing but a success line.
- Every file under `tests/fixtures/manifests/invalid/` and `policy/` fails with the code named in its filename, and every file under `valid/` passes (table-driven, so a new fixture is covered automatically).

**Verification:** Fixture table passes in `make test`.

### U4. Record service template

**Goal:** The Go record service with idempotent writes, readiness, metrics, a write gate and the drill-only fault build.

**Requirements:** R7, R8, R9, R21 (readiness behavior); KTD10, KTD6.

**Dependencies:** U1.

**Files:** `templates/go-records/cmd/records/main.go`, `templates/go-records/internal/api/handlers.go`, `templates/go-records/internal/api/handlers_test.go`, `templates/go-records/internal/store/store.go`, `templates/go-records/internal/store/migrations/0001_init.sql`, `templates/go-records/internal/faults/drillbad.go` (build tag `drillbad`), `templates/go-records/internal/faults/none.go` (build tag `!drillbad`), `templates/go-records/service.yaml` (template manifest), `templates/go-records/internal/canonjson/canonjson.go`, `templates/go-records/internal/canonjson/canonjson_test.go`. The template imports nothing from the platform's own `internal/` packages, so a created copy compiles on its own.

**Approach:**
1. Endpoints: `POST /v1/records`, `GET /v1/records/{id}`, `GET /healthz`, `GET /readyz`, `GET /metrics`. An admin listener on a second port (only the node reaches it) serves `POST /admin/write-gate` (open or closed) and `GET /admin/inflight`.
2. A closed write gate answers writes with `503` and `Retry-After`; reads keep working.
3. `migrate` subcommand applies the embedded migrations in order and records the schema version.
4. Configuration and secrets come only from environment variables naming files (KTD9). The service binds `LISTEN_ADDR` and `ADMIN_ADDR` (KTD1).
5. The `drillbad` build fails every fourth valid request with `500` and keeps `/readyz` healthy. Without the tag the hook compiles to nothing.
6. Server metrics: requests by route and status, latency histogram, in-flight writes, DB pool stats.

**Test scenarios:**
- Canonical JSON: key order and whitespace differences give the same hash; different values give different hashes; a non-UTF-8 body is rejected.
- A POST without `Idempotency-Key` returns 400 and creates nothing.
- With the write gate closed, a POST returns 503 and a GET still returns 200.
- `/readyz` returns 503 when the DB is unreachable and when the schema version differs from the binary's.
- In a `drillbad` build, exactly every fourth valid request returns 500 and `/readyz` stays 200; in a normal build no request is failed by the hook.
- Running `migrate` twice leaves the schema unchanged.

**Verification:** Handler tests pass; the template manifest validates with U3.

### U5. Idempotency and transaction integration tests

**Goal:** Prove the idempotency contract against real PostgreSQL, deterministically.

**Requirements:** R8, R9; AE1; KTD10.

**Dependencies:** U4.

**Files:** `templates/go-records/internal/store/store_integration_test.go`, `templates/go-records/internal/testutil/dropproxy.go`, `templates/go-records/internal/testutil/pg.go`.

**Approach:**
1. Integration tests use the compose `postgres` with a database per test run, created and dropped by the test helper as `platform_ops` (KTD9).
2. `dropproxy` is a TCP proxy in the test that forwards the request, waits until the server has sent its response bytes, and closes the client side without forwarding them. That makes "committed but response lost" deterministic.
3. Concurrency is tested by holding the receipt row's lock from a separate transaction and asserting that the competing request waits, not by racing (JH lesson).

**Test scenarios:**
- Covers AE1. A write through `dropproxy` loses its response; a retry with the same key and body returns 201 with the same receipt and record ID, and the table holds one record.
- Covers AE1. The same key with a different body returns 409 `idempotency_conflict`; the record and receipt are unchanged and no orphan record exists.
- A test transaction inserts a receipt for key K and holds it open. A request with K is still waiting after 500 ms. After the holder commits with the same hash the request returns the stored receipt; after the holder rolls back the request creates its own record.
- A failure injected between the record insert and the receipt insert (test hook on the store) leaves neither row.
- Every assertion failure prints the key, both responses and the row counts (self-diagnosing, JH lesson).

**Verification:** `make test-integration` passes twice in a row; results recorded in `docs/evidence/m1.md`.

### Phase M2: local lifecycle

Exit evidence (`docs/evidence/m2.md`, source milestone 2): from a fresh clone, `make demo` creates, validates, deploys, rolls back and destroys the sample with no manual edits; a bad image, a missing secret and a failed readiness each leave the previous release serving while a probe client sees no failed requests; an interrupted destroy completes on rerun with a full inventory.

### U6. Local node

**Goal:** The unprivileged node that runs releases, gates traffic on readiness and survives restarts.

**Requirements:** R10, R11, R12, R13, R5; AE3; KTD1, KTD2, KTD3, KTD4, KTD9.

**Dependencies:** U2, U3.

**Files:** `cmd/node/main.go`, `internal/node/registry.go`, `internal/node/extract.go`, `internal/node/supervisor.go`, `internal/node/proxy.go`, `internal/node/state.go`, `internal/node/ops.go`, `internal/node/secrets.go`, `internal/node/api.go`, matching `*_test.go` files, `compose.yaml` (`node` service and `node-state` volume; the secret volumes come from U1), `Dockerfile` (`node` target), `docs/decisions/0002-local-node-instead-of-kind.md`.

**Approach:**
1. `state.go` owns the per-service release list, the serving pointer and operations; every change is an atomic file write (KTD2).
2. `extract.go` applies KTD1's safety rules; `supervisor.go` starts, probes and stops processes and drains the old slot for 5 s before SIGTERM, then SIGKILL after 10 s.
3. `ops.go` serializes per service and implements deploy, rollback and destroy as resumable step lists (KTD3, KTD4).
4. `secrets.go` implements role setup, SCRAM verifiers, existence checks, file materialization per release, owner-credential handling for `migrate`, and two-member rotation (KTD9). Role setup also sets `ALTER DEFAULT PRIVILEGES FOR ROLE records_owner` so `records_app` gets `SELECT, INSERT` on the tables `migrate` creates (ID28), and grants `platform_ops` `USAGE` on the records schema, `SELECT` on its tables and `ALTER DEFAULT PRIVILEGES FOR ROLE records_owner ... GRANT SELECT ON TABLES TO platform_ops`, so `pg_dump` works without `pg_read_all_data` (ID13).
5. Boot reconcile per KTD2.
6. `api.go` checks the admin token and re-validates every deploy request (KTD1). Each release's `ADMIN_ADDR` is bound to `127.0.0.1` (its slot's admin port), never to the compose network. The reverse proxy does not retry requests (ID34).
7. The node also exposes metrics: release phase, serving release ID, probe results.

**Execution note:** Start with the state machine and boot reconcile, test-first, before wiring real processes.

**Test scenarios:**
- Covers AE3. With r2 serving, a deploy whose readiness never passes ends `failed(readiness_timeout)`; the proxy keeps sending to r2 throughout (a probe client sends requests during the deploy and sees no failures).
- A deploy whose digest is missing ends `failed(image_pull)`, and one whose secret reference is missing ends `failed(secret_missing)` before any process starts.
- A release whose process exits during `starting` ends `failed(start_exit)` with its exit code in the record.
- Covers AE3. Rollback after a bad serving release restores the previous digest and configuration revision and marks the bad release `rolled-back`; a second rollback goes to the release before that; rollback with no eligible release fails `no_previous_release`.
- Redeploying the serving manifest and digest returns the same release ID and starts nothing.
- A second deploy for the same service while one runs gets 409 with the holder's operation ID; `status` answers during it.
- Restarting the node during `probing` marks that release `failed(node_restart)` and relaunches the serving release, and the proxy refuses traffic until readiness passes.
- Killing the node between the record write and the proxy flip leaves the record and, after reboot, the proxy agreeing on the same release.
- Extraction rejects a layer entry that escapes the root, skips a FIFO entry, and stops at the byte cap with a clear error.
- A secret value never appears in the node's logs, its API responses, the release record or the `postgres` container log (search all four for the generated value, including after a deliberately failed `ALTER ROLE`).
- While a release is serving, its release directory and its process environment contain no owner credential.
- Rotation sets the inactive member's password, the `kind: rotation` release connects with it, and only after it serves does the retired member stop authenticating; with a rotation release that fails readiness, the active member keeps working.
- An admin API call without the token gets 401; a deploy sent straight to the node with an inline secret or a tag instead of a digest gets 400.
- Two slots and the restore instance of the same binary run at once without a port conflict.

**Verification:** Unit and integration tests pass; a manual-free scripted check of the three failure deploys is recorded in `docs/evidence/m2.md`.

### U7. CLI lifecycle commands and release records

**Goal:** `platform create | validate | deploy | status | rollback | destroy | secret rotate | inventory` driving the node.

**Requirements:** R10, R11, R13, R16; KTD3, KTD8, KTD18.

**Dependencies:** U3, U6, U8.

**Files:** `cmd/platform/{create,deploy,status,rollback,destroy,secret,inventory,build}.go`, `cmd/platform/*_test.go`, `internal/contracts/record.go`.

**Approach:**
1. `create records` copies `templates/go-records` to `services/<id>/` inside the repo module, rewrites the template's import-path prefix to the new directory, fills in the service ID, and writes its manifest without an image digest.
2. `build` runs `ko` on the created service's main package and writes the digest into the manifest (this is the only step that changes a manifest, so deploys never need hand edits).
3. `deploy` validates, renders and checks the Helm chart, then calls the node and polls the operation (KTD3).
4. `status` shows desired versus observed release, phase, readiness, declared resources and the `not enforced (local node)` note.
5. Exit codes: 0 success, 1 operation failed, 2 invalid input, 3 platform unreachable, 4 locked.

**Test scenarios:**
- `deploy` of an invalid manifest, or of one whose Helm render or schema check fails, exits 2; the node receives no request (fake node counts calls) and no release record exists.
- `deploy` while another operation holds the service exits 4 and names the holder.
- `status` output contains the serving release ID, digest, manifest hash, rendered Helm hash and phase.
- A CLI killed during polling leaves the operation running; a new `status` shows its progress.
- `create` followed by `build` compiles the copy under `services/` and produces a manifest that `validate` accepts without edits.

**Verification:** CLI tests pass against a fake node and against the real node in the e2e smoke.

### U8. Helm chart and offline schema validation

**Goal:** The chart that expresses the same deployment contract for Kubernetes, checked on every deploy.

**Requirements:** R16; KTD8.

**Dependencies:** U3.

**Files:** `deploy/helm/records-service/{Chart.yaml,values.yaml,values.schema.json,templates/*.yaml}`, `deploy/helm/schemas/` (vendored), `scripts/vendor-schemas.sh`, `internal/contracts/helm.go`, `internal/contracts/helm_test.go`, `docs/decisions/0003-helm-contract-unexecuted.md`.

**Approach:**
1. Templates: a Deployment (image by digest, probes, resources, secret volumes by name), a Service, and a ServiceAccount. Secret objects are referenced, never rendered.
2. `values.schema.json` makes Helm itself reject unknown values.
3. The manifest-to-values mapping is one Go function used by both the CLI and its test.
4. `vendor-schemas.sh` fetches the pinned schemas once, writes checksums, and validation reads only the vendored copy.

**Test scenarios:**
- The known-good manifest renders, passes kubeconform in strict mode, and the Deployment's image equals the manifest digest.
- Rendering twice gives the same hash.
- An unknown value key fails at render; a resource limit below its request fails policy before render.
- A tampered vendored schema file fails the checksum check.

**Verification:** Render and validation outputs recorded in `docs/evidence/m2.md`, labelled "rendered and schema-validated; not installed (B1)".

### U9. Destroy, inventory, clean, run lease and fresh-clone demo

**Goal:** Restartable teardown with a complete inventory, run exclusivity, and `make demo` from a clean clone.

**Requirements:** R14, R15, R28; AE6; KTD5, KTD15, KTD19.

**Dependencies:** U7.

**Files:** `internal/node/lease.go`, `internal/node/lease_test.go`, `internal/node/destroy.go`, `internal/node/destroy_test.go`, `cmd/platform/inventory.go`, `scripts/inventory-host.sh`, `scripts/fresh-clone.sh`, `Makefile` (`demo`, `clean`, `purge-backups`), `tests/e2e/lifecycle_test.go`, `docs/runbooks/teardown.md`.

**Approach:**
1. Destroy steps per resource: stop slots, delete rootfs directories, delete the registry manifests the service owns (KTD4's rollback-target guard applies only while the service exists), delete releases and the service's secrets, record each step's result.
2. `inventory-host.sh` lists labelled containers, volumes and networks into a JSON file; `platform inventory` merges it with the node's saved list (KTD15) and marks each object `owned-removed`, `retained (reason, removal command)` or `failed-to-delete (error)`.
3. `make clean` runs destroy, saves the node inventory, runs `docker compose down -v`, then merges and prints the inventory as KTD15 describes. Only the backup volume is retained; the registry blobs show as `owned-removed`.
4. `make demo` acquires the run lease and runs create, build, validate, deploy, status, a second deploy that changes one non-secret configuration value (so the manifest hash differs and a new release exists), rollback, status and destroy, asserting that the second deploy returned a new release ID, writing output to `runs/<run-id>/demo.log`.
5. `fresh-clone.sh` stops the main project, refuses to run while any of its containers are up, clones the committed HEAD to a scratch directory, runs `make demo` and `make clean` there under compose project `ch-cdp-fresh`, and records the evidence that KTD19 requires.

**Test scenarios:**
- Covers AE6. A destroy interrupted after stopping slots (test hook) completes on rerun, and the inventory lists every object once.
- A rerun of a completed destroy is a no-op that reports nothing left.
- A second run acquiring the lease while one holds it is refused with the holder's run ID; after the holder's heartbeat stops for 60 s, takeover succeeds and is logged.
- A `deploy` without the holder's run ID during a run is refused.
- The inventory after `make clean` lists the backups volume as retained with `make purge-backups` as its removal command, and no volume or network exists for the project afterwards (the merge step created none).

**Verification:** `fresh-clone.sh` passes; its log, inventory and container labels are in `docs/evidence/m2.md`.

### Phase M3: operational evidence

Exit evidence (`docs/evidence/m3.md`, source milestone 3): two incident drill runs and two restore drill runs, each producing a complete report from raw data with the run-to-run variation stated; promtool rule tests pass; the DB outage and rotation drills each produce a bounded error count and a recovery time.

### U10. Load client

**Goal:** The deterministic synthetic client of KTD11.

**Requirements:** R17; KTD11.

**Dependencies:** U4.

**Files:** `cmd/loadgen/main.go`, `cmd/loadgen/schedule.go`, `cmd/loadgen/attemptlog.go`, `cmd/loadgen/control.go`, `cmd/loadgen/*_test.go`, `compose.yaml` (`loadgen`, `runs` volume), `Dockerfile` (`loadgen` target).

**Test scenarios:**
- Against a server that sleeps 3 s, the client still starts two attempts per second and records each as `timeout` after 2 s.
- With the server stopped, attempts are recorded as `conn_error` and still counted as valid.
- The deliberate invalid request is recorded as `invalid` and never increments the valid counters.
- Pause stops new attempts within one tick and writes a pause event; resume continues the sequence numbers.
- Two runs write to separate run directories; a line never mixes run IDs.
- Counters exist with value 0 before the first attempt.

**Verification:** Tests pass; a 2-minute sample run's JSONL count equals its Prometheus counter.

### U11. Prometheus rules, alert tests and Grafana

**Goal:** The alert and no-data rules, proven by rule unit tests, plus a dashboard.

**Requirements:** R18, R19; AE4; KTD12.

**Dependencies:** U10.

**Files:** `observability/prometheus/prometheus.yml`, `observability/prometheus/rules/records.yml`, `observability/prometheus/rules/records_test.yml`, `observability/grafana/provisioning/`, `observability/grafana/dashboards/records.json`, `compose.yaml` (scrape targets, volumes).

**Test scenarios:**
- 120 valid attempts in 5 minutes with 7 failures fires after `for: 1m`; with 5 failures (4.2%) it does not.
- 90 attempts with 50 failures does not fire (below the 100-attempt floor).
- Covers AE4. Series absent for 2 minutes fires the no-data alert and the failure-ratio expression returns no series.
- A last-attempt timestamp 70 s old fires the no-data alert after `for: 1m`.

**Verification:** `promtool check config`, `check rules` and `test rules` pass; the dashboard loads in the provisioned Grafana (API check).

### U12. Incident drill and timeline report

**Goal:** `make incident-drill` produces the source doc's timeline from raw data.

**Requirements:** R18, R20, R27; KTD12, KTD13, KTD5.

**Dependencies:** U9, U11.

**Files:** `drills/incident/drill.go`, `drills/incident/config.yaml` (rates, targets, windows declared before the run), `internal/report/incident.go`, `internal/report/incident_test.go`, `docs/runbooks/incident.md`, `Makefile` (`incident-drill`).

**Approach:**
1. Acquire the run lease, start a loadgen run, and warm up for 6 minutes so the 5-minute window holds at least 100 attempts.
2. Deploy the `records-drillbad` digest, then poll alerts every 5 s with a 10-minute bound.
3. When the alert fires, follow `docs/runbooks/incident.md`: run `platform rollback records`, the same command a person would run.
4. Observe until KTD13's recovery rule completes or fails, then build the report.
5. The report states each phase's attempt counts, failures, latency distribution and SLI values, and labels them "drill measurement, not an SLO result".

**Test scenarios:**
- Report builder on a synthetic JSONL plus recorded alert polls computes the expected fault, first-failure, alert, recovery and window-completion times.
- A window with 19 attempts resets the clean-window count.
- A drill where the alert never fires within 10 minutes still rolls back and the report's outcome is `FAIL: alert_not_fired`.
- A Prometheus restart during the run (changed `process_start_time_seconds`) marks the report invalid.
- A JSONL and Prometheus count mismatch above 1% is flagged in the report.

**Verification:** Two real runs recorded under `docs/evidence/runs/`, summarized in `docs/evidence/m3.md` with their variation.

### U13. Restore drill

**Goal:** `make restore-drill` proves a backup is usable and measures RTO and RPO.

**Requirements:** R22, R23, R24, R25; AE5; KTD14, KTD15.

**Dependencies:** U9, U11.

**Note (M0 review, team lead):** `restore-db` reads its superuser password from its own secrets volume (or a volume subpath) that holds only that password, not from all of `ops-secrets`, which also holds the `platform_ops` password and the node admin token. `pg_dump` of the records database runs as `platform_ops` with only the ID13 grants, and that is part of what this unit verifies.

**Files:** `drills/restore/drill.go`, `drills/restore/config.yaml` (RTO 10 min and RPO 5 min targets, failure delay 60 s), `drills/restore/checksum.go`, `drills/restore/checksum_test.go`, `internal/contracts/backup.go`, `internal/report/restore.go`, `internal/report/restore_test.go`, `docs/runbooks/restore.md`, `Makefile` (`restore-drill`, `purge-backups`, host-step wait loop), `compose.yaml` (`restore-db`).

**Test scenarios:**
- The logical checksum of the same rows is identical on source and target and changes when one payload byte or one receipt hash changes.
- Covers AE5. An artifact with one flipped byte fails the artifact-checksum check, and the drill declares no recovery.
- Covers AE5. A backup manifest naming schema version 2 against a version 1 target fails verification before restore.
- A restore with one record deleted after load (test hook) fails the count and checksum checks and names the missing ID.
- The replay of an acknowledged write against `records-restore` returns the original receipt, and a new write succeeds with an ID above the restored sequence.
- The drain step aborts when in-flight writes stay above 0 for 10 s.
- `pg_restore` with `--exit-on-error --single-transaction` succeeds after the node's role setup on `restore-db`, and fails (with no partial load) when the role setup is skipped (negative control, run once and recorded).
- After the drill, `records-restore` and `restore-db` are gone and the inventory lists the backup artifact as retained.

**Verification:** Two real runs recorded, each with RTO and RPO against the declared targets, the restore point and the list of missing acknowledged IDs.

### U14. Database outage and credential rotation drills

**Goal:** Show bounded, observable errors and a measured recovery for a DB outage and a credential rotation.

**Requirements:** R21; KTD9, KTD13.

**Dependencies:** U9, U11.

**Files:** `drills/fault/db_outage.go`, `drills/fault/rotation.go`, `drills/fault/config.yaml`, `internal/report/fault.go`, `internal/report/fault_test.go`, `Makefile` (`fault-drill`).

**Approach:**
1. DB outage: under load, the driver requests the stop, and the Makefile stops `postgres` for 30 s and starts it again (KTD5). The report gives failures during the outage, the first success after restart, and pool recovery time; readiness goes to 503 and the node keeps the release serving (KTD2).
2. Rotation: under load, `platform secret rotate records-db-app`. The report gives failures during rotation (target 0) and the time to the new version serving.

**Test scenarios:**
- The fault report builder counts outage-window failures and finds the first success after the outage on a synthetic JSONL.
- After rotation, a connection with the retired password is refused.

**Verification:** One run of each recorded in `docs/evidence/m3.md`.

### Phase R1: local release

Exit evidence (`docs/evidence/r1.md`): `make ci` passes from a clean tree; the release checklist is filled in, with every local item backed by an evidence link and every Kubernetes, AWS and hosted-CI item marked pending with its blocker.

### U15. Local CI, runbooks, README and release report

**Goal:** Package the first local release with honest scope.

**Requirements:** R1, R2, R6, R27; KTD20.

**Dependencies:** U12, U13, U14.

**Files:** `scripts/ci.sh`, `.github/workflows/ci.yml`, `README.md`, `docs/runbooks/{deploy,interrupted-operations}.md`, `docs/decisions/0004-schema-compatibility.md`, `docs/decisions/0005-ownership-and-controller-boundaries.md`, `docs/release/v0.1.0-local.md`, `LICENSE`.

**Approach:**
1. `scripts/ci.sh` runs, in order and with output to files: `check-compose`, format and lint, unit tests, integration tests, manifest fixtures, Helm render and kubeconform, `promtool` tests, `actionlint`, and the e2e lifecycle smoke under the run lease.
2. README: problem, supported scope, actual status, quick start, expected output, resource needs, cleanup, limitations, and the implemented/pending checklist.
3. The release report follows the source README's evidence list: commit, configuration and fixture hashes, versions, hardware, commands, windows, outcomes and failures.

**Test expectation:** none -- packaging and documentation; proven by `make ci` and the release checklist.

**Verification:** `make ci` exit 0 recorded; checklist complete.

### Milestone 4 (AWS): pending

No units in this plan. Terraform, the state backend, identities, ingress, RDS, Secrets Manager, declared-resource policy checks, drift and lock tests wait for an AWS account and credentials (B2). The release report lists each source test-matrix row for AWS as pending.

---

## Verification Contract

- `make check-compose`: every service's caps, labels, user, privilege, network mode and mounts (KTD16).
- `make test`: unit tests in `dev`, including manifest fixtures, canonical JSON, node state machine, report builders.
- `make test-integration`: PostgreSQL-backed tests (U5, U6 parts).
- `make lint`: `gofmt` check, `go vet`, `golangci-lint`.
- `make helm-check`: render plus kubeconform on the vendored schemas.
- `make rules-test`: `promtool check` and `test rules`.
- `make demo`, `make incident-drill`, `make restore-drill`, `make fault-drill`: one at a time, each under the run lease, output to files.
- `scripts/fresh-clone.sh`: clean-clone lifecycle.
- `make ci`: everything above except the drills and the fresh clone.

A check counts as passed only when its command exited 0 in a recorded run whose evidence file shows the commit and a clean tree. Drill reports must come from `platform report`, never from hand-written numbers.

## Definition of Done

- Each milestone's exit evidence exists in `docs/evidence/` and was produced by the commands above at a recorded commit.
- The R-IDs map to passing tests or recorded drill evidence; R2's pending items appear in README, STATUS and the release report.
- `scripts/check-compose.sh` passes and no service is privileged, on the host network, or has the Docker socket.
- `make clean` leaves only the inventoried retained objects.
- No dead-end or experimental code from abandoned approaches remains in the tree.
- `CH/STATUS.md` and `CH/BLOCKERS.md` reflect the final state, and `scripts/sync-docs.sh CH cloud-developer-platform` has run.

---

## Risks & Dependencies

| Risk | Mitigation |
|---|---|
| The local node is a home-made runtime; a bug in it could look like a service bug | Its state machine and extraction are tested on their own (U6); status always shows phase and reason codes |
| Drills take 15-25 minutes each and share the host with other tracks | Run lease (KTD5), fixed caps, drills only at milestone verification, two runs each |
| Tool versions churn (Helm 4, go-containerregistry SSRF guard, Go trixie tag) | Pins and fallbacks in KTD8, KTD17 and Assumptions; U1/U2 confirm before later units depend on them |
| A local result is mistaken for a Kubernetes or AWS result | R2 labelling, ADR 0002, release report sections per environment |
| Disk use from extracted rootfs and registry blobs | Destroy removes rootfs; blob storage is inventoried and removed by `make clean` |

## Scope Boundaries (planning)

Considered and not built:

- Alertmanager and notification routing: the alert's state in Prometheus is enough evidence for R19; would change if paging becomes a requirement.
- Registry garbage collection during the stack's life: blobs are small and `make clean` removes them; would change if disk use becomes a problem.
- cgroup-based resource enforcement on the local node: impossible without privilege; the Kubernetes path covers it (B1).
- Registry authentication: pushing an image executes nothing by itself, and deploys need the node admin token (KTD1); would change if the registry were reachable beyond the compose network.
- Process isolation between releases and the node's secret store: impossible without namespaces; labelled `not isolated (local node)` (KTD1) and covered by the Kubernetes path (B1).

### Deferred to Follow-Up Work

- Second sample service and contract versioning (source milestone 5), then the serving handoff (milestone 6), in a later plan.
- Milestone 4 AWS integration once B2 clears.
- Installing the chart on `kind` once B1 clears.

## Sources & Research

- `Docs/Requirements/CH/Projects/cloud-developer-platform.md` (workspace-relative): contracts, test matrix, SLIs, restore drill, release checklist.
- Lessons (workspace-relative): `KW/agentic-code-reviewer/docs/solutions/build-errors/ntfs-mount-hides-missing-exec-bit.md` (KTD18), `KW/agentic-code-reviewer/docs/solutions/workflow-issues/evidence-must-prove-what-it-claims.md` (KTD19), `JH/workflow-management-app/docs/solutions/workflow-issues/one-playwright-runner-at-a-time-on-the-shared-e2e-database.md` (KTD5), `JH/workflow-management-app/docs/solutions/database-issues/retries-hide-lock-order-deadlocks-in-concurrency-tests.md` (KTD10, U5), `KW/agentic-code-reviewer/compose.yaml` and `scripts/check-compose.sh` (U1).
- Versions checked 2026-10-12: Go 1.27.2 (go.dev/dl), ko 0.19.1, go-containerregistry 0.22.1, distribution 3.1.2, Helm 4.3.0 and 3.22.0, kubeconform 0.8.0, PostgreSQL 18.6 and 17.11, Prometheus 3.15.0, Grafana 13.2.3, golangci-lint 2.14.0, pgx 5.11.0 (project release pages).
- `ko` daemonless builds, `--insecure-registry`, `SOURCE_DATE_EPOCH`: ko.build/reference/ko_build. `mutate.Extract` behavior: pkg.go.dev/github.com/google/go-containerregistry/pkg/v1/mutate. Prometheus `for:`, `ALERTS`, `/api/v1/alerts`, `absent_over_time`: prometheus.io docs. `pg_dump` snapshot consistency and client/server version rule: postgresql.org/docs/current/app-pgdump.html.
