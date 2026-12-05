# Database outage drill fault-outage-20261013t000719z-2753379

Outcome: **PASS**. Scope: local. Every figure is a drill measurement, not an SLO result.

| | |
|---|---|
| Fault start | 2026-10-13T00:08:25.292Z |
| Fault end | 2026-10-13T00:09:04.100Z |
| Failed valid attempts | 65 (bound 120), by outcome http_error 65 |
| First and last failure (start) | 2026-10-13T00:08:26.287Z, 2026-10-13T00:08:58.288Z |
| Failures outside the fault | 0 |
| First success after the fault | 2026-10-13T00:09:04.287Z |
| Recovery (first success after the fault ended) | 0.2 s |
| First success after the last failure | 2026-10-13T00:08:58.787Z |
| Impact (fault start to that success) | 33.5 s |

## Checks

| Check | Pass | Detail |
|---|---|---|
| readiness answered 503 during the outage | true | /readyz through the proxy, once a second: map[503:24] (0 = no answer) |
| the release kept serving | true | serving records/r1 before, records/r1 after; proxy target "http://127.0.0.1:20000" |

## Steps (UTC)

| Step | Time |
|---|---|
| postgres started and healthy (host done) | 2026-10-13T00:09:04.100Z |
| postgres stopped (host done) | 2026-10-13T00:08:26.194Z |

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| before the fault | 2026-10-13T00:07:25.286Z | 2026-10-13T00:08:25.292Z | 120 | 0 | 2 | 100.00% | 100.00% | 1 / 38 / 78 / 78 | ok 120, invalid 2 |
| fault | 2026-10-13T00:08:25.292Z | 2026-10-13T00:09:04.100Z | 77 | 65 | 1 | 15.58% | 16.88% | 279 / 280 / 291 / 291 | ok 12, http_error 65, invalid 1 |
| after the fault | 2026-10-13T00:09:04.100Z | 2026-10-13T00:10:04.524Z | 121 | 0 | 2 | 100.00% | 100.00% | 1 / 37 / 68 / 78 | ok 121, invalid 2 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 253 | 253 | false |
| http_error | 65 | 65 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 5 | 5 | false |

## Conditions

| | |
|---|---|
| bounds | at most 120 failed valid attempts, all between the stop and the first success; first success within 60 s of the start |
| commit | e2b5873b6ed7a8e9ac19094818749780ad93e0fb |
| cpus (nproc) | 12 |
| go | go version go1.27.2 linux/amd64 |
| kernel | Linux 6.8.0-138-generic x86_64 |
| kind | fault-outage |
| load | open loop, 2 valid attempts per second (KTD11) |
| memory (MemTotal) | 24392428 kB |
| observation | 60 s warm-up, 60 s after the start |
| outage | docker compose stop postgres, 30 s after it is done docker compose up --wait postgres (host steps; the restart is accepted into the container baseline); the fault runs from the stop request to the healthy start |
| run | fault-outage-20261013t000719z-2753379 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| tree changes (git status --porcelain lines) | 0 |
| write limits | the service's 5 s write deadline and 4 s lock timeout; the client's 2 s timeout |
