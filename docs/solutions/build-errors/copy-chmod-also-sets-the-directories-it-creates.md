---
title: COPY --chmod also sets the mode of the directories it creates, so a 0644 copy left Prometheus unable to read its rules
date: 2026-10-12
category: build-errors
module: Dockerfile (prometheus and grafana targets)
problem_type: build_error
component: infrastructure
symptoms:
  - "The first live incident drill reported FAIL: alert_not_fired; Prometheus was running and healthy but had loaded no rules"
  - "No error anywhere: the container started, /-/ready answered, and the rule file existed in the image"
root_cause: config_error
resolution_type: config_change
severity: high
retire_when: "BuildKit stops applying --chmod to the parent directories COPY creates; check with a two-line Dockerfile (COPY --chmod=0644 f /new/dir/f; RUN stat -c %a /new/dir) built through docker compose build"
tags: [dockerfile, copy-chmod, buildkit, permissions, prometheus, grafana, rules-not-loaded, silent-failure, alerting]
---

# COPY --chmod also sets the mode of the directories it creates, so a 0644 copy left Prometheus unable to read its rules

## Problem

The `prometheus` image target copied its configuration and rule file with `COPY --chmod=0644 observability/prometheus/rules/records.yml /etc/prometheus/rules/records.yml`. The `rules/` directory did not exist in the base image, so COPY created it, with mode 0644 as well. A directory without the execute bit cannot be traversed, so the Prometheus process (running as the host UID, not root) could not open the rule file. Prometheus started without any rules. Its health and readiness endpoints were fine, and nothing reported an error that anyone was watching. The alert could never fire.

## Symptoms

- The first live incident drill (`docs/evidence/runs/incident-20261012t151724z-1323446/`, kept as found) ended `FAIL: alert_not_fired` after its 10-minute bound. It still rolled back, which is the path the plan requires (`docs/evidence/m3.md`, Incident drill).
- `docker compose ps` showed Prometheus healthy, and `promtool check rules` on the repo's file passed. Both were true and both were irrelevant.

## What Didn't Work

- **Checking that the file is in the image.** It was. Reading it needs every directory on its path to be traversable by the reading user.
- **Relying on the container's health check.** Prometheus is healthy with zero rules. A healthy server is not one that loaded what you gave it.
- **Unit-testing the rule file.** `promtool test rules` proves the expressions, not that the running server loaded them.

## Solution

1. The copies of Prometheus and Grafana configuration use `--chmod=0755` (`Dockerfile`, the `prometheus` and `grafana` targets, plan ID82). The files become executable too, which is harmless for configuration and keeps the created directories traversable.
2. `scripts/check-compose.sh` asserts what the running services loaded: both alert rules present and healthy in Prometheus, and the loadgen, records and node scrape targets present. The incident driver checks the rules before it starts. A rendered negative control runs Prometheus with an empty configuration and expects five FAIL lines (ID90).

Reproduced on this host on 2026-10-12 through `docker compose build` (BuildKit, engine 29.1.3). After `COPY --chmod=0644 f.yml /etc/newdir/f.yml`, `stat` showed `644 /etc/newdir`. With `--chmod=0755` it showed `755 /etc/newdir2`.

## Why This Works

BuildKit applies `--chmod` to every path the COPY instruction creates, the parent directories included, not only to the copied file. Directories need `x` to be entered. A mode suited to a file (0644) therefore makes a new directory unusable for every user except root. Root ignores the permission bits, which is why the copy looks fine in a root shell inside the image. Choosing a mode that is valid for both (0755), or creating the directory first with its own mode, avoids it. Checking the running service's loaded state is what catches any other way the same silent failure could happen.

## Prevention

- When a COPY creates a directory, either give `--chmod` a mode that works for directories (0755, or 0750 with a matching group) or create the directory first (`RUN install -d -m 0755 …`) and then copy the file with 0644. This applies to every image target in this repo and to the later model-serving work.
- For any service that loads configuration (Prometheus rules and targets, Grafana provisioning, postgres init scripts), check from outside what it actually loaded, through its API or catalog, and keep a negative control where it loaded nothing. "The file exists" and "the server is healthy" are not that check.
- Test images as the user they run as. A probe like `docker compose run --rm --entrypoint sh prometheus -c 'cat /etc/prometheus/rules/records.yml'` runs as the service's user, while `docker exec -u 0` hides the problem.

## Related Issues

- Plan ID82 and ID90; `docs/evidence/m3.md` (Incident drill, negative controls).
- Workspace `CLAUDE.md`, "Evidence must prove what it claims": the drill's `alert_not_fired` outcome was the honest report of exactly this.
