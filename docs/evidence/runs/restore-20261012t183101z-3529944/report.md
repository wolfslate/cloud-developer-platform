# Restore drill restore-20261012t183101z-3529944

Outcome: **PASS**. Recovery declared: **true**. Scope: local. Every figure is a drill measurement, not an SLO result.

| | |
|---|---|
| Restore point | 2026-10-12T18:33:15.609Z |
| Declared failure | 2026-10-12T18:34:15.693Z |
| Verification ended | 2026-10-12T18:34:24.157Z |
| RTO | 8.5 s (target 10m0s) |
| RPO | 60.1 s (target 5m0s) |
| Acknowledged writes missing after restore | 60, acknowledged 2026-10-12T18:33:16.258Z to 2026-10-12T18:34:15.187Z |

## Timed steps (UTC; seconds from the declared failure)

| Step | Time | Seconds |
|---|---|---|
| gate open, load resumed | 2026-10-12T18:33:15.682Z | -60.0 |
| restore-db up (host) | 2026-10-12T18:34:21.283Z | 5.6 |
| artifact and schema verified | 2026-10-12T18:34:21.703Z | 6.0 |
| roles and empty database on restore-db | 2026-10-12T18:34:22.710Z | 7.0 |
| pg_restore done | 2026-10-12T18:34:22.745Z | 7.1 |
| records-restore serving | 2026-10-12T18:34:24.139Z | 8.4 |
| verification ended | 2026-10-12T18:34:24.157Z | 8.5 |

## Verification (R23)

| Check | Pass | Detail |
|---|---|---|
| schema version | true | source 1, target 1 |
| record identities | true | 128 IDs; missing on the target none; extra on the target none |
| row counts | true | records 128/128, receipts 128/128 (source/target) |
| logical checksum | true | source sha256:a298864cb17c78874edd4071528fa1c346d73b6be5fad316728c3bcbceb7e176, target sha256:a298864cb17c78874edd4071528fa1c346d73b6be5fad316728c3bcbceb7e176 |
| sequence state | true | target sequence at 128, source max ID 128, source sequence 128 |
| privilege hygiene after restore | true | TEMPORARY on records: records_app_a false, records_app_b false, platform_ops false, PUBLIC false; settings map[records_app_a:lock_timeout=4s,statement_timeout=10s records_app_b:lock_timeout=4s,statement_timeout=10s records_owner:lock_timeout=10s,statement_timeout=60s] (catalog read as restore-db's superuser) |
| acknowledged-write replay | true | key restore-20261012t183101z-3529944-255 (record 128): status 201, Idempotent-Replay "true", response equal to the source receipt: true, error <nil> |
| new write | true | status 201, new ID 130, restored max ID 128, error <nil> |

## Negative cases (each must fail; run before the timed restore)

| Case | Failed as required | Detail |
|---|---|---|
| corrupted artifact | true | byte 11770 flipped; verification: artifact_checksum_mismatch: the artifact's bytes do not match the manifest |
| wrong schema version | true | manifest names version 2 against a version 1 target; verification: schema_version_mismatch: the backup holds schema version 2, the target runs 1 |
| restore without roles | true | pg_restore exited 1; tables left in public: 0 |

## Missing acknowledged writes

129 (2026-10-12T18:33:16.258Z), 130 (2026-10-12T18:33:17.186Z), 131 (2026-10-12T18:33:18.190Z), 132 (2026-10-12T18:33:19.187Z), 133 (2026-10-12T18:33:20.186Z), 134 (2026-10-12T18:33:21.187Z), 135 (2026-10-12T18:33:22.187Z), 136 (2026-10-12T18:33:23.189Z), 137 (2026-10-12T18:33:24.187Z), 138 (2026-10-12T18:33:25.187Z), 139 (2026-10-12T18:33:26.188Z), 140 (2026-10-12T18:33:27.190Z), 141 (2026-10-12T18:33:28.221Z), 142 (2026-10-12T18:33:29.187Z), 143 (2026-10-12T18:33:30.212Z), 144 (2026-10-12T18:33:31.247Z), 145 (2026-10-12T18:33:32.187Z), 146 (2026-10-12T18:33:33.187Z), 147 (2026-10-12T18:33:34.191Z), 148 (2026-10-12T18:33:35.187Z), 149 (2026-10-12T18:33:36.188Z), 150 (2026-10-12T18:33:37.187Z), 151 (2026-10-12T18:33:38.190Z), 152 (2026-10-12T18:33:39.186Z), 153 (2026-10-12T18:33:40.187Z), 154 (2026-10-12T18:33:41.188Z), 155 (2026-10-12T18:33:42.186Z), 156 (2026-10-12T18:33:43.187Z), 157 (2026-10-12T18:33:44.186Z), 158 (2026-10-12T18:33:45.186Z), 159 (2026-10-12T18:33:46.197Z), 160 (2026-10-12T18:33:47.226Z), 161 (2026-10-12T18:33:48.189Z), 162 (2026-10-12T18:33:49.189Z), 163 (2026-10-12T18:33:50.188Z), 164 (2026-10-12T18:33:51.262Z), 165 (2026-10-12T18:33:52.186Z), 166 (2026-10-12T18:33:53.188Z), 167 (2026-10-12T18:33:54.187Z), 168 (2026-10-12T18:33:55.194Z), 169 (2026-10-12T18:33:56.223Z), 170 (2026-10-12T18:33:57.187Z), 171 (2026-10-12T18:33:58.226Z), 172 (2026-10-12T18:33:59.187Z), 173 (2026-10-12T18:34:00.223Z), 174 (2026-10-12T18:34:01.188Z), 175 (2026-10-12T18:34:02.189Z), 176 (2026-10-12T18:34:03.199Z), 177 (2026-10-12T18:34:04.248Z), 178 (2026-10-12T18:34:05.186Z), 179 (2026-10-12T18:34:06.186Z), 180 (2026-10-12T18:34:07.221Z), 181 (2026-10-12T18:34:08.186Z), 182 (2026-10-12T18:34:09.222Z), 183 (2026-10-12T18:34:10.222Z), 184 (2026-10-12T18:34:11.187Z), 185 (2026-10-12T18:34:12.228Z), 186 (2026-10-12T18:34:13.186Z), 187 (2026-10-12T18:34:14.190Z), 188 (2026-10-12T18:34:15.187Z)

## Retained after the drill

- /backups/restore-20261012t183101z-3529944/records.dump and manifest.json on the backups volume (remove with: make purge-backups)
- /backups/restore-20261012t183101z-3529944/negative/ (the negative cases' artifacts; same removal)

## Phases (drill measurement, not an SLO result)

| Phase | From | To | Valid | Failed | Invalid | Success | Within 250 ms | p50 / p90 / p99 / max ms | By outcome |
|---|---|---|---|---|---|---|---|---|---|
| before the backup | 2026-10-12T18:31:07.684Z | 2026-10-12T18:33:15.609Z | 255 | 0 | 4 | 100.00% | 100.00% | 1 / 3 / 22 / 41 | ok 255, invalid 4 |
| restore point to declared failure | 2026-10-12T18:33:15.609Z | 2026-10-12T18:34:15.693Z | 121 | 0 | 2 | 100.00% | 100.00% | 2 / 37 / 73 / 77 | ok 121, invalid 2 |
| whole run | 2026-10-12T18:31:07.684Z | 2026-10-12T18:34:24.159Z | 376 | 0 | 6 | 100.00% | 100.00% | 1 / 5 / 62 / 77 | ok 376, invalid 6 |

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
| artifact | sha256:f1d521ef57fd50107be13898e44ad60ac562e453f8e35ac36fa1730e33df9b18 |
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
| run | restore-20261012t183101z-3529944 |
| scope | local (no Kubernetes, AWS or hosted CI) |
| targets | RTO 600 s, RPO 300 s, declared before the run |
| tree changes (git status --porcelain lines) | 0 |
