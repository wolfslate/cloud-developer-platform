# 0002. A local node instead of kind

Status: accepted (M2, U6). The choice itself is the team lead's (plan Key Decisions, KTD1-KTD5, CH/BLOCKERS.md B1/B4); this ADR records how the implementer built it (plan ID36-ID47).

## Context

The source doc's local path deploys to `kind`. On this host `kind` and `k3d` need privileged containers, which the workspace rules reserve for the user's approval; no container may mount the Docker socket. The release still has to prove readiness gating, a previous release that keeps serving, rollback and restartable teardown.

## Decision

`node` is one Go binary in its own unprivileged container (host UID, 0.5 CPU, 640 MB, no host ports). It:

- pulls a release image by digest from the local registry (`registry:5000` only; any other host is refused) with go-containerregistry and verifies the digest it got;
- flattens it into `/var/lib/node/releases/<service>/<rN>/root` through `os.Root`: permission bits only (no setuid), no device nodes, FIFOs, symlinks or hard links, at most 512 MiB and 20 000 entries (directories count), paths at most 1024 bytes and 32 levels; the directory carries a marker naming its release;
- requires the entrypoint to be one static ELF binary (no `PT_INTERP`), because without a chroot an interpreter or shell would resolve on the node's own filesystem;
- runs, for a manifest that references `secret://<service>-db-app`, `<entrypoint> migrate` as `<db>_owner` (password file in a temporary directory outside the release root, removed after), then the release in slot `a` or `b` with `LISTEN_ADDR` and `ADMIN_ADDR` on `127.0.0.1`, its configuration, `DATABASE_USER` (the active login member) and `DATABASE_PASSWORD_FILE` (a 0600 file under the release directory, removed when the release stops), plus `GOMEMLIMIT` and `GOMAXPROCS` from the declared limits;
- probes the readiness path every 250 ms; the release record is written before the proxy moves (`switching` then `serving`), the previous slot drains for 5 s, gets SIGTERM, and SIGKILL after 10 s;
- proxies each configured service (`records` on 8080, `records-restore` on 8081) to the serving slot, answers 503 while nothing serves, and never retries (keep-alives off, ID34);
- keeps all state in one JSON file per service, written atomically; on boot it fails any unfinished release and operation with `node_restart` and relaunches the serving release, opening the proxy only after readiness passes. A serving process that exits on its own closes the proxy and is relaunched the same way; a relaunch is an operation that holds the service and retries 3 times (ID63);
- serializes operations per service (409 with the holder) and runs them asynchronously;
- creates the service's database (owned by `<db>_owner`), the NOLOGIN group `<db>_app` and two login members `<db>_app_a` and `<db>_app_b` (only the active one with LOGIN, and the incoming one during a rotation), with SCRAM verifiers and default privileges (ID13, ID28), recording each object before it creates it so a destroy drops only what it made (ID64); rotation follows KTD9 step 6 (ID59);
- hands a release only its own secrets: never the owner credential or one member of the pair, and never another service's (ID58); its secret endpoint never confirms that such a secret exists.

## What it does not do

There is no isolation between releases, or between a release and the node: they share the node's user, so a release could read the node's secret files. CPU and memory limits are not enforced per release; the container's own caps apply to the whole node. `status`, this ADR and the release report say so (`not enforced (local node)`, `not isolated (local node)`). Installing the same release on Kubernetes is pending (B1); the Helm chart is rendered and schema-checked on every deploy (ADR 0003).
