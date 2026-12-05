# Incident drill incident-20261012t234936z-2543944

Outcome: **PASS**. Scope: local. Every figure is a drill measurement, not an SLO result.

## Timeline (UTC; seconds from the fault)

| Event | Time | Seconds |
|---|---|---|
| Load started | 2026-10-12T23:49:43.350Z | - |
| Fault: bad release records/r2 switched in | 2026-10-12T23:55:44.694Z | 0.0 |
| First failed valid request (start) | 2026-10-12T23:55:46.351Z | 1.7 |
| Alert rule active (pending since) | 2026-10-12T23:56:50.296Z | 65.6 |
| Alert firing (first poll that showed it) | 2026-10-12T23:57:50.753Z | 126.1 |
| `platform rollback records` run | 2026-10-12T23:57:50.754Z | 126.1 |
| Recovery action: rollback release records/r3 switched in | 2026-10-12T23:57:51.899Z | 127.2 |
| Recovered: end of 5 consecutive clean 1m0s windows | 2026-10-13T00:02:51.899Z | 427.2 |
| Load stopped | 2026-10-13T00:02:57.421Z | - |

Alert polls: 85, every 5s.

## Recovery windows

| Start | Valid | Failed | Clean | Clean in a row |
|---|---|---|---|---|
| 2026-10-12T23:57:51.899Z | 120 | 0 | true | 1 |
| 2026-10-12T23:58:51.899Z | 120 | 0 | true | 2 |
| 2026-10-12T23:59:51.899Z | 120 | 0 | true | 3 |
| 2026-10-13T00:00:51.899Z | 120 | 0 | true | 4 |
| 2026-10-13T00:01:51.899Z | 120 | 0 | true | 5 |

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| warmup | 2026-10-12T23:49:43.350Z | 2026-10-12T23:55:44.694Z | 722 | 0 | 12 | 100.00% | 100.00% | 2 / 4 / 14 / 30 | ok 722, invalid 12 |
| fault | 2026-10-12T23:55:44.694Z | 2026-10-12T23:57:51.899Z | 255 | 63 | 4 | 75.29% | 100.00% | 2 / 4 / 27 / 36 | ok 192, http_error 63, invalid 4 |
| recovery | 2026-10-12T23:57:51.899Z | 2026-10-13T00:02:51.899Z | 600 | 0 | 10 | 100.00% | 100.00% | 2 / 12 / 75 / 213 | ok 600, invalid 10 |
| whole run | 2026-10-12T23:49:43.350Z | 2026-10-13T00:02:57.422Z | 1588 | 63 | 26 | 96.03% | 100.00% | 2 / 5 / 53 / 213 | ok 1525, http_error 63, invalid 26 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 1525 | 1525 | false |
| http_error | 63 | 63 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 26 | 26 | false |

## Conditions

| | |
|---|---|
| alert rule | RecordsFailureRatioHigh: failures > 5% of valid attempts in 5 m with >= 100 valid attempts, for 1 m; evaluated every 15 s, scraped every 5 s (KTD12) |
| bad manifest hash | sha256:1495a8bdb2fa20e127831eeb1de99a384bb15133bb17fde2fc0cdef0b3f61942 |
| bad release image | sha256:4cf7dee3c409593e3050a481d46893e077e3eee6aa468fe1fc932b33260ab241 |
| clock authority | fault and recovery action: the node's switching timestamps; first failure: JSONL start_ts; alert: first firing poll (KTD13) |
| commit | e2b5873b6ed7a8e9ac19094818749780ad93e0fb |
| cpus (nproc) | 12 |
| credential, limits | not isolated, declared not enforced (local node, ADR 0002) |
| go | go version go1.27.2 linux/amd64 |
| good manifest hash | sha256:52fa55ff4f95f603ff98197cc9a2b7b197c7f2dde221be3199c12da65c716166 |
| good release image | sha256:6a45236246496fe60824cbc62963f1865a35ec32480c7f959a3779cc9f32a4d5 |
| grafana, prometheus | dashboard uid records; alerts from /api/v1/alerts |
| kernel | Linux 6.8.0-138-generic x86_64 |
| kind | incident |
| load | open loop, 2 valid attempts per second, at most 8 in flight, 2 s timeout, no retries, 1 invalid request per 30 s (KTD11) |
| memory (MemTotal) | 24392428 kB |
| observation | alert polled every 5 s for at most 600 s; recovery windows of 60 s, 5 clean in a row, at least 20 valid attempts each, bound 900 s |
| prometheus start | 1791848698.800 before, 1791848698.800 after |
| proposed targets | success 99.9% of valid requests succeed, over 30 days; latency 99% of valid requests complete within 250 ms, over 30 days (not evaluated by a drill) |
| report built from | attempts.jsonl, alert-polls.jsonl, timeline.json (rebuild: drill report incident-20261012t234936z-2543944) |
| run | incident-20261012t234936z-2543944 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| tree changes (git status --porcelain lines) | 0 |
| warm-up | 360 s |
