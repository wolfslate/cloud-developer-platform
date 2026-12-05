---
title: The registry image exits 2 on SIGTERM, so an exit-code check turned a routine stop into a refused make up
date: 2026-10-13
category: workflow-issues
module: stack baseline (scripts/stack-baseline.sh) and fresh clone (scripts/fresh-clone.sh)
problem_type: workflow_issue
component: infrastructure
severity: medium
applies_when:
  - "A check judges stopped containers by exit code (0 or 143 as clean, anything else as abnormal)"
  - "A script stops (rather than removes) another project's containers and expects that project to start cleanly afterwards"
symptoms:
  - "After make fresh-clone, the main stack's next make up refused: stack-baseline.sh found the recorded registry container stopped with exit code 2"
retire_when: "The registry image exits 0 or 143 on SIGTERM; check with docker compose stop registry, then docker inspect --format '{{.State.ExitCode}}' on its container"
tags: [docker, registry, sigterm, exit-code, compose-stop, compose-down, stack-baseline, fresh-clone]
---

# The registry image exits 2 on SIGTERM, so an exit-code check turned a routine stop into a refused make up

## Context

`scripts/stack-baseline.sh up` records each service container and refuses to start the stack over a recorded container that is stopped with an abnormal exit. Clean means exit 0, or 143 (128 + SIGTERM). That rule exists so a crash (for example a Go panic, exit 2) is not silently papered over by a restart, which would also reset `memory.events` (workspace `CLAUDE.md`).

`scripts/fresh-clone.sh` stopped the main project (`docker compose stop`) before running a clone. The CNCF Distribution `registry` image exits **2** on SIGTERM. So after every fresh clone, the main stack's next `make up` refused, as if the registry had crashed. The ID96 live check found it (plan ID97).

## Guidance

- When a script needs another project out of the way, take it **down** (`docker compose --profile '*' down`, without `-v`: containers removed, every volume kept), not `stop`. A removed container has no exit code to misjudge, and the next `up` creates fresh containers and a fresh baseline.
- Keep the abnormal-exit rule as it is. Exit 2 is also what a Go panic returns, so the rule cannot tell a registry shutdown from a crash. Don't add per-image exceptions; avoid creating stopped containers instead.
- When adding a service image, check its SIGTERM exit code once (`docker compose stop <svc>`, then `docker inspect --format '{{.State.ExitCode}}'`). Note it in the compose file if it is not 0 or 143.

## Why This Matters

Exit codes on SIGTERM are not standardized across images. A check that rightly treats unknown exit codes as crashes will refuse stacks that were merely stopped, and the obvious fix (allow exit 2) would hide real panics. The repo-level fix is to make the routine path not leave stopped containers behind.

## When to Apply

- Any new script that pauses the main stack: later drills, the model-serving demos, reviewer probes.
- Any new long-running service added to `compose.yaml`.

## Examples

`make fresh-clone-restart-check` brings the main stack up, runs a fresh clone (`build`), and requires the next `make up` to succeed, then runs `make down`. With `stop` restored in `fresh-clone.sh`, it fails at that `make up` (`docs/evidence/r1/id97-control/`; live pass in `docs/evidence/r1/id97-live/`).

## Related

- Plan ID95, ID97; DC's stack-identity baseline adopted as ID66.
- `docs/solutions/workflow-issues/drill-cleanup-must-survive-the-interrupt-that-triggers-it.md`.
