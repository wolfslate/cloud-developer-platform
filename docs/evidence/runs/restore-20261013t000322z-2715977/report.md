# Restore drill restore-20261013t000322z-2715977

Outcome: **PASS**. Recovery declared: **true**. Scope: local. Every figure is a drill measurement, not an SLO result.

| | |
|---|---|
| Restore point | 2026-10-13T00:05:37.237Z |
| Declared failure | 2026-10-13T00:06:37.392Z |
| Verification ended | 2026-10-13T00:06:47.697Z |
| RTO | 10.3 s (target 10m0s) |
| RPO | 60.2 s (target 5m0s) |
| Acknowledged writes missing after restore | 60, acknowledged 2026-10-13T00:05:37.402Z to 2026-10-13T00:06:36.405Z |

## Timed steps (UTC; seconds from the declared failure)

| Step | Time | Seconds |
|---|---|---|
| gate open, load resumed | 2026-10-13T00:05:37.378Z | -60.0 |
| restore-db up (host) | 2026-10-13T00:06:44.389Z | 7.0 |
| artifact and schema verified | 2026-10-13T00:06:44.400Z | 7.0 |
| roles and empty database on restore-db | 2026-10-13T00:06:45.443Z | 8.1 |
| pg_restore done | 2026-10-13T00:06:45.482Z | 8.1 |
| records-restore serving | 2026-10-13T00:06:47.678Z | 10.3 |
| verification ended | 2026-10-13T00:06:47.697Z | 10.3 |

## Verification (R23)

| Check | Pass | Detail |
|---|---|---|
| schema version | true | source 1, target 1 |
| record identities | true | 127 IDs; missing on the target none; extra on the target none |
| row counts | true | records 127/127, receipts 127/127 (source/target) |
| logical checksum | true | source sha256:6db30bca8a7e8cce42ab33567c2c50a3ab48aed3c169c4f543b853659483e178, target sha256:6db30bca8a7e8cce42ab33567c2c50a3ab48aed3c169c4f543b853659483e178 |
| sequence state | true | target sequence at 127, source max ID 127, source sequence 127 |
| privilege hygiene after restore | true | TEMPORARY on records: records_app_a false, records_app_b false, platform_ops false, PUBLIC false; settings map[records_app_a:lock_timeout=4s,statement_timeout=10s records_app_b:lock_timeout=4s,statement_timeout=10s records_owner:lock_timeout=10s,statement_timeout=60s]; rolcanlogin map[records_app_a:true records_app_b:false] with records_app_a active (catalog read as restore-db's superuser) |
| acknowledged-write replay | true | key restore-20261013t000322z-2715977-253 (record 127): status 201, Idempotent-Replay "true", response equal to the source receipt: true, error <nil> |
| new write | true | status 201, new ID 129, restored max ID 127, error <nil> |

## Negative cases (each must fail; run before the timed restore)

| Case | Failed as required | Detail |
|---|---|---|
| corrupted artifact | true | byte 11749 flipped; verification: artifact_checksum_mismatch: the artifact's bytes do not match the manifest |
| wrong schema version | true | manifest names version 2 against a version 1 target; verification: schema_version_mismatch: the backup holds schema version 2, the target runs 1 |
| restore without roles | true | pg_restore exited 1; cause role "records_owner" does not exist: true; tables left in public: 0 |

## Missing acknowledged writes

128 (2026-10-13T00:05:37.402Z), 129 (2026-10-13T00:05:38.402Z), 130 (2026-10-13T00:05:39.406Z), 131 (2026-10-13T00:05:40.402Z), 132 (2026-10-13T00:05:41.402Z), 133 (2026-10-13T00:05:42.402Z), 134 (2026-10-13T00:05:43.402Z), 135 (2026-10-13T00:05:44.402Z), 136 (2026-10-13T00:05:45.404Z), 137 (2026-10-13T00:05:46.438Z), 138 (2026-10-13T00:05:47.402Z), 139 (2026-10-13T00:05:48.465Z), 140 (2026-10-13T00:05:49.439Z), 141 (2026-10-13T00:05:50.403Z), 142 (2026-10-13T00:05:51.438Z), 143 (2026-10-13T00:05:52.402Z), 144 (2026-10-13T00:05:53.404Z), 145 (2026-10-13T00:05:54.438Z), 146 (2026-10-13T00:05:55.402Z), 147 (2026-10-13T00:05:56.401Z), 148 (2026-10-13T00:05:57.438Z), 149 (2026-10-13T00:05:58.403Z), 150 (2026-10-13T00:05:59.403Z), 151 (2026-10-13T00:06:00.402Z), 152 (2026-10-13T00:06:01.438Z), 153 (2026-10-13T00:06:02.438Z), 154 (2026-10-13T00:06:03.402Z), 155 (2026-10-13T00:06:04.402Z), 156 (2026-10-13T00:06:05.402Z), 157 (2026-10-13T00:06:06.402Z), 158 (2026-10-13T00:06:07.404Z), 159 (2026-10-13T00:06:08.438Z), 160 (2026-10-13T00:06:09.439Z), 161 (2026-10-13T00:06:10.402Z), 162 (2026-10-13T00:06:11.412Z), 163 (2026-10-13T00:06:12.481Z), 164 (2026-10-13T00:06:13.479Z), 165 (2026-10-13T00:06:14.448Z), 166 (2026-10-13T00:06:15.438Z), 167 (2026-10-13T00:06:16.446Z), 168 (2026-10-13T00:06:17.475Z), 169 (2026-10-13T00:06:18.401Z), 170 (2026-10-13T00:06:19.402Z), 171 (2026-10-13T00:06:20.438Z), 172 (2026-10-13T00:06:21.440Z), 173 (2026-10-13T00:06:22.422Z), 174 (2026-10-13T00:06:23.438Z), 175 (2026-10-13T00:06:24.410Z), 176 (2026-10-13T00:06:25.402Z), 177 (2026-10-13T00:06:26.404Z), 178 (2026-10-13T00:06:27.403Z), 179 (2026-10-13T00:06:28.402Z), 180 (2026-10-13T00:06:29.404Z), 181 (2026-10-13T00:06:30.439Z), 182 (2026-10-13T00:06:31.405Z), 183 (2026-10-13T00:06:32.438Z), 184 (2026-10-13T00:06:33.438Z), 185 (2026-10-13T00:06:34.473Z), 186 (2026-10-13T00:06:35.404Z), 187 (2026-10-13T00:06:36.405Z)

## Retained after the drill

- /backups/restore-20261013t000322z-2715977/records.dump and manifest.json on the backups volume (remove with: make purge-backups)
- /backups/restore-20261013t000322z-2715977/negative/ (the negative cases' artifacts; same removal)

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| before the backup | 2026-10-13T00:03:29.900Z | 2026-10-13T00:05:37.237Z | 254 | 0 | 4 | 100.00% | 100.00% | 1 / 9 / 64 / 127 | ok 254, invalid 4 |
| restore point to declared failure | 2026-10-13T00:05:37.237Z | 2026-10-13T00:06:37.392Z | 120 | 0 | 2 | 100.00% | 100.00% | 1 / 37 / 78 / 80 | ok 120, invalid 2 |
| whole run | 2026-10-13T00:03:29.900Z | 2026-10-13T00:06:47.699Z | 374 | 0 | 6 | 100.00% | 100.00% | 1 / 37 / 74 / 127 | ok 374, invalid 6 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 374 | 374 | false |
| http_error | 0 | 0 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 6 | 6 | false |

## Conditions

| | |
|---|---|
| artifact | sha256:6c14b1ce0a582bb7b3aa27f669dbc3cc7a415d92e0ed66aad54261e851e77a5b |
| backup | pg_dump -Fc as platform_ops (ID13 grants only); pg_restore --exit-on-error --single-transaction as restore-db's superuser |
| commit | e2b5873b6ed7a8e9ac19094818749780ad93e0fb |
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
| run | restore-20261013t000322z-2715977 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| targets | RTO 600 s, RPO 300 s, declared before the run |
| tree changes (git status --porcelain lines) | 0 |
