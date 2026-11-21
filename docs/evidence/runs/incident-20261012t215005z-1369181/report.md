# Incident drill incident-20261012t215005z-1369181

Outcome: **PASS**. Scope: local. Every figure is a drill measurement, not an SLO result.

## Timeline (UTC; seconds from the fault)

| Event | Time | Seconds |
|---|---|---|
| Load started | 2026-10-12T21:50:13.018Z | - |
| Fault: bad release records/r2 switched in | 2026-10-12T21:56:14.070Z | 0.0 |
| First failed valid request (start) | 2026-10-12T21:56:16.019Z | 1.9 |
| Alert rule active (pending since) | 2026-10-12T21:57:20.296Z | 66.2 |
| Alert firing (first poll that showed it) | 2026-10-12T21:58:24.381Z | 130.3 |
| `platform rollback records` run | 2026-10-12T21:58:24.381Z | 130.3 |
| Recovery action: rollback release records/r3 switched in | 2026-10-12T21:58:25.424Z | 131.4 |
| Recovered: end of 5 consecutive clean 1m0s windows | 2026-10-12T22:03:25.424Z | 431.4 |
| Load stopped | 2026-10-12T22:03:30.872Z | - |

Alert polls: 86, every 5s.

## Recovery windows

| Start | Valid | Failed | Clean | Clean in a row |
|---|---|---|---|---|
| 2026-10-12T21:58:25.424Z | 120 | 0 | true | 1 |
| 2026-10-12T21:59:25.424Z | 120 | 0 | true | 2 |
| 2026-10-12T22:00:25.424Z | 120 | 0 | true | 3 |
| 2026-10-12T22:01:25.424Z | 120 | 0 | true | 4 |
| 2026-10-12T22:02:25.424Z | 120 | 0 | true | 5 |

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| warmup | 2026-10-12T21:50:13.018Z | 2026-10-12T21:56:14.070Z | 722 | 0 | 12 | 100.00% | 100.00% | 1 / 31 / 74 / 80 | ok 722, invalid 12 |
| fault | 2026-10-12T21:56:14.070Z | 2026-10-12T21:58:25.424Z | 262 | 65 | 4 | 75.19% | 100.00% | 1 / 39 / 81 / 90 | ok 197, http_error 65, invalid 4 |
| recovery | 2026-10-12T21:58:25.424Z | 2026-10-12T22:03:25.424Z | 600 | 0 | 10 | 100.00% | 100.00% | 1 / 9 / 73 / 80 | ok 600, invalid 10 |
| whole run | 2026-10-12T21:50:13.018Z | 2026-10-12T22:03:30.873Z | 1595 | 65 | 26 | 95.92% | 100.00% | 1 / 37 / 75 / 90 | ok 1530, http_error 65, invalid 26 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 1530 | 1530 | false |
| http_error | 65 | 65 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 26 | 26 | false |

## Conditions

| | |
|---|---|
| alert rule | RecordsFailureRatioHigh: failures > 5% of valid attempts in 5 m with >= 100 valid attempts, for 1 m; evaluated every 15 s, scraped every 5 s (KTD12) |
| bad manifest hash | sha256:8f3c7aef0493db0b23b9ef5eb2e47614757f415793cf617989b8b0a59bb2516e |
| bad release image | sha256:4e7ba3b7e805ddfa545aad1ad7cbfbeb319ff66ac32378ed998866f3716aa5e8 |
| clock authority | fault and recovery action: the node's switching timestamps; first failure: JSONL start_ts; alert: first firing poll (KTD13) |
| commit | 84b7d9b693eb78f06d636aac005b81d384fc76a6 |
| cpus (nproc) | 12 |
| credential, limits | not isolated, declared not enforced (local node, ADR 0002) |
| go | go version go1.27.2 linux/amd64 |
| good manifest hash | sha256:2a386dc1fecb640ba2bd4e14aa00b8579f733274c9572f00e7536d9845360d9d |
| good release image | sha256:129e697ef2d04fc6d006eb5110169e42016c9836b554e4614fb3ab3d3f537896 |
| grafana, prometheus | dashboard uid records; alerts from /api/v1/alerts |
| kernel | Linux 6.8.0-138-generic x86_64 |
| kind | incident |
| load | open loop, 2 valid attempts per second, at most 8 in flight, 2 s timeout, no retries, 1 invalid request per 30 s (KTD11) |
| memory (MemTotal) | 24392428 kB |
| observation | alert polled every 5 s for at most 600 s; recovery windows of 60 s, 5 clean in a row, at least 20 valid attempts each, bound 900 s |
| prometheus start | 1791840393.250 before, 1791840393.250 after |
| proposed targets | success 99.9% of valid requests succeed, over 30 days; latency 99% of valid requests complete within 250 ms, over 30 days (not evaluated by a drill) |
| report built from | attempts.jsonl, alert-polls.jsonl, timeline.json (rebuild: drill report incident-20261012t215005z-1369181) |
| run | incident-20261012t215005z-1369181 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| tree changes (git status --porcelain lines) | 0 |
| warm-up | 360 s |
