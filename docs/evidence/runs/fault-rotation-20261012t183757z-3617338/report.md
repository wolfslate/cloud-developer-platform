# Credential rotation drill fault-rotation-20261012t183757z-3617338

Outcome: **PASS**. Scope: local. Every figure is a drill measurement, not an SLO result.

| | |
|---|---|
| Fault start | 2026-10-12T18:39:04.127Z |
| Fault end | 2026-10-12T18:39:04.993Z |
| Failed valid attempts | 0 (bound 0), by outcome  |
| First and last failure (start) | none, none |
| Failures outside the fault | 0 |
| First success after the fault | 2026-10-12T18:39:05.122Z |
| Recovery (first success after the fault ended) | 0.1 s |
| First success after the last failure | none |
| Impact (fault start to that success) | none |

## Checks

| Check | Pass | Detail |
|---|---|---|
| rotation release serving | true | records/r2 kind rotation from records/r1 |
| secret version advanced | true | 1 before, 2 after |
| retired member refused | true | member records_app_a with its previous password: refused true, SQLSTATE 28P01, at 2026-10-12T18:39:10.014Z (the node's own check, ID76) |

## Steps (UTC)

| Step | Time |
|---|---|
| rotation release records/r2 switched in | 2026-10-12T18:39:04.993Z |

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| before the fault | 2026-10-12T18:38:04.121Z | 2026-10-12T18:39:04.127Z | 120 | 0 | 2 | 100.00% | 100.00% | 3 / 40 / 72 / 75 | ok 120, invalid 2 |
| fault | 2026-10-12T18:39:04.127Z | 2026-10-12T18:39:04.993Z | 1 | 0 | 0 | 100.00% | 100.00% | 37 / 37 / 37 / 37 | ok 1 |
| after the fault | 2026-10-12T18:39:04.993Z | 2026-10-12T18:40:10.391Z | 131 | 0 | 2 | 100.00% | 100.00% | 1 / 38 / 70 / 70 | ok 131, invalid 2 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 252 | 252 | false |
| http_error | 0 | 0 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 4 | 4 | false |

## Conditions

| | |
|---|---|
| bounds | at most 0 failed valid attempts (target 0) |
| commit | 88a8f185aec729e445ccccc614011e24d140500b |
| cpus (nproc) | 12 |
| go | go version go1.27.2 linux/amd64 |
| kernel | Linux 6.8.0-138-generic x86_64 |
| kind | fault-rotation |
| load | open loop, 2 valid attempts per second (KTD11) |
| memory (MemTotal) | 24392428 kB |
| observation | 60 s warm-up, 60 s after the switch |
| rotation | platform secret rotate records records-db-app: new password on the inactive member, a rotation release through the readiness gate, then the old member NOLOGIN with a random password (KTD9 step 6) |
| run | fault-rotation-20261012t183757z-3617338 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| tree changes (git status --porcelain lines) | 0 |
