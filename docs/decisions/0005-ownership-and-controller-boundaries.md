# 0005. Who owns what, and who may change it

Status: accepted (R1, U15). Summarises ownership rules decided across the milestones (plan ID47, ID60, ID61, ID74, ID86-ID88, ID91, KTD5); adds no new behaviour.

## Context

"Delete only what you provably created" was broken more than once while this release was built. One example: a destroy removed the shared base image (M2). Ownership has to rest on a record made by the owner when it created the object, never on a name.

## Decision

| Object | Owner, and its proof | Who may change or remove it |
|---|---|---|
| A service's state, releases, slots and release directories | the node. Its state file per service; a marker in each release directory names that release | only an operation on that service, one at a time (`busy` lock; the second gets 409 with the holder). Destroy removes a release directory only when its marker names that release |
| Database roles and databases | the node. It records each object before its `CREATE`; objects on another server are keyed by host | destroy drops only recorded objects. It reports others with the service's names as `retained`, and keeps the record when the server is unreachable |
| Registry manifests | the service whose `platform build` recorded the digest (ownership by record) | destroy deletes a manifest only if it was recorded for the service, lives in the service's own repository on `registry:5000`, and no other stored service references it. Everything else is `retained` with the reason |
| The node's run lease | the run that acquired it | only that run (heartbeat every 15 s); another run takes it over only 60 s after the last heartbeat, and the takeover is logged |
| A `services/<svc>` copy | the run whose `platform create` made it; the marker reads `<svc> run=<run-id>` | only that run removes it, and only after its own create succeeded |
| A drill's deployed services | the drill run; every release carries its run ID | a drill refuses a service the node already knows. It destroys a service only when every release carries its run ID, and destroys it however the drill ends |
| `restore-db` and its volume | the drill run that created it, recorded under `runs/<run-id>/host/` | only that run removes it; an existing restore-db is never adopted |
| A stopped `postgres` | the drill run that recorded stopping it | that run starts it again, from its exit trap |
| Backups | the operator | kept by `make clean`; removed only by `make purge-backups`, which checks the volume's labels |
| The stack's containers | `make up`, which records each container's Id and StartedAt | check-compose fails `container_replaced` for a container changed outside `make up`. A deliberate restart is accepted with a pre-action check and a logged reason |

Controller boundaries:

- The node is the single writer of node state, and it re-validates everything the CLI sends.
- The CLI never writes node state. The drill driver changes the stack only through the CLI, the node API and the load client's API.
- The host script does only what `dev` cannot do (no Docker socket), and only the allowlisted steps.

## Consequences

- A refusal path never deletes. A run's exit trap undoes only what that run recorded.
- `drill verify-clean` checks the result, and every leftover fails the run (ID91).
- Inventories list every object `owned-removed`, `retained` (with the reason and a removal command) or `failed-to-delete`.
