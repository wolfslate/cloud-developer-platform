# Restore drill restore-20261012t220748z-1517149

Outcome: **PASS**. Recovery declared: **true**. Scope: local. Every figure is a drill measurement, not an SLO result.

| | |
|---|---|
| Restore point | 2026-10-12T22:10:04.122Z |
| Declared failure | 2026-10-12T22:11:04.214Z |
| Verification ended | 2026-10-12T22:11:17.135Z |
| RTO | 12.9 s (target 10m0s) |
| RPO | 60.1 s (target 5m0s) |
| Acknowledged writes missing after restore | 60, acknowledged 2026-10-12T22:10:04.841Z to 2026-10-12T22:11:03.875Z |

## Timed steps (UTC; seconds from the declared failure)

| Step | Time | Seconds |
|---|---|---|
| gate open, load resumed | 2026-10-12T22:10:04.201Z | -60.0 |
| restore-db up (host) | 2026-10-12T22:11:13.675Z | 9.5 |
| artifact and schema verified | 2026-10-12T22:11:13.736Z | 9.5 |
| roles and empty database on restore-db | 2026-10-12T22:11:14.777Z | 10.6 |
| pg_restore done | 2026-10-12T22:11:14.809Z | 10.6 |
| records-restore serving | 2026-10-12T22:11:17.072Z | 12.9 |
| verification ended | 2026-10-12T22:11:17.135Z | 12.9 |

## Verification (R23)

| Check | Pass | Detail |
|---|---|---|
| schema version | true | source 1, target 1 |
| record identities | true | 129 IDs; missing on the target none; extra on the target none |
| row counts | true | records 129/129, receipts 129/129 (source/target) |
| logical checksum | true | source sha256:2110b836e17eb1f8df82a83e7d02fd0f30233ca756fffe5a415aaacf15ef830c, target sha256:2110b836e17eb1f8df82a83e7d02fd0f30233ca756fffe5a415aaacf15ef830c |
| sequence state | true | target sequence at 129, source max ID 129, source sequence 129 |
| privilege hygiene after restore | true | TEMPORARY on records: records_app_a false, records_app_b false, platform_ops false, PUBLIC false; settings map[records_app_a:lock_timeout=4s,statement_timeout=10s records_app_b:lock_timeout=4s,statement_timeout=10s records_owner:lock_timeout=10s,statement_timeout=60s] (catalog read as restore-db's superuser) |
| acknowledged-write replay | true | key restore-20261012t220748z-1517149-257 (record 129): status 201, Idempotent-Replay "true", response equal to the source receipt: true, error <nil> |
| new write | true | status 201, new ID 131, restored max ID 129, error <nil> |

## Negative cases (each must fail; run before the timed restore)

| Case | Failed as required | Detail |
|---|---|---|
| corrupted artifact | true | byte 11807 flipped; verification: artifact_checksum_mismatch: the artifact's bytes do not match the manifest |
| wrong schema version | true | manifest names version 2 against a version 1 target; verification: schema_version_mismatch: the backup holds schema version 2, the target runs 1 |
| restore without roles | true | pg_restore exited 1; cause role "records_owner" does not exist: true; tables left in public: 0 |

## Missing acknowledged writes

130 (2026-10-12T22:10:04.841Z), 131 (2026-10-12T22:10:05.842Z), 132 (2026-10-12T22:10:06.864Z), 133 (2026-10-12T22:10:07.877Z), 134 (2026-10-12T22:10:08.846Z), 135 (2026-10-12T22:10:09.839Z), 136 (2026-10-12T22:10:10.839Z), 137 (2026-10-12T22:10:11.838Z), 138 (2026-10-12T22:10:12.839Z), 139 (2026-10-12T22:10:13.839Z), 140 (2026-10-12T22:10:14.839Z), 141 (2026-10-12T22:10:15.839Z), 142 (2026-10-12T22:10:16.841Z), 143 (2026-10-12T22:10:17.839Z), 144 (2026-10-12T22:10:18.839Z), 145 (2026-10-12T22:10:19.838Z), 146 (2026-10-12T22:10:20.838Z), 147 (2026-10-12T22:10:21.840Z), 148 (2026-10-12T22:10:22.839Z), 149 (2026-10-12T22:10:23.839Z), 150 (2026-10-12T22:10:24.838Z), 151 (2026-10-12T22:10:25.900Z), 152 (2026-10-12T22:10:26.840Z), 153 (2026-10-12T22:10:27.840Z), 154 (2026-10-12T22:10:28.876Z), 155 (2026-10-12T22:10:29.839Z), 156 (2026-10-12T22:10:30.839Z), 157 (2026-10-12T22:10:31.839Z), 158 (2026-10-12T22:10:32.839Z), 159 (2026-10-12T22:10:33.865Z), 160 (2026-10-12T22:10:34.875Z), 161 (2026-10-12T22:10:35.874Z), 162 (2026-10-12T22:10:36.839Z), 163 (2026-10-12T22:10:37.839Z), 164 (2026-10-12T22:10:38.847Z), 165 (2026-10-12T22:10:39.874Z), 166 (2026-10-12T22:10:40.874Z), 167 (2026-10-12T22:10:41.838Z), 168 (2026-10-12T22:10:42.839Z), 169 (2026-10-12T22:10:43.838Z), 170 (2026-10-12T22:10:44.839Z), 171 (2026-10-12T22:10:45.838Z), 172 (2026-10-12T22:10:46.840Z), 173 (2026-10-12T22:10:47.838Z), 174 (2026-10-12T22:10:48.839Z), 175 (2026-10-12T22:10:49.838Z), 176 (2026-10-12T22:10:50.905Z), 177 (2026-10-12T22:10:51.875Z), 178 (2026-10-12T22:10:52.839Z), 179 (2026-10-12T22:10:53.841Z), 180 (2026-10-12T22:10:54.851Z), 181 (2026-10-12T22:10:55.875Z), 182 (2026-10-12T22:10:56.875Z), 183 (2026-10-12T22:10:57.874Z), 184 (2026-10-12T22:10:58.881Z), 185 (2026-10-12T22:10:59.875Z), 186 (2026-10-12T22:11:00.876Z), 187 (2026-10-12T22:11:01.847Z), 188 (2026-10-12T22:11:02.874Z), 189 (2026-10-12T22:11:03.875Z)

## Retained after the drill

- /backups/restore-20261012t220748z-1517149/records.dump and manifest.json on the backups volume (remove with: make purge-backups)
- /backups/restore-20261012t220748z-1517149/negative/ (the negative cases' artifacts; same removal)

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| before the backup | 2026-10-12T22:07:55.336Z | 2026-10-12T22:10:04.122Z | 257 | 0 | 4 | 100.00% | 100.00% | 2 / 6 / 42 / 65 | ok 257, invalid 4 |
| restore point to declared failure | 2026-10-12T22:10:04.122Z | 2026-10-12T22:11:04.214Z | 120 | 0 | 2 | 100.00% | 100.00% | 2 / 37 / 63 / 68 | ok 120, invalid 2 |
| whole run | 2026-10-12T22:07:55.336Z | 2026-10-12T22:11:17.139Z | 377 | 0 | 6 | 100.00% | 100.00% | 2 / 29 / 47 / 68 | ok 377, invalid 6 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 377 | 377 | false |
| http_error | 0 | 0 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 6 | 6 | false |

## Conditions

| | |
|---|---|
| artifact | sha256:d99aa0491bd252c1d312bd29efe15b38bdcb07e1b13d2c8101af3339630481d2 |
| backup | pg_dump -Fc as platform_ops (ID13 grants only); pg_restore --exit-on-error --single-transaction as restore-db's superuser |
| commit | 84b7d9b693eb78f06d636aac005b81d384fc76a6 |
| cpus (nproc) | 12 |
| drain | in-flight writes to 0 within 10 s, through the node's write gate |
| failure delay | 60 s after the load resumed |
| go | go version go1.27.2 linux/amd64 |
| kernel | Linux 6.8.0-138-generic x86_64 |
| kind | restore |
| load | open loop, 2 valid attempts per second (KTD11); paused for the drain and from the declared failure |
| memory (MemTotal) | 24392428 kB |
| pg_dump | pg_dump (PostgreSQL) 17.11 (Debian 17.11-0+deb13u1) |
| pg_restore | pg_restore (PostgreSQL) 17.11 (Debian 17.11-0+deb13u1) |
| run | restore-20261012t220748z-1517149 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| targets | RTO 600 s, RPO 300 s, declared before the run |
| tree changes (git status --porcelain lines) | 0 |
