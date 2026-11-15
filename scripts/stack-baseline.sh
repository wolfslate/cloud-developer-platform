#!/bin/sh
# Container identity baseline (adopted from DC's KTD45). A container that is
# restarted or recreated gets a new cgroup, so its memory.events start again
# from zero; recording each container's Id and StartedAt when make up starts
# it makes such a change visible (check-compose: container_replaced).
#   up                      refuse if a recorded container stopped abnormally
#                           (OOM-killed, or an exit status other than 0 or
#                           143); otherwise `docker compose up -d --wait` and
#                           record the containers this start created or
#                           started. One that changed before it, outside make
#                           up, keeps its old entry and fails check-compose.
#   pre-action SERVICE OUT  before a deliberate restart: SERVICE must match its
#                           entry and its memory.events max, oom and oom_kill
#                           must be 0; writes both to OUT
#   accept SERVICE REASON OUT
#                           after it: the same container (Id unchanged) with a
#                           new StartedAt; records it and logs the reason
# The baseline is runs/.stack-baseline-<project>; accepted restarts are
# logged in runs/stack-baseline-accepted.log.
set -eu
project=${COMPOSE_PROJECT_NAME:-ch-cloud-developer-platform}
mkdir -p runs
baseline=runs/.stack-baseline-$project
accepted=runs/stack-baseline-accepted.log
touch "$baseline"
fail() { echo "stack-baseline: $*" >&2; exit 1; }

# snapshot [-a]: "service id started_at" for each running service container
# of the project (one-off dev containers excluded); with -a, also those that
# were created and never started (a failed up leaves such containers).
# Exited one-shots (secrets-init) are never recorded: every up runs them
# again.
snapshot() {
  created=
  [ "${1:-}" != -a ] || created="-a --filter status=created --filter status=running"
  # shellcheck disable=SC2086
  ids=$(docker ps $created -q --no-trunc --filter "label=com.docker.compose.project=$project" \
    --filter "label=com.docker.compose.oneoff=False")
  [ -n "$ids" ] || return 0
  # shellcheck disable=SC2086
  docker inspect -f '{{index .Config.Labels "com.docker.compose.service"}} {{.Id}} {{.State.StartedAt}}' $ids | sort
}
entry() { awk -v s="$1" '$1 == s' "$2"; }
# current SERVICE: its snapshot line. No pipeline from snapshot, so a failing
# docker command fails the caller instead of reading as "not running".
current() {
  snap=$(snapshot)
  printf '%s\n' "$snap" | awk -v s="$1" '$1 == s'
}

case "${1:-}" in
  up)
    while read -r service id _; do
      [ -n "$service" ] || continue
      state=$(docker inspect -f '{{.State.Running}} {{.State.OOMKilled}} {{.State.ExitCode}}' "$id" 2>/dev/null) || continue
      set -- $state
      if [ "$1" = false ] && { [ "$2" = true ] || { [ "$3" != 0 ] && [ "$3" != 143 ]; }; }; then
        fail "$service ($id) stopped abnormally (OOMKilled=$2, exit $3); inspect it before starting the stack again"
      fi
    done < "$baseline"
    before=$(mktemp) after=$(mktemp) updated=$(mktemp)
    trap 'rm -f "$before" "$after" "$updated"' EXIT
    snap=$(snapshot -a); printf '%s\n' "$snap" | sed '/^$/d' > "$before"
    # A failed up still created or started containers: record them, then
    # fail. Otherwise the next up would see them unchanged and keep entries
    # of containers that no longer exist.
    set +e
    docker compose up -d --wait
    up_rc=$?
    set -e
    snap=$(snapshot -a); printf '%s\n' "$snap" | sed '/^$/d' > "$after"
    while read -r service id started; do
      old=$(entry "$service" "$baseline")
      pre=$(entry "$service" "$before")
      if [ -z "$old" ] || [ "$pre" != "$service $id $started" ]; then
        echo "$service $id $started" >> "$updated"
      else
        echo "$old" >> "$updated"
      fi
    done < "$after"
    awk 'NR == FNR { seen[$1] = 1; next } !($1 in seen)' "$updated" "$baseline" >> "$updated"
    sort "$updated" > "$baseline.new"
    mv "$baseline.new" "$baseline"
    echo "stack baseline ($baseline):"
    cat "$baseline"
    [ "$up_rc" = 0 ] || fail "docker compose up exited $up_rc" ;;
  pre-action)
    service=${2:?usage: pre-action SERVICE OUT}
    out=${3:?usage: pre-action SERVICE OUT}
    now=$(current "$service")
    [ -n "$now" ] || fail "$service is not running"
    [ "$now" = "$(entry "$service" "$baseline")" ] || fail "$service is '$now', not its baseline '$(entry "$service" "$baseline")'"
    id=$(echo "$now" | cut -d' ' -f2)
    raw=$(docker exec "$id" cat /sys/fs/cgroup/memory.events)
    events=$(printf '%s\n' "$raw" | awk '$1 == "max" || $1 == "oom" || $1 == "oom_kill" { printf "%s%s=%s", (n++ ? " " : ""), $1, $2 } END { print "" }')
    [ "$events" = "max=0 oom=0 oom_kill=0" ] || fail "$service memory.events before the deliberate action: $events"
    printf '%s\n%s\n' "$now" "$events" > "$out"
    echo "pre-action $service: $now; $events" ;;
  accept)
    service=${2:?usage: accept SERVICE REASON OUT}
    reason=${3:?usage: accept SERVICE REASON OUT}
    pre=${4:?usage: accept SERVICE REASON OUT}
    read -r _ pre_id pre_started < "$pre"
    [ "$(entry "$service" "$baseline")" = "$service $pre_id $pre_started" ] || fail "the baseline for $service changed since pre-action"
    now=$(current "$service")
    [ -n "$now" ] || fail "$service is not running"
    set -- $now
    [ "$2" = "$pre_id" ] || fail "$service was recreated ($pre_id -> $2), not restarted"
    [ "$3" != "$pre_started" ] || fail "$service did not restart"
    { awk -v s="$service" '$1 != s' "$baseline"; echo "$now"; } | sort > "$baseline.new"
    mv "$baseline.new" "$baseline"
    echo "$(date -u +%FT%TZ) $project accepted $now (pre: $(tail -n 1 "$pre")): $reason" | tee -a "$accepted" ;;
  *)
    echo "usage: stack-baseline.sh up | pre-action SERVICE OUT | accept SERVICE REASON OUT" >&2
    exit 2 ;;
esac
