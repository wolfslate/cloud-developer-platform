# Runbook: record service failure alert

Scope: local stack. The alert and the drill measure the synthetic client's
traffic; they are drill measurements, not SLO results.

## Alerts

- `RecordsFailureRatioHigh`: more than 5% of valid client requests failed
  in the last 5 minutes, with at least 100 valid requests in that window,
  for 1 minute (rules: `observability/prometheus/rules/records.yml`).
- `LoadgenTelemetryMissing`: the client's last attempt is more than 60 s
  old, or its series has been absent for a minute, for 1 minute. With no
  fresh telemetry the failure ratio has no value at all (it never reads as
  healthy).

## When `RecordsFailureRatioHigh` fires

1. Look at what serves now and what changed last:

   ```sh
   bin/platform status records
   ```

   The newest release record shows its kind, source, digest and the run
   that made it.
2. If the failures began with the newest release, roll back. This is the
   recovery action the incident drill runs:

   ```sh
   bin/platform rollback records
   ```

   Rollback deploys the previous eligible release (same digest and
   configuration) through the readiness gate, and never returns to a
   rolled-back release (KTD4).
3. Confirm recovery: the failure ratio in the `records` Grafana dashboard
   falls, and five consecutive one-minute windows with at least 20 valid
   requests each have no failure (the drill's recovery rule).
4. If no earlier release exists (`no_previous_release`), or the failures
   did not start with a deploy, check the database first. While PostgreSQL
   is down, the service's readiness answers 503 and writes fail; they
   recover on their own once it is back (`make fault-drill` measures this).
   If the data itself is lost, follow `docs/runbooks/restore.md`.

## The drill

`make incident-drill` deploys the drill's bad revision (`records-drillbad`,
which fails every fourth create) under the fixed load, waits for the
alert, runs step 2, and observes step 3. Its report, built from raw data,
is in `runs/<run-id>/report.md`. It runs alone on the stack (one-runner and
the node's lease).
