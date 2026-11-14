# Database outage drill fault-outage-20261012t173117z-2850409

Outcome: **FAIL: failures_outside_the_fault**. Scope: local. Every figure is a drill measurement, not an SLO result.

| | |
|---|---|
| Fault start | 2026-10-12T17:32:23.248Z |
| Fault end | 2026-10-12T17:33:00.491Z |
| Failed valid attempts | 64 (bound 120), by outcome http_error 64 |
| First and last failure (start) | 2026-10-12T17:32:23.168Z, 2026-10-12T17:32:54.669Z |
| Failures outside the fault | 1 |
| First success after the fault | 2026-10-12T17:33:00.669Z |
| Recovery (first success after the fault ended) | 0.2 s |
| First success after the last failure | 2026-10-12T17:32:55.169Z |
| Impact (fault start to that success) | 31.9 s |

## Checks

| Check | Pass | Detail |
|---|---|---|
| readiness answered 503 during the outage | true | /readyz through the proxy, once a second: map[503:24] (0 = no answer) |
| the release kept serving | true | serving records/r1 before, records/r1 after; proxy target "http://127.0.0.1:20000" |

## Steps (UTC)

| Step | Time |
|---|---|
| stop requested | 2026-10-12T17:32:22.173Z |

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| before the fault | 2026-10-12T17:31:22.168Z | 2026-10-12T17:32:23.248Z | 122 | 1 | 2 | 99.18% | 100.00% | 2 / 77 / 81 / 82 | ok 121, http_error 1, invalid 2 |
| fault | 2026-10-12T17:32:23.248Z | 2026-10-12T17:33:00.491Z | 74 | 63 | 1 | 14.86% | 66.22% | 215 / 270 / 321 / 321 | ok 11, http_error 63, invalid 1 |
| after the fault | 2026-10-12T17:33:00.491Z | 2026-10-12T17:34:01.016Z | 121 | 0 | 2 | 100.00% | 100.00% | 3 / 5 / 73 / 100 | ok 121, invalid 2 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 253 | 253 | false |
| http_error | 64 | 64 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 5 | 5 | false |

## Conditions

| | |
|---|---|
| bounds | at most 120 failed valid attempts, all between the stop and the first success; first success within 60 s of the start |
| commit | 376f8e154cc07ebab538dcfe90eab10885077107 |
| cpus (nproc) | 12 |
| go | go version go1.27.2 linux/amd64 |
| kernel | Linux 6.8.0-138-generic x86_64 |
| kind | fault-outage |
| load | open loop, 2 valid attempts per second (KTD11) |
| memory (MemTotal) | 24392428 kB |
| observation | 60 s warm-up, 60 s after the start |
| outage | docker compose stop postgres for 30 s, then start (host steps; the postgres restart is accepted into the container baseline) |
| run | fault-outage-20261012t173117z-2850409 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| tree changes (git status --porcelain lines) | 0 |
| write limits | the service's 5 s write deadline and 4 s lock timeout; the client's 2 s timeout |
