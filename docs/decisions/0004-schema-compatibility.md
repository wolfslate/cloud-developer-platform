# 0004. Schema changes are explicit, ordered and checked at every boundary

Status: accepted (R1, U15). Records the schema rules the record service, the node and the restore drill already follow (plan KTD10, KTD14, ID80); adds no new behaviour.

## Context

Releases, rollbacks and restores all meet the same database. A release whose binary expects another schema must never serve; a backup of one schema must never be restored under a binary of another.

## Decision

- **Ordered steps in the binary.** Migrations are ordered SQL files embedded in the service binary and applied by its `migrate` subcommand. The node runs that subcommand as the owner role before every release starts. Each step is recorded in `schema_migrations`. Migrations create tables only; the node's role setup grants access (ID28), and the app group cannot write `schema_migrations` (ID64).
- **One schema in the first release.** Schema version 1 (`records`, `receipts`). Rolling back to an earlier release therefore never crosses a schema change.
- **Readiness checks the version.** `/readyz` passes only when the database answers within 1 s and its schema version equals the binary's. A release against the wrong schema fails `readiness_timeout` and never takes traffic; the previous release keeps serving.
- **Backups name their schema.** The backup manifest records the schema version. The restore drill verifies it against the target binary's version before any restore, together with the artifact checksum. A mismatch is `schema_version_mismatch`, and no recovery is declared (R25, AE5).
- **Future changes are expand, then contract.** A change that drops or renames must first ship an expanding step that the previous binary tolerates. Rollback to that previous binary stays safe; the contracting step comes in a later release. Until a second schema version exists, this is a rule for the next change, not something this release tests.

## Consequences

- A rollback is safe by construction in this release.
- The first schema change must add a migration, raise the binary's schema version (readiness then enforces it), and keep the previous binary's readiness passing during the expand step. It must also extend the restore drill to a backup taken under the earlier version.
