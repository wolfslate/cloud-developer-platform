# Restore drill restore-20261012t232527z-2328653

Outcome: **PASS**. Recovery declared: **true**. Scope: local. Every figure is a drill measurement, not an SLO result.

| | |
|---|---|
| Restore point | 2026-10-12T23:27:41.972Z |
| Declared failure | 2026-10-12T23:28:42.065Z |
| Verification ended | 2026-10-12T23:28:50.941Z |
| RTO | 8.9 s (target 10m0s) |
| RPO | 60.1 s (target 5m0s) |
| Acknowledged writes missing after restore | 60, acknowledged 2026-10-12T23:27:42.626Z to 2026-10-12T23:28:41.625Z |

## Timed steps (UTC; seconds from the declared failure)

| Step | Time | Seconds |
|---|---|---|
| gate open, load resumed | 2026-10-12T23:27:42.054Z | -60.0 |
| restore-db up (host) | 2026-10-12T23:28:48.157Z | 6.1 |
| artifact and schema verified | 2026-10-12T23:28:48.575Z | 6.5 |
| roles and empty database on restore-db | 2026-10-12T23:28:49.647Z | 7.6 |
| pg_restore done | 2026-10-12T23:28:49.688Z | 7.6 |
| records-restore serving | 2026-10-12T23:28:50.920Z | 8.9 |
| verification ended | 2026-10-12T23:28:50.941Z | 8.9 |

## Verification (R23)

| Check | Pass | Detail |
|---|---|---|
| schema version | true | source 1, target 1 |
| record identities | true | 128 IDs; missing on the target none; extra on the target none |
| row counts | true | records 128/128, receipts 128/128 (source/target) |
| logical checksum | true | source sha256:59ec31413930790a5925d6d151fe937b3165e7e8c95deeb5e5940939433c0e1f, target sha256:59ec31413930790a5925d6d151fe937b3165e7e8c95deeb5e5940939433c0e1f |
| sequence state | true | target sequence at 128, source max ID 128, source sequence 128 |
| privilege hygiene after restore | true | TEMPORARY on records: records_app_a false, records_app_b false, platform_ops false, PUBLIC false; settings map[records_app_a:lock_timeout=4s,statement_timeout=10s records_app_b:lock_timeout=4s,statement_timeout=10s records_owner:lock_timeout=10s,statement_timeout=60s]; rolcanlogin map[records_app_a:true records_app_b:false] with records_app_a active (catalog read as restore-db's superuser) |
| acknowledged-write replay | true | key restore-20261012t232527z-2328653-255 (record 128): status 201, Idempotent-Replay "true", response equal to the source receipt: true, error <nil> |
| new write | true | status 201, new ID 130, restored max ID 128, error <nil> |

## Negative cases (each must fail; run before the timed restore)

| Case | Failed as required | Detail |
|---|---|---|
| corrupted artifact | true | byte 11792 flipped; verification: artifact_checksum_mismatch: the artifact's bytes do not match the manifest |
| wrong schema version | true | manifest names version 2 against a version 1 target; verification: schema_version_mismatch: the backup holds schema version 2, the target runs 1 |
| restore without roles | true | pg_restore exited 1; cause role "records_owner" does not exist: true; tables left in public: 0 |

## Missing acknowledged writes

129 (2026-10-12T23:27:42.626Z), 130 (2026-10-12T23:27:43.626Z), 131 (2026-10-12T23:27:44.627Z), 132 (2026-10-12T23:27:45.628Z), 133 (2026-10-12T23:27:46.626Z), 134 (2026-10-12T23:27:47.627Z), 135 (2026-10-12T23:27:48.626Z), 136 (2026-10-12T23:27:49.627Z), 137 (2026-10-12T23:27:50.627Z), 138 (2026-10-12T23:27:51.626Z), 139 (2026-10-12T23:27:52.626Z), 140 (2026-10-12T23:27:53.625Z), 141 (2026-10-12T23:27:54.626Z), 142 (2026-10-12T23:27:55.625Z), 143 (2026-10-12T23:27:56.627Z), 144 (2026-10-12T23:27:57.637Z), 145 (2026-10-12T23:27:58.630Z), 146 (2026-10-12T23:27:59.628Z), 147 (2026-10-12T23:28:00.626Z), 148 (2026-10-12T23:28:01.629Z), 149 (2026-10-12T23:28:02.628Z), 150 (2026-10-12T23:28:03.627Z), 151 (2026-10-12T23:28:04.626Z), 152 (2026-10-12T23:28:05.627Z), 153 (2026-10-12T23:28:06.626Z), 154 (2026-10-12T23:28:07.632Z), 155 (2026-10-12T23:28:08.631Z), 156 (2026-10-12T23:28:09.626Z), 157 (2026-10-12T23:28:10.626Z), 158 (2026-10-12T23:28:11.626Z), 159 (2026-10-12T23:28:12.626Z), 160 (2026-10-12T23:28:13.626Z), 161 (2026-10-12T23:28:14.627Z), 162 (2026-10-12T23:28:15.628Z), 163 (2026-10-12T23:28:16.625Z), 164 (2026-10-12T23:28:17.626Z), 165 (2026-10-12T23:28:18.626Z), 166 (2026-10-12T23:28:19.626Z), 167 (2026-10-12T23:28:20.627Z), 168 (2026-10-12T23:28:21.627Z), 169 (2026-10-12T23:28:22.626Z), 170 (2026-10-12T23:28:23.625Z), 171 (2026-10-12T23:28:24.625Z), 172 (2026-10-12T23:28:25.626Z), 173 (2026-10-12T23:28:26.627Z), 174 (2026-10-12T23:28:27.626Z), 175 (2026-10-12T23:28:28.640Z), 176 (2026-10-12T23:28:29.640Z), 177 (2026-10-12T23:28:30.626Z), 178 (2026-10-12T23:28:31.627Z), 179 (2026-10-12T23:28:32.648Z), 180 (2026-10-12T23:28:33.628Z), 181 (2026-10-12T23:28:34.626Z), 182 (2026-10-12T23:28:35.637Z), 183 (2026-10-12T23:28:36.627Z), 184 (2026-10-12T23:28:37.628Z), 185 (2026-10-12T23:28:38.634Z), 186 (2026-10-12T23:28:39.625Z), 187 (2026-10-12T23:28:40.625Z), 188 (2026-10-12T23:28:41.625Z)

## Retained after the drill

- /backups/restore-20261012t232527z-2328653/records.dump and manifest.json on the backups volume (remove with: make purge-backups)
- /backups/restore-20261012t232527z-2328653/negative/ (the negative cases' artifacts; same removal)

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| before the backup | 2026-10-12T23:25:34.123Z | 2026-10-12T23:27:41.972Z | 255 | 0 | 4 | 100.00% | 100.00% | 2 / 4 / 59 / 61 | ok 255, invalid 4 |
| restore point to declared failure | 2026-10-12T23:27:41.972Z | 2026-10-12T23:28:42.065Z | 120 | 0 | 2 | 100.00% | 100.00% | 2 / 5 / 16 / 24 | ok 120, invalid 2 |
| whole run | 2026-10-12T23:25:34.123Z | 2026-10-12T23:28:50.943Z | 375 | 0 | 6 | 100.00% | 100.00% | 2 / 4 / 24 / 61 | ok 375, invalid 6 |

## JSONL against Prometheus (loadgen_attempts_total, idle readings before and after)

| Outcome | JSONL | Prometheus | Flagged |
|---|---|---|---|
| ok | 375 | 375 | false |
| http_error | 0 | 0 | false |
| timeout | 0 | 0 | false |
| conn_error | 0 | 0 | false |
| invalid | 6 | 6 | false |

## Conditions

| | |
|---|---|
| artifact | sha256:43e06b4f8c036e3f217e61f7caa5908f8517717b69083ec7b55a6e60743d8b28 |
| backup | pg_dump -Fc as platform_ops (ID13 grants only); pg_restore --exit-on-error --single-transaction as restore-db's superuser |
| commit | 33e2840db6edda7de6e3b3aa11e662644d375fc2 |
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
| run | restore-20261012t232527z-2328653 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| targets | RTO 600 s, RPO 300 s, declared before the run |
| tree changes (git status --porcelain lines) | 0 |
