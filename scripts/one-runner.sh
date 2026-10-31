#!/bin/sh
# Usage: scripts/one-runner.sh CMD...
# Runs CMD as the only demo, drill or clean of this repo on the host (KTD5,
# R28). It holds a host-wide lock (flock) for the whole of CMD, so two runs
# cannot both pass the check below and start together, and it refuses while a
# one-off dev container of the project runs (a driver that did not take the
# lock). The node's lease is the second guard. CMD may call one-runner.sh
# again (fresh-clone runs make demo in the clone): the inner call runs under
# the lock it already holds.
set -eu
[ $# -gt 0 ] || { echo "usage: $0 CMD..." >&2; exit 2; }
project=${COMPOSE_PROJECT_NAME:-ch-cloud-developer-platform}
if [ "${ONE_RUNNER_HELD:-}" != 1 ]; then
  lock=${XDG_RUNTIME_DIR:-/tmp}/ch-cloud-developer-platform.one-runner.lock
  rc=0
  ONE_RUNNER_HELD=1 flock --nonblock --conflict-exit-code 75 "$lock" "$0" "$@" || rc=$?
  [ "$rc" != 75 ] || echo "one-runner: another run holds $lock; wait for it to finish" >&2
  exit "$rc"
fi
running=$(docker ps -q --filter "label=com.docker.compose.project=$project" \
  --filter "label=com.docker.compose.service=dev" --filter "label=com.docker.compose.oneoff=True")
if [ -n "$running" ]; then
  echo "one-runner: another run of $project is in progress (dev containers: $(echo $running)); wait for it to finish" >&2
  exit 1
fi
exec "$@"
