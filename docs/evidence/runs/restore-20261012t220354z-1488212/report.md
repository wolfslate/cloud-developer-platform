# Restore drill restore-20261012t220354z-1488212

Outcome: **PASS**. Recovery declared: **true**. Scope: local. Every figure is a drill measurement, not an SLO result.

| | |
|---|---|
| Restore point | 2026-10-12T22:06:09.005Z |
| Declared failure | 2026-10-12T22:07:09.129Z |
| Verification ended | 2026-10-12T22:07:18.523Z |
| RTO | 9.4 s (target 10m0s) |
| RPO | 60.1 s (target 5m0s) |
| Acknowledged writes missing after restore | 60, acknowledged 2026-10-12T22:06:09.502Z to 2026-10-12T22:07:08.555Z |

## Timed steps (UTC; seconds from the declared failure)

| Step | Time | Seconds |
|---|---|---|
| gate open, load resumed | 2026-10-12T22:06:09.117Z | -60.0 |
| restore-db up (host) | 2026-10-12T22:07:16.064Z | 6.9 |
| artifact and schema verified | 2026-10-12T22:07:16.146Z | 7.0 |
| roles and empty database on restore-db | 2026-10-12T22:07:17.154Z | 8.0 |
| pg_restore done | 2026-10-12T22:07:17.188Z | 8.1 |
| records-restore serving | 2026-10-12T22:07:18.500Z | 9.4 |
| verification ended | 2026-10-12T22:07:18.523Z | 9.4 |

## Verification (R23)

| Check | Pass | Detail |
|---|---|---|
| schema version | true | source 1, target 1 |
| record identities | true | 128 IDs; missing on the target none; extra on the target none |
| row counts | true | records 128/128, receipts 128/128 (source/target) |
| logical checksum | true | source sha256:4a54f89b8ac39a9cf917490af825ec474ed75286508272a4e161ecd7d251e024, target sha256:4a54f89b8ac39a9cf917490af825ec474ed75286508272a4e161ecd7d251e024 |
| sequence state | true | target sequence at 128, source max ID 128, source sequence 128 |
| privilege hygiene after restore | true | TEMPORARY on records: records_app_a false, records_app_b false, platform_ops false, PUBLIC false; settings map[records_app_a:lock_timeout=4s,statement_timeout=10s records_app_b:lock_timeout=4s,statement_timeout=10s records_owner:lock_timeout=10s,statement_timeout=60s] (catalog read as restore-db's superuser) |
| acknowledged-write replay | true | key restore-20261012t220354z-1488212-255 (record 128): status 201, Idempotent-Replay "true", response equal to the source receipt: true, error <nil> |
| new write | true | status 201, new ID 130, restored max ID 128, error <nil> |

## Negative cases (each must fail; run before the timed restore)

| Case | Failed as required | Detail |
|---|---|---|
| corrupted artifact | true | byte 11792 flipped; verification: artifact_checksum_mismatch: the artifact's bytes do not match the manifest |
| wrong schema version | true | manifest names version 2 against a version 1 target; verification: schema_version_mismatch: the backup holds schema version 2, the target runs 1 |
| restore without roles | true | pg_restore exited 1; cause role "records_owner" does not exist: true; tables left in public: 0 |

## Missing acknowledged writes

129 (2026-10-12T22:06:09.502Z), 130 (2026-10-12T22:06:10.539Z), 131 (2026-10-12T22:06:11.539Z), 132 (2026-10-12T22:06:12.502Z), 133 (2026-10-12T22:06:13.503Z), 134 (2026-10-12T22:06:14.504Z), 135 (2026-10-12T22:06:15.573Z), 136 (2026-10-12T22:06:16.505Z), 137 (2026-10-12T22:06:17.502Z), 138 (2026-10-12T22:06:18.505Z), 139 (2026-10-12T22:06:19.504Z), 140 (2026-10-12T22:06:20.505Z), 141 (2026-10-12T22:06:21.502Z), 142 (2026-10-12T22:06:22.503Z), 143 (2026-10-12T22:06:23.503Z), 144 (2026-10-12T22:06:24.503Z), 145 (2026-10-12T22:06:25.504Z), 146 (2026-10-12T22:06:26.505Z), 147 (2026-10-12T22:06:27.504Z), 148 (2026-10-12T22:06:28.503Z), 149 (2026-10-12T22:06:29.503Z), 150 (2026-10-12T22:06:30.502Z), 151 (2026-10-12T22:06:31.504Z), 152 (2026-10-12T22:06:32.502Z), 153 (2026-10-12T22:06:33.504Z), 154 (2026-10-12T22:06:34.504Z), 155 (2026-10-12T22:06:35.502Z), 156 (2026-10-12T22:06:36.502Z), 157 (2026-10-12T22:06:37.503Z), 158 (2026-10-12T22:06:38.504Z), 159 (2026-10-12T22:06:39.505Z), 160 (2026-10-12T22:06:40.504Z), 161 (2026-10-12T22:06:41.504Z), 162 (2026-10-12T22:06:42.503Z), 163 (2026-10-12T22:06:43.550Z), 164 (2026-10-12T22:06:44.502Z), 165 (2026-10-12T22:06:45.502Z), 166 (2026-10-12T22:06:46.504Z), 167 (2026-10-12T22:06:47.505Z), 168 (2026-10-12T22:06:48.503Z), 169 (2026-10-12T22:06:49.503Z), 170 (2026-10-12T22:06:50.502Z), 171 (2026-10-12T22:06:51.502Z), 172 (2026-10-12T22:06:52.504Z), 173 (2026-10-12T22:06:53.504Z), 174 (2026-10-12T22:06:54.505Z), 175 (2026-10-12T22:06:55.503Z), 176 (2026-10-12T22:06:56.502Z), 177 (2026-10-12T22:06:57.508Z), 178 (2026-10-12T22:06:58.503Z), 179 (2026-10-12T22:06:59.504Z), 180 (2026-10-12T22:07:00.505Z), 181 (2026-10-12T22:07:01.502Z), 182 (2026-10-12T22:07:02.503Z), 183 (2026-10-12T22:07:03.502Z), 184 (2026-10-12T22:07:04.505Z), 185 (2026-10-12T22:07:05.503Z), 186 (2026-10-12T22:07:06.504Z), 187 (2026-10-12T22:07:07.504Z), 188 (2026-10-12T22:07:08.555Z)

## Retained after the drill

- /backups/restore-20261012t220354z-1488212/records.dump and manifest.json on the backups volume (remove with: make purge-backups)
- /backups/restore-20261012t220354z-1488212/negative/ (the negative cases' artifacts; same removal)

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| before the backup | 2026-10-12T22:04:00.500Z | 2026-10-12T22:06:09.005Z | 256 | 0 | 4 | 100.00% | 100.00% | 2 / 4 / 64 / 72 | ok 256, invalid 4 |
| restore point to declared failure | 2026-10-12T22:06:09.005Z | 2026-10-12T22:07:09.129Z | 120 | 0 | 2 | 100.00% | 100.00% | 2 / 4 / 49 / 53 | ok 120, invalid 2 |
| whole run | 2026-10-12T22:04:00.500Z | 2026-10-12T22:07:18.525Z | 376 | 0 | 6 | 100.00% | 100.00% | 2 / 4 / 53 / 72 | ok 376, invalid 6 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 376 | 376 | false |
| http_error | 0 | 0 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 6 | 6 | false |

## Conditions

| | |
|---|---|
| artifact | sha256:07810d08d2ad1c67d02054d72efefc01e913af9c9f0a74944063d39e4dd0b4d5 |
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
| run | restore-20261012t220354z-1488212 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| targets | RTO 600 s, RPO 300 s, declared before the run |
| tree changes (git status --porcelain lines) | 0 |
