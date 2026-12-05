#!/bin/sh
# Usage: scripts/drill.sh incident|restore|fault-outage|fault-rotation
# The host side of a drill (plan KTD5). It starts the drill driver detached
# in dev, one process that holds the node's lease and every timed clock. When
# the driver asks for a step only the host can do, by writing
# runs/<run-id>/host/NN-<action>.request, it performs that step if the
# action is on the allowlist below, and writes NN-<action>.done with its
# exit status and the UTC time it finished. It waits for the driver and
# records the driver's exit status.
#
# It undoes only what it did (ID88). restore-db-up refuses an existing
# restore-db container or volume, and every object a step creates or stops
# is recorded under runs/<run-id>/host/. On any exit (Ctrl-C included) an
# EXIT/INT/TERM trap first asks the driver to stop (SIGTERM through dev's
# init), and keeps serving its host steps while the driver destroys what it
# deployed, stops the load and gives back the lease (up to 120 s). Only then
# does it remove the driver container. Before signalling the driver it starts
# postgres again if this run stopped it, so the destroy can drop the run's
# database and roles (ID96). It removes the restore-db this run created (after recording
# its memory events, OOM kills and restarts); a restore-db the run did not
# create is never touched. Last, `drill verify-clean` checks from dev that
# the node knows none of the run's services, the lease is free and the load
# has stopped; anything left is reported as LEFTOVER and fails the run
# (ID91). make runs it under one-runner.sh.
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
host=$out/host
mkdir -p "$host"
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

restore_container() {
  docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=restore-db"
}

# perform ACTION: one allowlisted host step.
perform() {
  case $1 in
    restore-db-up)
      existing=$(restore_container)
      [ -z "$existing" ] || { echo "restore-db already exists ($existing); not this run's, not touching it" >&2; return 1; }
      if docker volume inspect "${project}_restore-data" >/dev/null 2>&1; then
        echo "volume ${project}_restore-data already exists; not this run's, not touching it" >&2
        return 1
      fi
      # Recorded before the create, so a create that fails half-way is
      # still cleaned up.
      touch "$host/created-restore-db"
      docker compose --profile restore up -d --wait restore-db ;;
    restore-db-remove)
      [ -e "$host/created-restore-db" ] || { echo "this run did not create restore-db; not removing it" >&2; return 1; }
      c=$(restore_container)
      if [ -n "$c" ]; then
        facts=$(docker inspect -f 'OOMKilled={{.State.OOMKilled}} RestartCount={{.RestartCount}}' "$c")
        events=$(docker exec "$c" cat /sys/fs/cgroup/memory.events 2>/dev/null || echo unreadable)
        printf '%s\n%s\n' "$facts" "$events" >> "$host/restore-db-facts.txt"
      fi
      docker compose --profile restore rm -sf restore-db
      if docker volume inspect "${project}_restore-data" >/dev/null 2>&1; then
        docker volume rm "${project}_restore-data"
      fi
      left=$(restore_container)
      [ -z "$left" ]
      rm "$host/created-restore-db"
      # The removal is done; now judge the server's run (it must not have
      # been OOM-killed or restarted).
      case $(cat "$host/restore-db-facts.txt" 2>/dev/null || true) in
        *OOMKilled=true*|*"oom_kill "[1-9]*|*"oom "[1-9]*) echo "restore-db was OOM-killed or hit OOM" >&2; return 1 ;;
        *RestartCount=[1-9]*) echo "restore-db restarted" >&2; return 1 ;;
      esac ;;
    postgres-stop)
      scripts/stack-baseline.sh pre-action postgres "$host/postgres-pre-action.txt"
      touch "$host/stopped-postgres"
      docker compose stop postgres ;;
    postgres-start)
      docker compose up -d --wait postgres
      scripts/stack-baseline.sh accept postgres "drill $run_id stopped and started postgres on purpose" "$host/postgres-pre-action.txt"
      rm -f "$host/stopped-postgres" ;;
    *)
      echo "not an allowlisted host step: $1" >&2
      return 2 ;;
  esac
}

# serve_requests: performs every host step the driver has asked for and
# not yet been answered.
serve_requests() {
  for req in "$host"/*.request; do
    [ -e "$req" ] || continue
    base=${req%.request}
    [ ! -e "$base.done" ] || continue
    action=$(cat "$req")
    log "host step $action requested"
    run_action "$action" "$base.out"
    step_rc=$action_rc
    at=$(date -u +%Y-%m-%dT%H:%M:%S.%3NZ)
    printf 'status=%s at=%s\n' "$step_rc" "$at" > "$base.done.tmp"
    mv "$base.done.tmp" "$base.done"
    log "host step $action -> exit status $step_rc at $at"
  done
}

# cleanup: undo what this run did, whatever stopped it. Further signals are
# ignored while it runs, so a second Ctrl-C cannot cut it short.
driver_started=""
cleanup() {
  status=$?
  trap - EXIT
  trap '' INT TERM
  # postgres first: the driver's destroy drops the run's database and roles,
  # and with postgres down it would keep them (ID96).
  if [ -e "$host/stopped-postgres" ]; then
    log "cleanup: this run stopped postgres; starting it before the driver unwinds"
    run_action postgres-start "$out/host.log"
    log "cleanup: postgres-start -> exit status $action_rc"
    [ "$action_rc" = 0 ] || status=1
  fi
  if [ -n "$driver_started" ] && docker inspect "$name" > /dev/null 2>&1; then
    running=$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null || echo false)
    if [ "$running" = true ]; then
      log "cleanup: asking the driver to stop; serving its host steps while it unwinds (up to 120 s)"
      docker kill --signal TERM "$name" > /dev/null 2>&1 || true
      i=0
      while [ "$i" -lt 120 ]; do
        serve_requests
        running=$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null || echo false)
        [ "$running" = true ] || break
        sleep 1
        i=$((i + 1))
      done
      serve_requests
      [ "$running" != true ] || log "cleanup: the driver did not stop within 120 s; removing it"
    fi
    docker logs "$name" > "$out/driver.stdout" 2>&1 || true
    docker rm -f "$name" > /dev/null 2>&1 || true
    log "cleanup: removed the driver container $name"
  fi
  if [ -e "$host/created-restore-db" ]; then
    log "cleanup: removing the restore-db this run created"
    run_action restore-db-remove "$out/host.log"
    log "cleanup: restore-db-remove -> exit status $action_rc"
    [ "$action_rc" = 0 ] || status=1
  fi
  if [ -n "$driver_started" ]; then
    set +e
    docker compose run --rm dev sh -c 'go build -o /tmp/drill ./cmd/drill && exec /tmp/drill verify-clean "$0" "$1"' "$kind" "$run_id" > "$out/verify-clean.txt" 2>&1
    verify_rc=$?
    set -e
    if [ "$verify_rc" = 0 ]; then
      log "cleanup: $(grep '^verified clean' "$out/verify-clean.txt" || echo 'verified clean')"
    else
      log "cleanup: LEFTOVERS after run $run_id (exit status $verify_rc, $out/verify-clean.txt):"
      grep '^LEFTOVER' "$out/verify-clean.txt" | while IFS= read -r line; do log "  $line"; done
      echo "drill.sh: run $run_id left things behind; see $out/verify-clean.txt" >&2
      status=1
    fi
  fi
  log "run $run_id: exit status $status; outputs in $out"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

log "run $run_id: starting the driver in container $name"
# Set before the start, so an interrupt during it still cleans up.
driver_started=1
docker compose run -d --name "$name" dev sh -c 'go build -o /tmp/drill ./cmd/drill && exec /tmp/drill "$0" "$1"' "$kind" "$run_id" > "$out/driver-container.txt"
while :; do
  running=$(docker inspect -f '{{.State.Running}}' "$name")
  serve_requests
  [ "$running" = true ] || break
  sleep 1
done
rc=$(docker inspect -f '{{.State.ExitCode}}' "$name")
log "driver exit status $rc"
exit "$rc"
