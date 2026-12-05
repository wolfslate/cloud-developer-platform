# Incident drill incident-20261012t231130z-2218721

Outcome: **PASS**. Scope: local. Every figure is a drill measurement, not an SLO result.

## Timeline (UTC; seconds from the fault)

| Event | Time | Seconds |
|---|---|---|
| Load started | 2026-10-12T23:11:37.593Z | - |
| Fault: bad release records/r2 switched in | 2026-10-12T23:17:39.251Z | 0.0 |
| First failed valid request (start) | 2026-10-12T23:17:41.094Z | 1.8 |
| Alert rule active (pending since) | 2026-10-12T23:18:50.296Z | 71.0 |
| Alert firing (first poll that showed it) | 2026-10-12T23:19:54.988Z | 135.7 |
| `platform rollback records` run | 2026-10-12T23:19:54.989Z | 135.7 |
| Recovery action: rollback release records/r3 switched in | 2026-10-12T23:19:56.746Z | 137.5 |
| Recovered: end of 5 consecutive clean 1m0s windows | 2026-10-12T23:24:56.746Z | 437.5 |
| Load stopped | 2026-10-12T23:25:02.523Z | - |

Alert polls: 87, every 5s.

## Recovery windows

| Start | Valid | Failed | Clean | Clean in a row |
|---|---|---|---|---|
| 2026-10-12T23:19:56.746Z | 120 | 0 | true | 1 |
| 2026-10-12T23:20:56.746Z | 120 | 0 | true | 2 |
| 2026-10-12T23:21:56.746Z | 120 | 0 | true | 3 |
| 2026-10-12T23:22:56.746Z | 120 | 0 | true | 4 |
| 2026-10-12T23:23:56.746Z | 120 | 0 | true | 5 |

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| warmup | 2026-10-12T23:11:37.593Z | 2026-10-12T23:17:39.251Z | 723 | 0 | 12 | 100.00% | 100.00% | 1 / 8 / 87 / 100 | ok 723, invalid 12 |
| fault | 2026-10-12T23:17:39.251Z | 2026-10-12T23:19:56.746Z | 275 | 68 | 4 | 75.27% | 100.00% | 3 / 40 / 90 / 91 | ok 207, http_error 68, invalid 4 |
| recovery | 2026-10-12T23:19:56.746Z | 2026-10-12T23:24:56.746Z | 600 | 0 | 10 | 100.00% | 100.00% | 3 / 40 / 89 / 189 | ok 600, invalid 10 |
| whole run | 2026-10-12T23:11:37.593Z | 2026-10-12T23:25:02.524Z | 1609 | 68 | 26 | 95.77% | 100.00% | 2 / 38 / 89 / 189 | ok 1541, http_error 68, invalid 26 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 1541 | 1541 | false |
| http_error | 68 | 68 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 26 | 26 | false |

## Conditions

| | |
|---|---|
| alert rule | RecordsFailureRatioHigh: failures > 5% of valid attempts in 5 m with >= 100 valid attempts, for 1 m; evaluated every 15 s, scraped every 5 s (KTD12) |
| bad manifest hash | sha256:144fd467b3e77cf2ec04611bc8aa09a80f7f2c1dd0da4ba15dd332bdb1849cad |
| bad release image | sha256:5f6d955c5bf01fae0a22e7bd68549be45f6ab9483b35ce94ccb174974fac1ba1 |
| clock authority | fault and recovery action: the node's switching timestamps; first failure: JSONL start_ts; alert: first firing poll (KTD13) |
| commit | 33e2840db6edda7de6e3b3aa11e662644d375fc2 |
| cpus (nproc) | 12 |
| credential, limits | not isolated, declared not enforced (local node, ADR 0002) |
| go | go version go1.27.2 linux/amd64 |
| good manifest hash | sha256:c9f07143efeebddb0515b0f19992f33638f445fedf770c6b65705e4ca2c0d17f |
| good release image | sha256:1b80fcaf96e7a558e16880018c2c3af10d296eb82fec38b775ba29e2587e5013 |
| grafana, prometheus | dashboard uid records; alerts from /api/v1/alerts |
| kernel | Linux 6.8.0-138-generic x86_64 |
| kind | incident |
| load | open loop, 2 valid attempts per second, at most 8 in flight, 2 s timeout, no retries, 1 invalid request per 30 s (KTD11) |
| memory (MemTotal) | 24392428 kB |
| observation | alert polled every 5 s for at most 600 s; recovery windows of 60 s, 5 clean in a row, at least 20 valid attempts each, bound 900 s |
| prometheus start | 1791846379.880 before, 1791846379.880 after |
| proposed targets | success 99.9% of valid requests succeed, over 30 days; latency 99% of valid requests complete within 250 ms, over 30 days (not evaluated by a drill) |
| report built from | attempts.jsonl, alert-polls.jsonl, timeline.json (rebuild: drill report incident-20261012t231130z-2218721) |
| run | incident-20261012t231130z-2218721 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| tree changes (git status --porcelain lines) | 0 |
| warm-up | 360 s |
