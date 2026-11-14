# Runbook: restore the records database from a backup

Scope: local stack. `make restore-drill` follows these steps and measures
RTO and RPO against the declared targets (`drills/restore/config.yaml`:
RTO 10 minutes, RPO 5 minutes).

## Taking a backup

1. Pause the writers. The drill pauses its client, then closes the
   service's write gate (writes get 503) through the node:
   `POST /v1/services/records/write-gate {"open": false}`.
2. Wait until `GET /v1/services/records/inflight` reports 0. Abort if it
   stays above 0 for 10 s.
3. Record the boundary: the maximum acknowledged record ID, the row counts
   and the logical checksum (SHA-256 over records and receipts in ID order).
4. `pg_dump -Fc` as `platform_ops` into `/backups/<id>/records.dump`. Write
   the artifact checksum and `manifest.json` (schema version, boundary,
   checksums) next to it. Open the gate and resume the writers.

The backups volume (`ch-cloud-developer-platform-backups`) outlives the
stack. `make purge-backups` removes it.

## Restoring

1. Verify the artifact before anything else: its checksum must match the
   manifest, and the manifest's schema version must equal the service's
   (1). A corrupted artifact or another schema version stops here, and no
   recovery is declared.
2. Start the empty target server: `docker compose --profile restore up -d
   --wait restore-db` (a host step).
3. Have the node set up the roles and the empty database on it:
   `POST /v1/services/records-restore/database`. The restore instance runs
   under the identity of `records` (its roles and credentials), because
   `pg_restore` keeps ownership and grants by role name.
4. `pg_restore --exit-on-error --single-transaction -d records` as the
   restore server's superuser. Without step 3 this fails and leaves
   nothing behind; the drill proves that once per run.
5. Deploy `records-restore`. The node gives it `restore-db` as its
   database endpoint from its database target; its manifest cannot name a
   server (a manifest setting `DATABASE_HOST` is refused). It serves on
   `node:8081`.
6. Verify before declaring recovery: schema version, record identities
   (missing IDs named), row counts, logical checksum, sequence state, a
   replay of an acknowledged write (the original receipt must come back),
   and a new write (its ID must be above the restored ones).
7. Afterwards: `bin/platform destroy records-restore`, then remove the
   server and its volume (a host step). The backup stays, retained.

RTO runs from the declared failure to the end of step 6. RPO runs from
the restore point to the declared failure; the report lists the
acknowledged writes the restore does not hold.
