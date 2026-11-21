---
title: A drill's fault window starts when the fault is requested, not when the command that causes it returns
date: 2026-10-12
category: workflow-issues
module: fault and incident drills (drills/, internal/report, scripts/drill.sh)
problem_type: workflow_issue
component: testing_framework
severity: medium
applies_when:
  - "A drill report decides whether failures fall inside a fault window, or measures recovery or RTO from the fault"
  - "The fault is caused by a command that takes time to complete (docker compose stop, a deploy, a role change, a restore)"
symptoms:
  - "An outage drill on 376f8e1 failed failures_outside_the_fault: its first 503 came 80 ms before the host's done time for docker compose stop, which the report used as the fault start"
tags: [drill, fault-window, timeline, clock-authority, outage, rto, measurement, report]
---

# A drill's fault window starts when the fault is requested, not when the command that causes it returns

## Context

The database-outage drill (U14) asks the host to stop `postgres`, through a request file the driver writes (KTD5). It then checks that every failed valid attempt falls inside the fault window. The first version started the window at the host's *done* time, when `docker compose stop` returned. PostgreSQL goes down while that command is still running, so the load client's first 503 arrived 80 ms before the window opened. The drill reported `FAIL: failures_outside_the_fault` (`docs/evidence/runs/fault-outage-20261012t173117z-2850409/`, kept as found; plan ID84a). The service had behaved correctly. The window was wrong.

## Guidance

- Start a fault window at the moment the fault is **requested**: the driver's request time for a host step, or the timestamp of the API call that causes it. End it at the moment the fault is **removed and confirmed** (for the outage: `postgres` started and healthy).
- Record both host times for every host step, request and done, as separate timeline steps (ID84). The report then shows how long the cause itself took.
- Keep the report's other boundaries tied to the event that defines them, per KTD13. The incident drill's fault time is the node's `switching` timestamp for the bad release, not the CLI's deploy return. Recovery starts at the rollback release's `switching`, not when `platform rollback` exits.
- Report impact from the fault start to the first success after the last failure, alongside recovery from the fault's end (ID89b). The two answer different questions.

## Why This Matters

A failure window that opens late turns the first, most informative failures into "outside the fault". That makes a correct system fail its drill, or, if the bound is relaxed to compensate, hides a real early failure. The direction of the error depends on which side of the command the effect lands, so it can only be avoided by using the request time and recording the command's duration.

## When to Apply

- Every drill step that runs a command with a duration: `postgres-stop`/`-start`, `restore-db-up`, deploys, rotation, and in R1 any rerun of these.
- Any RTO or recovery figure: the clock starts at the declared fault, which the driver writes before it acts.

## Examples

The passing outage run on `84b7d9b` (`docs/evidence/m3.md`, Fault drills): stop requested 22:12:53.616, first failure 22:12:54.606, last failure 22:13:26.607, `postgres` started and healthy 22:13:32.651. 65 failed attempts, all inside the window, and 0 outside.

## Related

- Plan KTD5 (host steps by request and done files), KTD13 (clock authority), ID81, ID84, ID89.
- Workspace `CLAUDE.md`, "Evidence must prove what it claims" and "Assertions must be two-sided".
