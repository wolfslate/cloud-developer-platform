---
title: An evidence record piped through grep reported grep's exit status, not the checked command's
date: 2026-10-12
category: workflow-issues
module: evidence capture (docs/evidence)
problem_type: workflow_issue
component: testing_framework
severity: high
applies_when:
  - "An evidence file records a command's exit status, especially a negative control that must exit non-zero"
  - "A command's output is filtered (grep, grep -v, sed, tee, head) before it is written to an evidence file"
  - "A Makefile, CI script or drill driver decides pass or fail from a command that ends in a pipe"
symptoms:
  - "The first M0 negative-control record (check-compose.sh with registry's mem_limit removed) said 'exit status: 0' although check-compose had failed"
root_cause: logic_error
resolution_type: workflow_improvement
tags: [evidence, exit-status, shell-pipeline, pipefail, pipestatus, negative-control, verification, honest-reporting]
---

# An evidence record piped through grep reported grep's exit status, not the checked command's

## Context

M0's negative control runs `scripts/check-compose.sh` against a compose override that removes `registry`'s `mem_limit`, and must show that the check fails. The first capture filtered compose's progress lines out before saving:

```sh
{ echo "\$ ... scripts/check-compose.sh"
  ... scripts/check-compose.sh 2>&1 | grep -v '^ \(Container\|Volume\|Network\|Image\)\|^#\|^ *[a-z-]* *Built'
  echo "exit status: $?"; } > 11-negative-control.txt
```

The file said `exit status: 0`. That was the exit status of `grep -v`, which printed lines and so succeeded, not of `check-compose.sh`, which had exited 1. A negative control that records success for a failing check is worse than none: anyone reading it concludes the check cannot fail. The implementer noticed only because the number contradicted the FAIL line just above it.

## Guidance

Capture the command's own status before anything filters its output, and record it by name:

```sh
scripts/check-compose.sh > raw.txt 2>&1; rc=$?
{ grep '^check-compose' raw.txt; echo "check-compose exit status: $rc"; } > 11-negative-control.txt
```

This is the form `docs/evidence/m0/11-negative-control.txt` now has (`check-compose exit status: 1`).

- Run the checked command alone, redirect to a file, and take `$?` on the same line. Filter the file afterwards.
- Name whose status it is (`check-compose exit status`), never a bare `exit status`.
- Do not reach for `set -o pipefail` in `scripts/`. They are `sh` scripts, and `sh` differs by where they run: the `dev` image's dash (Debian trixie) accepts `pipefail`, but the host's dash (Ubuntu, 0.5.11) rejects it with `Illegal option -o pipefail`, and host-side scripts such as `scripts/check-compose.sh` run there. `${PIPESTATUS[0]}` is bash-only. Both checked on 2026-10-12. The run-then-filter form works in every shell.
- For a negative control, assert the expected non-zero status as well as recording it, so a wrong capture fails loudly instead of producing a plausible file.

## Why This Matters

In POSIX shells a pipeline's status is its last command's status. A filter that matches anything succeeds, so the same pipe produces "exit 0" whether the command passed or failed, and the evidence looks clean either way. This is the same failure as the locale that was never active in KW's evaluator: the record states a condition the run never proved. Drill drivers, `make ci` and the release report in later milestones all derive pass or fail from command status, so the trap will come back wherever output is filtered.

## When to Apply

- Every evidence file under `docs/evidence/`, and every negative control.
- `scripts/ci.sh` (planned in U15, not written yet), which the plan says writes each step's output to files: capture each step's status before any summarizing filter.
- The drill drivers' host-step done files (plan KTD5), which carry a timestamp and should carry the host command's own status.

## Examples

Before (status of `grep`):

```sh
scripts/check-compose.sh 2>&1 | grep -v 'Container'; echo "exit status: $?"   # prints 0
```

After (status of the command):

```sh
scripts/check-compose.sh > raw.txt 2>&1; rc=$?
grep -v 'Container' raw.txt; echo "check-compose exit status: $rc"            # prints 1
```

## Related

- KW evaluator lesson on evidence that does not prove its condition: `KW/agentic-code-reviewer/docs/solutions/workflow-issues/evidence-must-prove-what-it-claims.md` (workspace-relative; not in this repo).
- JH's single-runner lesson on writing run output to files and reading it after exit: `JH/workflow-management-app/docs/solutions/workflow-issues/one-playwright-runner-at-a-time-on-the-shared-e2e-database.md` (workspace-relative).
- `docs/evidence/m0.md`, negative-control row.
