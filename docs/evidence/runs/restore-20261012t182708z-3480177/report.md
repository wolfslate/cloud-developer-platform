# Restore drill restore-20261012t182708z-3480177

Outcome: **PASS**. Recovery declared: **true**. Scope: local. Every figure is a drill measurement, not an SLO result.

| | |
|---|---|
| Restore point | 2026-10-12T18:29:20.579Z |
| Declared failure | 2026-10-12T18:30:20.669Z |
| Verification ended | 2026-10-12T18:30:30.278Z |
| RTO | 9.6 s (target 10m0s) |
| RPO | 60.1 s (target 5m0s) |
| Acknowledged writes missing after restore | 60, acknowledged 2026-10-12T18:29:20.840Z to 2026-10-12T18:30:19.767Z |

## Timed steps (UTC; seconds from the declared failure)

| Step | Time | Seconds |
|---|---|---|
| gate open, load resumed | 2026-10-12T18:29:20.659Z | -60.0 |
| restore-db up (host) | 2026-10-12T18:30:26.337Z | 5.7 |
| artifact and schema verified | 2026-10-12T18:30:26.739Z | 6.1 |
| roles and empty database on restore-db | 2026-10-12T18:30:27.743Z | 7.1 |
| pg_restore done | 2026-10-12T18:30:27.789Z | 7.1 |
| records-restore serving | 2026-10-12T18:30:30.190Z | 9.5 |
| verification ended | 2026-10-12T18:30:30.278Z | 9.6 |

## Verification (R23)

| Check | Pass | Detail |
|---|---|---|
| schema version | true | source 1, target 1 |
| record identities | true | 127 IDs; missing on the target none; extra on the target none |
| row counts | true | records 127/127, receipts 127/127 (source/target) |
| logical checksum | true | source sha256:19cb62570e7c30d00dda5e259ea87312f94c1d402b36bf15bc735c5e3a66288e, target sha256:19cb62570e7c30d00dda5e259ea87312f94c1d402b36bf15bc735c5e3a66288e |
| sequence state | true | target sequence at 127, source max ID 127, source sequence 127 |
| privilege hygiene after restore | true | TEMPORARY on records: records_app_a false, records_app_b false, platform_ops false, PUBLIC false; settings map[records_app_a:lock_timeout=4s,statement_timeout=10s records_app_b:lock_timeout=4s,statement_timeout=10s records_owner:lock_timeout=10s,statement_timeout=60s] (catalog read as restore-db's superuser) |
| acknowledged-write replay | true | key restore-20261012t182708z-3480177-253 (record 127): status 201, Idempotent-Replay "true", response equal to the source receipt: true, error <nil> |
| new write | true | status 201, new ID 129, restored max ID 127, error <nil> |

## Negative cases (each must fail; run before the timed restore)

| Case | Failed as required | Detail |
|---|---|---|
| corrupted artifact | true | byte 11789 flipped; verification: artifact_checksum_mismatch: the artifact's bytes do not match the manifest |
| wrong schema version | true | manifest names version 2 against a version 1 target; verification: schema_version_mismatch: the backup holds schema version 2, the target runs 1 |
| restore without roles | true | pg_restore exited 1; tables left in public: 0 |

## Missing acknowledged writes

128 (2026-10-12T18:29:20.840Z), 129 (2026-10-12T18:29:21.803Z), 130 (2026-10-12T18:29:22.767Z), 131 (2026-10-12T18:29:23.767Z), 132 (2026-10-12T18:29:24.777Z), 133 (2026-10-12T18:29:25.802Z), 134 (2026-10-12T18:29:26.802Z), 135 (2026-10-12T18:29:27.798Z), 136 (2026-10-12T18:29:28.765Z), 137 (2026-10-12T18:29:29.804Z), 138 (2026-10-12T18:29:30.800Z), 139 (2026-10-12T18:29:31.808Z), 140 (2026-10-12T18:29:32.767Z), 141 (2026-10-12T18:29:33.822Z), 142 (2026-10-12T18:29:34.803Z), 143 (2026-10-12T18:29:35.809Z), 144 (2026-10-12T18:29:36.764Z), 145 (2026-10-12T18:29:37.767Z), 146 (2026-10-12T18:29:38.766Z), 147 (2026-10-12T18:29:39.800Z), 148 (2026-10-12T18:29:40.805Z), 149 (2026-10-12T18:29:41.790Z), 150 (2026-10-12T18:29:42.803Z), 151 (2026-10-12T18:29:43.803Z), 152 (2026-10-12T18:29:44.765Z), 153 (2026-10-12T18:29:45.800Z), 154 (2026-10-12T18:29:46.765Z), 155 (2026-10-12T18:29:47.764Z), 156 (2026-10-12T18:29:48.809Z), 157 (2026-10-12T18:29:49.801Z), 158 (2026-10-12T18:29:50.800Z), 159 (2026-10-12T18:29:51.802Z), 160 (2026-10-12T18:29:52.775Z), 161 (2026-10-12T18:29:53.797Z), 162 (2026-10-12T18:29:54.811Z), 163 (2026-10-12T18:29:55.767Z), 164 (2026-10-12T18:29:56.764Z), 165 (2026-10-12T18:29:57.811Z), 166 (2026-10-12T18:29:58.809Z), 167 (2026-10-12T18:29:59.833Z), 168 (2026-10-12T18:30:00.766Z), 169 (2026-10-12T18:30:01.807Z), 170 (2026-10-12T18:30:02.800Z), 171 (2026-10-12T18:30:03.765Z), 172 (2026-10-12T18:30:04.808Z), 173 (2026-10-12T18:30:05.809Z), 174 (2026-10-12T18:30:06.765Z), 175 (2026-10-12T18:30:07.808Z), 176 (2026-10-12T18:30:08.809Z), 177 (2026-10-12T18:30:09.892Z), 178 (2026-10-12T18:30:10.765Z), 179 (2026-10-12T18:30:11.765Z), 180 (2026-10-12T18:30:12.766Z), 181 (2026-10-12T18:30:13.809Z), 182 (2026-10-12T18:30:14.767Z), 183 (2026-10-12T18:30:15.815Z), 184 (2026-10-12T18:30:16.766Z), 185 (2026-10-12T18:30:17.809Z), 186 (2026-10-12T18:30:18.766Z), 187 (2026-10-12T18:30:19.767Z)

## Retained after the drill

- /backups/restore-20261012t182708z-3480177/records.dump and manifest.json on the backups volume (remove with: make purge-backups)
- /backups/restore-20261012t182708z-3480177/negative/ (the negative cases' artifacts; same removal)

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| before the backup | 2026-10-12T18:27:13.262Z | 2026-10-12T18:29:20.579Z | 254 | 0 | 4 | 100.00% | 100.00% | 2 / 39 / 71 / 130 | ok 254, invalid 4 |
| restore point to declared failure | 2026-10-12T18:29:20.579Z | 2026-10-12T18:30:20.669Z | 120 | 0 | 2 | 100.00% | 100.00% | 2 / 45 / 77 / 129 | ok 120, invalid 2 |
| whole run | 2026-10-12T18:27:13.262Z | 2026-10-12T18:30:30.295Z | 374 | 0 | 6 | 100.00% | 100.00% | 2 / 40 / 72 / 130 | ok 374, invalid 6 |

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
| artifact | sha256:b1cc45b67878d7c00f4ce1daab13aa131c6482f17253230c7a2ea3223289c740 |
| backup | pg_dump -Fc as platform_ops (ID13 grants only); pg_restore --exit-on-error --single-transaction as restore-db's superuser |
| commit | 88a8f185aec729e445ccccc614011e24d140500b |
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
| run | restore-20261012t182708z-3480177 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| targets | RTO 600 s, RPO 300 s, declared before the run |
| tree changes (git status --porcelain lines) | 0 |
