---
title: A drill's cleanup must survive the interrupt that triggers it, and must restore what the cleanup itself depends on first
date: 2026-10-13
category: workflow-issues
module: drill host script (scripts/drill.sh) and driver (internal/drill)
problem_type: workflow_issue
component: testing_framework
severity: high
applies_when:
  - "A host script starts a long-running container (a drill driver, a load client) that owns cleanup of what it created"
  - "A run can be interrupted (Ctrl-C, SIGTERM, a timeout) while it has changed shared state (a deploy, a lease, a stopped database)"
symptoms:
  - "M3 review P2: a Ctrl-C during a drill left records serving, the run's services/records copy, the node lease and the load run in place; drill.sh had removed the driver with docker rm -f, so the driver's own cleanup never ran"
  - "R1 review P2: an interrupt right after postgres-stop let the driver's destroy keep the run's database and roles (step retained, server unreachable) while verify-clean said clean"
  - "A live interrupt test sent SIGINT to a background drill and nothing happened: a non-interactive shell starts background jobs with SIGINT ignored"
tags: [drill, cleanup, trap, sigkill, docker-rm-f, sigterm, interrupt, teardown, postgres, verify-clean, background-job, sigint]
---

# A drill's cleanup must survive the interrupt that triggers it, and must restore what the cleanup itself depends on first

## Context

Each drill runs as a detached driver container in `dev` (plan KTD5). It deploys services, takes the node lease, starts a load run, and creates a `services/records` copy. Its deferred cleanup (`Session.Close`, `DestroyIfKnown`) undoes all of that. The host script `scripts/drill.sh` performs host-only steps such as stopping and starting `postgres`, and removes the driver container at the end.

Three bugs, found by review and live checks:

1. **SIGKILL skips the cleanup (ID91).** `drill.sh`'s EXIT/INT/TERM trap removed the driver with `docker rm -f`. That sends SIGKILL, so the driver's deferred functions and signal handlers never ran. A Ctrl-C left the service serving, the copy, the lease and the load running.
2. **The cleanup's dependency was down (ID96).** After the first fix, the trap signalled the driver to unwind, but did so before starting `postgres` again when the run had stopped it. The driver's destroy could not reach the database, so it recorded the database step `retained` (server unreachable). `verify-clean` still said clean.
3. **The interrupt test sent an ignored signal.** `make drill-interrupt-check` starts a real drill in the background and sends it SIGINT. A non-interactive shell starts background jobs with SIGINT ignored, so the drill never saw it. The check now starts the drill with `env --default-signal=INT` (`scripts/drill-interrupt-check.sh`).

## Guidance

Order of the host trap (`scripts/drill.sh`, ID91 and ID96):

1. Mark `driver_started` before `docker compose run -d`, so an interrupt during start-up still knows there is a driver to unwind.
2. Restore what the cleanup needs. If this run stopped `postgres`, start it again *before* signalling the driver.
3. Send the driver SIGTERM (through dev's init), keep serving its host-step requests while it unwinds, and wait up to 120 s. Ignore further INT/TERM while this runs.
4. Only then remove the container, saving its logs.
5. Verify independently from outside the driver: `drill verify-clean <kind> <run-id>` (`Env.Leftovers`). It checks that the node knows none of the kind's services, that the lease is not held by the run and the load run has stopped, and that the run's copy is gone. It also checks that any destroy of the run's services since the run started has its database step `removed`. Each leftover is logged `LEFTOVER` and fails the run.

General rules:
- `docker rm -f` and `docker kill` mean "no cleanup". Use them only after the process has had its chance (`docker stop -t N`, or SIGTERM plus a wait), and never as the trap's first action.
- A cleanup that runs in the thing being interrupted must be given the signal it handles, the time it needs, and the dependencies it calls.
- "The cleanup ran" is not evidence. Check the end state from outside, including steps the cleanup reported as `retained`.
- To test an interrupt, deliver a signal the target will actually receive. In scripts, background jobs ignore SIGINT unless restored (`env --default-signal=INT`), or use SIGTERM.

## Why This Matters

Drills deliberately put shared state into abnormal configurations: a stopped database, a bad release serving, a held lease. An interrupted drill is the moment that state most needs undoing, and it is exactly when a kill-first trap skips the undo. The second bug shows the other half. A cleanup can run to completion and still fail quietly, because a dependency the drill took away was not given back, and the cleanup reported that as a non-fatal `retained`.

## When to Apply

- Every script that starts a container which owns cleanup: drills, fresh clones (ID95 uses the same trap shape), negative-control runs, and later the model-serving demos.
- Any trap that changes shared services (stop/start) and also signals a process that needs them.

## Examples

Tests that fail on the previous scripts (`docs/evidence/r1/id96-controls/`):
- `TestDrillHostStartsPostgresBeforeTheDriverUnwinds` (`tests/repo/drill_host_test.go`) asserts that `postgres` is up when the driver is signalled.
- `TestLeftoversDatabaseKeptByTheRunsDestroy` and `TestLeftovers` (`internal/drill/drill_test.go`).

Live: `make drill-interrupt-check` interrupts a real `fault-rotation` drill during its load and verifies the end state independently (`docs/evidence/r1/id96-live/`).

## Related

- `docs/solutions/security-issues/destroy-must-not-delete-what-a-record-merely-references.md`: what the cleanup may delete.
- Plan ID86, ID88, ID91, ID95, ID96; KTD5.
- Workspace `CLAUDE.md`, "Shell errexit traps" and "Unique compose project names per run".
