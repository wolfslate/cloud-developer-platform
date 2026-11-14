# Incident drill incident-20261012t151724z-1323446

Outcome: **FAIL: alert_not_fired**. Scope: local. Every figure is a drill measurement, not an SLO result.

## Timeline (UTC; seconds from the fault)

| Event | Time | Seconds |
|---|---|---|
| Load started | 2026-10-12T15:17:31.472Z | - |
| Fault: bad release records/r2 switched in | 2026-10-12T15:23:32.848Z | 0.0 |
| First failed valid request (start) | 2026-10-12T15:23:34.474Z | 1.6 |
| Alert rule active (pending since) | none | - |
| Alert firing (first poll that showed it) | none | - |
| `platform rollback records` run | 2026-10-12T15:33:34.432Z | 601.6 |
| Recovery action: rollback release records/r3 switched in | 2026-10-12T15:33:35.458Z | 602.6 |
| Recovered: end of 5 consecutive clean 1m0s windows | 2026-10-12T15:38:35.458Z | 902.6 |
| Load stopped | 2026-10-12T15:38:42.696Z | - |

Alert polls: 179, every 5s.

## Recovery windows

| Start | Valid | Failed | Clean | Clean in a row |
|---|---|---|---|---|
| 2026-10-12T15:33:35.458Z | 120 | 0 | true | 1 |
| 2026-10-12T15:34:35.458Z | 120 | 0 | true | 2 |
| 2026-10-12T15:35:35.458Z | 120 | 0 | true | 3 |
| 2026-10-12T15:36:35.458Z | 120 | 0 | true | 4 |
| 2026-10-12T15:37:35.458Z | 120 | 0 | true | 5 |

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| warmup | 2026-10-12T15:17:31.472Z | 2026-10-12T15:23:32.848Z | 722 | 0 | 12 | 100.00% | 100.00% | 1 / 4 / 76 / 82 | ok 722, invalid 12 |
| fault | 2026-10-12T15:23:32.848Z | 2026-10-12T15:33:35.458Z | 1205 | 301 | 20 | 75.02% | 100.00% | 2 / 11 / 43 / 83 | ok 904, http_error 301, invalid 20 |
| recovery | 2026-10-12T15:33:35.458Z | 2026-10-12T15:38:35.458Z | 600 | 0 | 10 | 100.00% | 100.00% | 1 / 39 / 69 / 139 | ok 600, invalid 10 |
| whole run | 2026-10-12T15:17:31.472Z | 2026-10-12T15:38:42.697Z | 2542 | 301 | 42 | 88.16% | 100.00% | 1 / 22 / 69 / 139 | ok 2241, http_error 301, invalid 42 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 2241 | 2241 | false |
| http_error | 301 | 301 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 42 | 42 | false |

## Conditions

| | |
|---|---|
| alert rule | RecordsFailureRatioHigh: failures > 5% of valid attempts in 5 m with >= 100 valid attempts, for 1 m; evaluated every 15 s, scraped every 5 s (KTD12) |
| bad manifest hash | sha256:81eda2bf78925b6b2840473a95b16612da3c16948aa393b5bb7d869d345b50d3 |
| bad release image | sha256:93c0a81164626e803dde6d2e05d9ef2cfa0f4bbd54f1c87bc7d57fc4246d0608 |
| clock authority | fault and recovery action: the node's switching timestamps; first failure: JSONL start_ts; alert: first firing poll (KTD13) |
| commit | 55f79707159d13b2d9ceafecd70482a4b7181800 |
| cpus (nproc) | 12 |
| credential, limits | not isolated, declared not enforced (local node, ADR 0002) |
| go | go version go1.27.2 linux/amd64 |
| good manifest hash | sha256:860a643312e06c71cd49fdb713b28395955700788dcc4eceb500bec94c65cdcd |
| good release image | sha256:b57756fc3a5f9b00d3c6c734ca92dd6aaf4b3d1ea5e0afc1821a7644d2491c34 |
| grafana, prometheus | dashboard uid records; alerts from /api/v1/alerts |
| kernel | Linux 6.8.0-138-generic x86_64 |
| kind | incident |
| load | open loop, 2 valid attempts per second, at most 8 in flight, 2 s timeout, no retries, 1 invalid request per 30 s (KTD11) |
| memory (MemTotal) | 24392428 kB |
| observation | alert polled every 5 s for at most 600 s; recovery windows of 60 s, 5 clean in a row, at least 20 valid attempts each, bound 900 s |
| prometheus start | 1791817213.310 before, 1791817213.310 after |
| proposed targets | success 99.9% of valid requests succeed, over 30 days; latency 99% of valid requests complete within 250 ms, over 30 days (not evaluated by a drill) |
| report built from | attempts.jsonl, alert-polls.jsonl, timeline.json (rebuild: drill report incident-20261012t151724z-1323446) |
| run | incident-20261012t151724z-1323446 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| tree changes (git status --porcelain lines) | 21 |
| warm-up | 360 s |
