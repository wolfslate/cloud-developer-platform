#!/bin/sh
# make interrupted-destroy (AE6): deploy the sample, start a destroy, kill the
# node while the destroy drains the serving slot, restart the node, rerun the
# destroy, and print the inventory. The run holds the node's lease, refuses a
# service the node already knows, and destroys only a service whose every
# release it made. The node restart is a deliberate one, accepted into the
# container identity baseline (stack-baseline.sh). Every step's output and
# exit status is in runs/<run-id>/.
set -eu
UID=$(id -u) GID=$(id -g)
export UID GID
service=records
drill=interrupted-destroy
run_id=interrupted-destroy-$(date -u +%Y%m%dT%H%M%SZ)-$$
out=runs/$run_id
cli="dev platform"
mkdir -p "$out"
dev() { docker compose run --rm -e PLATFORM_RUN_ID="$run_id" dev "$@"; }
. scripts/lib.sh

if [ -e "services/$service" ]; then
  echo "interrupted-destroy: services/$service exists; remove it first" >&2
  exit 2
fi
require_unknown_service "$service" unknown-before-lease
step lease dev platform lease acquire "$run_id" interrupted-destroy; expect lease 0
require_unknown_service "$service" unknown-under-lease
step create dev platform create "$service"; expect create 0
step build dev platform build "$service"; expect build 0
step deploy dev platform deploy "services/$service/service.yaml"; expect deploy 0
step heartbeat dev platform lease heartbeat "$run_id"; expect heartbeat 0
require_own_releases "$service" own-before-destroy
step pre-action scripts/stack-baseline.sh pre-action node "$out/node-pre-action.txt"; expect pre-action 0

# Start the destroy and stop waiting after 1 s: the node is still draining
# the serving slot (5 s) when it is killed.
step destroy-start dev platform destroy "$service" --timeout 1s; expect destroy-start 1
step kill docker compose kill node; expect kill 0
echo "interrupted-destroy: node killed at $(date -u +%FT%T.%3NZ)" | tee -a "$out/steps.txt"
step node-up docker compose up -d --wait node; expect node-up 0
echo "interrupted-destroy: node restarted at $(date -u +%FT%T.%3NZ)" | tee -a "$out/steps.txt"
step accept scripts/stack-baseline.sh accept node "interrupted-destroy $run_id killed and restarted the node on purpose" "$out/node-pre-action.txt"
expect accept 0

step status-after-restart dev platform status "$service"; expect status-after-restart 0
grep -q '^destroy: in progress' "$out/status-after-restart.txt" || fail "the destroy was not left in progress"
require_own_releases "$service" own-before-rerun
step destroy-rerun dev platform destroy "$service"; expect destroy-rerun 0
step inventory dev platform inventory; expect inventory 0
step release dev platform lease release "$run_id"; expect release 0
marker=$(cat "services/$service/.platform-created" 2>/dev/null || true)
if [ "$marker" = "$service run=$run_id" ]; then
  rm -r "services/$service"
fi
echo "interrupted-destroy: passed; outputs in $out" | tee -a "$out/steps.txt"
