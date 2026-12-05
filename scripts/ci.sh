#!/bin/sh
# Usage: scripts/ci.sh [output dir]   (make ci; plan U15, KTD20)
# The local CI: in order, check-compose, format and lint, unit tests
# (manifest fixtures, report builders and the repo checks included),
# integration tests, the Helm render with kubeconform, the promtool rule
# tests, actionlint on the workflow, and the e2e lifecycle smoke under the
# node's run lease. Each step's output is in <dir>/NN-<step>.txt and its exit
# status on its own line in <dir>/steps.txt. Every step runs; the script
# exits 1 if any failed. The drills and the fresh clone are separate
# (make incident-drill, restore-drill, fault-drill, fresh-clone).
set -u
out=${1:-runs/ci-$(date -u +%Y%m%dt%H%M%Sz)-$$}
mkdir -p "$out"
# Assigned before use, so a failing git stops the run (ID69).
head=$(git rev-parse HEAD) || exit 1
porcelain=$(git status --porcelain) || exit 1
dirty=0
[ -z "$porcelain" ] || dirty=$(printf '%s\n' "$porcelain" | grep -c .)
echo "ci: commit $head; git status --porcelain lines: $dirty" | tee "$out/steps.txt"
status=0 n=0
for step in check-compose lint test test-integration helm-check rules-test actionlint failure-deploys; do
  n=$((n + 1))
  file=$(printf '%s/%02d-%s.txt' "$out" "$n" "$step")
  make "$step" > "$file" 2>&1
  rc=$?
  echo "ci: $step -> exit status $rc" | tee -a "$out/steps.txt"
  [ "$rc" = 0 ] || status=1
done
echo "ci: exit status $status; outputs in $out" | tee -a "$out/steps.txt"
exit "$status"
