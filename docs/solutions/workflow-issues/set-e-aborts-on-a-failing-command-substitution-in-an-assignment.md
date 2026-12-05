---
title: Under set -e, x=$(cmd && echo y) aborts the script when cmd fails, because the assignment takes the substitution's status
date: 2026-10-12
category: workflow-issues
module: check and evidence scripts (scripts/*.sh)
problem_type: workflow_issue
component: testing_framework
severity: medium
applies_when:
  - "A script under set -e assigns a command substitution whose last command can legitimately fail (grep -c with no match, docker inspect of something already gone, cmd && echo marker)"
  - "A check or teardown script records leftovers or counts after the main work, where 'nothing found' is a normal result"
symptoms:
  - "The full M2 negative-control run at f226acb matched all 15 controls but exited 1 on the leftover-count line, because the run's backups volume was already gone"
root_cause: logic_error
resolution_type: code_fix
tags: [shell, set-e, errexit, command-substitution, posix-sh, dash, bash, exit-status, negative-control, teardown]
---

# Under set -e, x=$(cmd && echo y) aborts the script when cmd fails, because the assignment takes the substitution's status

## Context

`scripts/check-compose-negctl.sh` runs under `set -eu`. After all controls pass, it counts what its throwaway project left behind. One part of that line appended `+backups` when the project's backups volume still existed:

```sh
left="$left volumes=...$(docker volume inspect "$neg-backups" >/dev/null 2>&1 && echo "+backups")"
```

When the volume was already gone, which is the good outcome, `docker volume inspect` failed and the `&&` list returned 1. A plain assignment's exit status is the status of the last command substitution in it, and `set -e` treats a failing simple command as fatal. So the script exited 1 after every control had matched. That cost a complete negative-control run to diagnose (commit message of 6c09881).

`cmd && echo y` is usually safe under `set -e`, because a failure on the left of `&&` is exempt from errexit. Inside `$(...)` in an assignment the exemption does not reach the outer shell, because the assignment as a whole failed.

## Guidance

- End every command substitution whose inner command may legitimately fail with `|| true`, or use a form that always succeeds. The fixed line reads `$(docker volume inspect … && echo "+backups" || true)`, and the script's other counting substitutions (`grep -c … || true`) already followed that pattern.
- Watch for the opposite trap in bash: `local x=$(…)` and `export x=$(…)` return their own status (0), so the substitution's failure is hidden. Declare first and assign on a separate line when the status matters.
- When the status is meant to stop the script, keep it, but make the message say which check failed, since `set -e` exits silently.

Checked on this host on 2026-10-12, in both dash (`/bin/sh`) and bash:

```sh
set -e; x=$(false && echo y); echo survived           # exits 1, prints nothing
set -e; x=$(false && echo y) || true; echo survived   # prints survived
set -e; if x=$(false && echo y); then :; fi; echo ok  # prints ok (condition context)
```

## Why This Matters

Check, teardown and evidence scripts are where "the thing is absent" is the expected, passing result: no leftovers, no backups volume, zero FAIL lines. Under `set -e` those absent results turn into a silent exit 1 at the end of a long run. The failure looks like the check failing, so the run is distrusted or repeated when nothing was wrong. The `||` fix is one token, but it has to be there before the long run.

## When to Apply

- Every `scripts/*.sh` that uses `set -e`. Today that is `check-compose.sh`, `check-compose-negctl.sh`, `demo.sh`, `interrupted-destroy.sh`, `inventory-host.sh`, `mirror-base.sh`, `sample-memory.sh`, `fresh-clone.sh` and `clean.sh`. Later it includes the drill wrappers and `scripts/ci.sh` (planned, U15).
- Any review of a script that counts or probes after its main work.

## Examples

Before:

```sh
left="$left$(docker volume inspect "$neg-backups" >/dev/null 2>&1 && echo "+backups")"
```

After:

```sh
left="$left$(docker volume inspect "$neg-backups" >/dev/null 2>&1 && echo "+backups" || true)"
```

## Related

- `docs/solutions/workflow-issues/pipeline-exit-status-is-the-filters-not-the-commands.md`: the sibling trap, where a pipe reports the wrong status instead of aborting.
- KW: `KW/agentic-code-reviewer/docs/solutions/workflow-issues/evidence-must-prove-what-it-claims.md` (workspace-relative).
