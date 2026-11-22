# Credential rotation drill fault-rotation-20261012t233229z-2392227

Outcome: **PASS**. Scope: local. Every figure is a drill measurement, not an SLO result.

| | |
|---|---|
| Fault start | 2026-10-12T23:33:35.181Z |
| Fault end | 2026-10-12T23:33:36.279Z |
| Failed valid attempts | 0 (bound 0), by outcome  |
| First and last failure (start) | none, none |
| Failures outside the fault | 0 |
| First success after the fault | 2026-10-12T23:33:36.677Z |
| Recovery (first success after the fault ended) | 0.4 s |
| First success after the last failure | none |
| Impact (fault start to that success) | none |

## Checks

| Check | Pass | Detail |
|---|---|---|
| rotation release serving | true | records/r2 kind rotation from records/r1 |
| secret version advanced | true | 1 before, 2 after |
| retired member refused | true | member records_app_a (active before the rotation: records_app_a) with its previous password: refused true, SQLSTATE 28P01, at 2026-10-12T23:33:41.361Z, rotation started 2026-10-12T23:33:35.181Z (the node's own check, ID76) |

## Steps (UTC)

| Step | Time |
|---|---|
| rotation release records/r2 switched in | 2026-10-12T23:33:36.279Z |

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| before the fault | 2026-10-12T23:32:35.176Z | 2026-10-12T23:33:35.181Z | 120 | 0 | 2 | 100.00% | 100.00% | 1 / 37 / 75 / 76 | ok 120, invalid 2 |
| fault | 2026-10-12T23:33:35.181Z | 2026-10-12T23:33:36.279Z | 2 | 0 | 0 | 100.00% | 100.00% | 1 / 1 / 1 / 1 | ok 2 |
| after the fault | 2026-10-12T23:33:36.279Z | 2026-10-12T23:34:42.393Z | 132 | 0 | 2 | 100.00% | 100.00% | 1 / 37 / 67 / 68 | ok 132, invalid 2 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 254 | 254 | false |
| http_error | 0 | 0 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 4 | 4 | false |

## Conditions

| | |
|---|---|
| bounds | at most 0 failed valid attempts (target 0) |
| commit | 33e2840db6edda7de6e3b3aa11e662644d375fc2 |
| cpus (nproc) | 12 |
| go | go version go1.27.2 linux/amd64 |
| kernel | Linux 6.8.0-138-generic x86_64 |
| kind | fault-rotation |
| load | open loop, 2 valid attempts per second (KTD11) |
| memory (MemTotal) | 24392428 kB |
| observation | 60 s warm-up, 60 s after the switch |
| rotation | platform secret rotate records records-db-app: new password on the inactive member, a rotation release through the readiness gate, then the old member NOLOGIN with a random password (KTD9 step 6) |
| run | fault-rotation-20261012t233229z-2392227 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| tree changes (git status --porcelain lines) | 0 |
