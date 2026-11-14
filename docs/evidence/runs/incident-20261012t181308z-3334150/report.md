# Incident drill incident-20261012t181308z-3334150

Outcome: **PASS**. Scope: local. Every figure is a drill measurement, not an SLO result.

## Timeline (UTC; seconds from the fault)

| Event | Time | Seconds |
|---|---|---|
| Load started | 2026-10-12T18:13:16.274Z | - |
| Fault: bad release records/r2 switched in | 2026-10-12T18:19:17.400Z | 0.0 |
| First failed valid request (start) | 2026-10-12T18:19:19.275Z | 1.9 |
| Alert rule active (pending since) | 2026-10-12T18:20:35.296Z | 77.9 |
| Alert firing (first poll that showed it) | 2026-10-12T18:21:37.713Z | 140.3 |
| `platform rollback records` run | 2026-10-12T18:21:37.717Z | 140.3 |
| Recovery action: rollback release records/r3 switched in | 2026-10-12T18:21:39.190Z | 141.8 |
| Recovered: end of 5 consecutive clean 1m0s windows | 2026-10-12T18:26:39.190Z | 441.8 |
| Load stopped | 2026-10-12T18:26:45.576Z | - |

Alert polls: 88, every 5s.

## Recovery windows

| Start | Valid | Failed | Clean | Clean in a row |
|---|---|---|---|---|
| 2026-10-12T18:21:39.190Z | 120 | 0 | true | 1 |
| 2026-10-12T18:22:39.190Z | 120 | 0 | true | 2 |
| 2026-10-12T18:23:39.190Z | 120 | 0 | true | 3 |
| 2026-10-12T18:24:39.190Z | 120 | 0 | true | 4 |
| 2026-10-12T18:25:39.190Z | 120 | 0 | true | 5 |

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| warmup | 2026-10-12T18:13:16.274Z | 2026-10-12T18:19:17.400Z | 722 | 0 | 12 | 100.00% | 100.00% | 2 / 43 / 79 / 100 | ok 722, invalid 12 |
| fault | 2026-10-12T18:19:17.400Z | 2026-10-12T18:21:39.190Z | 283 | 70 | 4 | 75.27% | 100.00% | 1 / 4 / 53 / 57 | ok 213, http_error 70, invalid 4 |
| recovery | 2026-10-12T18:21:39.190Z | 2026-10-12T18:26:39.190Z | 600 | 0 | 10 | 100.00% | 100.00% | 2 / 38 / 71 / 81 | ok 600, invalid 10 |
| whole run | 2026-10-12T18:13:16.274Z | 2026-10-12T18:26:45.577Z | 1618 | 70 | 26 | 95.67% | 100.00% | 2 / 38 / 76 / 100 | ok 1548, http_error 70, invalid 26 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 1548 | 1548 | false |
| http_error | 70 | 70 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 26 | 26 | false |

## Conditions

| | |
|---|---|
| alert rule | RecordsFailureRatioHigh: failures > 5% of valid attempts in 5 m with >= 100 valid attempts, for 1 m; evaluated every 15 s, scraped every 5 s (KTD12) |
| bad manifest hash | sha256:7688e8c381fa6b43388a916c70556d711b28c32705a2c702ee6fdd69f47a1607 |
| bad release image | sha256:9160ec135edf1726e17a1b7cd77f24e43c25bd33ee5212550cd4c47a51a391f3 |
| clock authority | fault and recovery action: the node's switching timestamps; first failure: JSONL start_ts; alert: first firing poll (KTD13) |
| commit | 88a8f185aec729e445ccccc614011e24d140500b |
| cpus (nproc) | 12 |
| credential, limits | not isolated, declared not enforced (local node, ADR 0002) |
| go | go version go1.27.2 linux/amd64 |
| good manifest hash | sha256:ff73f70504e729f2d61b5d422ce7d12cd49d2f5d598c73c67899496057be247e |
| good release image | sha256:7bd9048d829bcf8306d78e55907b6e4212e05b65a8b9c4b1011f06c2b189d6f1 |
| grafana, prometheus | dashboard uid records; alerts from /api/v1/alerts |
| kernel | Linux 6.8.0-138-generic x86_64 |
| kind | incident |
| load | open loop, 2 valid attempts per second, at most 8 in flight, 2 s timeout, no retries, 1 invalid request per 30 s (KTD11) |
| memory (MemTotal) | 24392428 kB |
| observation | alert polled every 5 s for at most 600 s; recovery windows of 60 s, 5 clean in a row, at least 20 valid attempts each, bound 900 s |
| prometheus start | 1791827230.860 before, 1791827230.860 after |
| proposed targets | success 99.9% of valid requests succeed, over 30 days; latency 99% of valid requests complete within 250 ms, over 30 days (not evaluated by a drill) |
| report built from | attempts.jsonl, alert-polls.jsonl, timeline.json (rebuild: drill report incident-20261012t181308z-3334150) |
| run | incident-20261012t181308z-3334150 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| tree changes (git status --porcelain lines) | 0 |
| warm-up | 360 s |
