# Runbook: interrupted operations

## A deploy, rollback or rotation was interrupted

Stopping the CLI does not cancel the operation: the node finishes it
(`bin/platform status records` shows it running, then its outcome). If the
node itself restarted, every unfinished release is marked
`failed(node_restart)` and the release recorded as serving is started again.
The proxy opens only after it passes readiness.

A second mutating command while an operation runs is refused with exit 4 and
the holder's operation ID; wait for it, then retry.

## A destroy was interrupted

`bin/platform status records` shows `destroy: in progress`. Run the same
`bin/platform destroy records` again: it continues with the steps not yet
recorded as done. A step that cannot finish is reported `failed-to-delete`
with its error. If the database server was down, the database step is
`retained` with that reason; destroy again once it is up. Details in
`docs/runbooks/teardown.md`.

## A drill, the demo or CI was interrupted

- Ctrl-C on `make incident-drill`, `restore-drill` or `fault-drill`:
  - the host script asks the driver to stop, and keeps doing the host steps
    the driver still needs while it destroys what it deployed, stops its
    load and gives back the lease;
  - it then removes the driver container, starts postgres again if the run
    stopped it, and removes the restore server only if this run created it.
- It finishes with `drill verify-clean`. A line `verified clean` means the
  node knows none of the run's services, the lease is free and the load has
  stopped. A `LEFTOVER:` line names what remains, and the run exits non-zero
  (`runs/<run-id>/verify-clean.txt`). `make drill-interrupt-check` tests
  exactly this on a live drill.
- If the host itself died mid-run, check by hand:

  ```sh
  docker compose run --rm dev sh -c 'go build -o /tmp/drill ./cmd/drill && exec /tmp/drill verify-clean <kind> <run-id>'
  ```

  Then destroy a service the run made with `bin/platform destroy records`
  (its releases carry the run ID; `bin/platform status records` shows it).
- A run that died keeps the node's lease until 60 s after its last
  heartbeat; the next run then takes it over and the node logs the
  takeover. To give it back at once:
  `docker compose run --rm dev platform lease release <run-id>`.
- A leftover `services/records/` copy may be removed only if its
  `.platform-created` marker reads `records run=<that run's id>`.

## Another run is in progress

`scripts/one-runner.sh` holds a host-wide lock for the whole of a demo,
drill, CI or clean run, and refuses while a one-off `dev` container of the
project runs. Wait for the other run; never remove its containers.
