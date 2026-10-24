#!/bin/sh
# make interrupted-destroy (AE6): deploy the sample, start a destroy, kill the
# node while the destroy drains the serving slot, restart the node, rerun the
# destroy, and print the inventory. The run holds the node's lease; every
# step's output and exit status is in runs/<run-id>/.
set -eu
project=${COMPOSE_PROJECT_NAME:-ch-cloud-developer-platform}
UID=$(id -u) GID=$(id -g)
export UID GID
service=records
run_id=interrupted-destroy-$(date -u +%Y%m%dT%H%M%SZ)-$$
out=runs/$run_id
mkdir -p "$out"
dev() { docker compose run --rm -e PLATFORM_RUN_ID="$run_id" dev "$@"; }

# step NAME CMD...: runs CMD, keeps its output in $out/NAME.txt, records its
# exit status on the same line.
step() {
  name=$1; shift
  rc=0
  "$@" > "$out/$name.txt" 2>&1 || rc=$?
  echo "interrupted-destroy: $name -> exit status $rc" | tee -a "$out/steps.txt"
  return 0
}
expect() { # NAME WANTED-STATUS
  got=$(sed -n "s/^interrupted-destroy: $1 -> exit status //p" "$out/steps.txt" | tail -n 1)
  [ "$got" = "$2" ] || { echo "interrupted-destroy: $1 exited $got, want $2" | tee -a "$out/steps.txt" >&2; exit 1; }
}

if [ -e "services/$service" ]; then
  echo "interrupted-destroy: services/$service exists; remove it first" >&2
  exit 2
fi
step lease dev platform lease acquire "$run_id" interrupted-destroy; expect lease 0
step create dev platform create "$service"; expect create 0
step build dev platform build "$service"; expect build 0
step deploy dev platform deploy "services/$service/service.yaml"; expect deploy 0
step heartbeat dev platform lease heartbeat "$run_id"; expect heartbeat 0

# Start the destroy and stop waiting after 1 s: the node is still draining
# the serving slot (5 s) when it is killed.
step destroy-start dev platform destroy "$service" --timeout 1s; expect destroy-start 1
docker compose kill node > "$out/kill.txt" 2>&1
echo "interrupted-destroy: node killed at $(date -u +%FT%T.%3NZ)" | tee -a "$out/steps.txt"
docker compose up -d --wait node > "$out/node-up.txt" 2>&1
echo "interrupted-destroy: node restarted at $(date -u +%FT%T.%3NZ)" | tee -a "$out/steps.txt"

step status-after-restart dev platform status "$service"; expect status-after-restart 0
grep -q '^destroy: in progress' "$out/status-after-restart.txt" \
  || { echo "interrupted-destroy: the destroy was not left in progress" | tee -a "$out/steps.txt" >&2; exit 1; }
step destroy-rerun dev platform destroy "$service"; expect destroy-rerun 0
step inventory dev platform inventory; expect inventory 0
step release dev platform lease release "$run_id"; expect release 0
if [ "$(cat "services/$service/.platform-created" 2>/dev/null)" = "$service" ]; then
  rm -r "services/$service"
fi
echo "interrupted-destroy: passed; outputs in $out" | tee -a "$out/steps.txt"
