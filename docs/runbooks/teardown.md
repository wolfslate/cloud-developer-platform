# Runbook: teardown

Scope: the local platform (compose project `ch-cloud-developer-platform`). Kubernetes and AWS teardown are pending (B1, B2).

## Remove one service

```sh
bin/platform destroy records          # or: docker compose run --rm dev platform destroy records
bin/platform inventory                # the node's view; "destroyed" lists what the destroy removed
```

The destroy stops both slots (the serving one drains for 5 s first), removes each release directory that carries the node's marker for that release, deletes each image manifest that `platform build` recorded for the service, is in its own repository (`ch/records` or `ch/records-drillbad`) and that no other service's release uses, and drops the service's database and the roles the node recorded creating. Nothing else is touched: any other image a release referenced, and any role or database of the service's names that the node did not create, is listed as `retained` with the reason and a removal command, to run only after checking nothing else needs it.

If it fails or is interrupted (`destroy_incomplete`, or the node restarted: `node_restart`), `platform status records` shows `destroy: in progress`. Rerun the same command: steps recorded as finished are skipped. A step that keeps failing is reported as `failed-to-delete` with its error. Fix the cause and rerun; never remove the object by hand while the record says it is the node's.

## Remove the whole stack

```sh
make clean
```

`make clean` brings the stack up if needed and destroys every service through the node. It saves the node's inventory, lists the project's containers, volumes and networks, runs `docker compose --profile '*' down -v`, lists them again, and merges the three offline. It prints one line per object:

- `owned-removed`: created by the platform and now gone, including the registry blobs (the `registry-data` volume);
- `retained`: the backups volume `ch-cloud-developer-platform-backups`, which outlives the stack (KTD15); remove it with `make purge-backups`, which refuses unless the volume's labels mark it as this repo's backups volume;
- `failed-to-delete`: still present, with the reason. `make clean` exits non-zero when any exist.

The outputs are in `runs/clean-<time>/`. `make clean` is safe to rerun.

## Interrupted runs

Only one demo, drill or end-to-end run uses the stack at a time: the node's lease refuses a second run (423 with the holder), and `scripts/one-runner.sh` holds a host-wide lock for the whole run and refuses to start while another run's dev container is up. `make demo`, `make interrupted-destroy` and `make failure-deploys` refuse to start when the node already has state for `records` (they work only on a service they create), and destroy it only when every release carries their run ID. If one refuses, look at `platform status records` and destroy the service yourself if it is yours. A run that died keeps the lease until 60 s after its last heartbeat; after that the next run takes it over and the node logs the takeover. To give a lease back by hand: `docker compose run --rm dev platform lease release <run-id>`.

A demo or check that stops early can leave `services/records/`. Remove it only if `services/records/.platform-created` says `records run=<run-id>` for the run that stopped, which proves that run's `platform create` made it; a drill or demo removes only a copy whose marker names its own run.
