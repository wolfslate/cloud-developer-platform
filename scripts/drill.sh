#!/bin/sh
# Usage: scripts/drill.sh incident|restore|fault-outage|fault-rotation
# The host side of a drill (plan KTD5). It starts the drill driver detached
# in dev, one process that holds the node's lease and every timed clock. When
# the driver asks for a step only the host can do, by writing
# runs/<run-id>/host/NN-<action>.request, it performs that step if the
# action is on the allowlist below, and writes NN-<action>.done with its
# exit status and the UTC time it finished. It waits for the driver,
# records the driver's exit status, and puts back anything a host step left
# behind (a running restore-db, a stopped postgres). make runs it under
# one-runner.sh.
set -eu
kind=${1:-}
case $kind in
  incident|restore|fault-outage|fault-rotation) ;;
  *) echo "usage: $0 incident|restore|fault-outage|fault-rotation" >&2; exit 2 ;;
esac
project=${COMPOSE_PROJECT_NAME:-ch-cloud-developer-platform}
UID=$(id -u) GID=$(id -g)
export UID GID
run_id=$kind-$(date -u +%Y%m%dt%H%M%Sz)-$$
out=runs/$run_id
mkdir -p "$out/host"
name=ch-cdp-drill-$run_id
log() { echo "drill.sh: $*" | tee -a "$out/host.log"; }

# What only the host can see (R27): Docker's own versions and resources.
server=$(docker version --format '{{.Server.Version}}')
compose=$(docker compose version --short)
info=$(docker info --format '{{.NCPU}} CPUs, {{.MemTotal}} bytes')
printf 'docker %s; compose %s; %s\n' "$server" "$compose" "$info" > "$out/host-context.txt"

# run_action ACTION LOG: runs perform ACTION with its output appended to LOG
# and its exit status in $action_rc. The step runs with set -e in a subshell
# outside any condition, so a failing command inside it fails the step
# (ID68).
run_action() {
  set +e
  ( set -e; perform "$1" ) >> "$2" 2>&1
  action_rc=$?
  set -e
}

# perform ACTION: one allowlisted host step.
perform() {
  case $1 in
    restore-db-up)
      docker compose --profile restore up -d --wait restore-db ;;
    restore-db-remove)
      docker compose --profile restore rm -sf restore-db
      if docker volume inspect "${project}_restore-data" >/dev/null 2>&1; then
        docker volume rm "${project}_restore-data"
      fi
      left=$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=restore-db")
      [ -z "$left" ] ;;
    postgres-stop)
      scripts/stack-baseline.sh pre-action postgres "$out/host/postgres-pre-action.txt"
      docker compose stop postgres ;;
    postgres-start)
      docker compose up -d --wait postgres
      scripts/stack-baseline.sh accept postgres "drill $run_id stopped and started postgres on purpose" "$out/host/postgres-pre-action.txt" ;;
    *)
      echo "not an allowlisted host step: $1" >&2
      return 2 ;;
  esac
}

log "run $run_id: starting the driver in container $name"
docker compose run -d --name "$name" dev sh -c 'go build -o /tmp/drill ./cmd/drill && exec /tmp/drill "$0" "$1"' "$kind" "$run_id" > "$out/driver-container.txt"
while :; do
  running=$(docker inspect -f '{{.State.Running}}' "$name")
  for req in "$out"/host/*.request; do
    [ -e "$req" ] || continue
    base=${req%.request}
    [ ! -e "$base.done" ] || continue
    action=$(cat "$req")
    log "host step $action requested"
    run_action "$action" "$base.out"
    rc=$action_rc
    at=$(date -u +%Y-%m-%dT%H:%M:%S.%3NZ)
    printf 'status=%s at=%s\n' "$rc" "$at" > "$base.done.tmp"
    mv "$base.done.tmp" "$base.done"
    log "host step $action -> exit status $rc at $at"
  done
  [ "$running" = true ] || break
  sleep 1
done
rc=$(docker inspect -f '{{.State.ExitCode}}' "$name")
docker logs "$name" > "$out/driver.stdout" 2>&1
docker rm "$name" > /dev/null

# Put back what a host step may have left, if the driver stopped early.
restore=$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=restore-db")
if [ -n "$restore" ]; then
  log "cleanup: restore-db still exists; removing it"
  run_action restore-db-remove "$out/host.log"
  crc=$action_rc
  log "cleanup: restore-db-remove -> exit status $crc"
  [ "$crc" = 0 ] || rc=1
fi
pg=$(docker compose ps -q postgres)
if [ -z "$pg" ]; then
  log "cleanup: postgres is not running; starting it"
  run_action postgres-start "$out/host.log"
  crc=$action_rc
  log "cleanup: postgres-start -> exit status $crc"
  [ "$crc" = 0 ] || rc=1
fi
log "run $run_id: driver exit status $rc; outputs in $out"
exit "$rc"
