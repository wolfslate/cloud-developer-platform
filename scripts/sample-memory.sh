#!/bin/sh
# Usage: scripts/sample-memory.sh <service> <samples> <interval seconds>
# Prints the service container's memory.events max and memory.stat anon and
# file every interval: the measurement behind a check-compose memory waiver.
set -eu
service=${1:?usage: $0 <service> <samples> <interval>}
samples=${2:?} interval=${3:?}
project=${COMPOSE_PROJECT_NAME:-ch-cloud-developer-platform}
c=$(docker ps -q --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=$service" --filter "label=com.docker.compose.oneoff=False")
[ -n "$c" ] || { echo "sample-memory: no running $service container" >&2; exit 1; }
echo "sample-memory: $service image $(docker inspect --format '{{.Config.Image}}' "$c") cap $(docker inspect --format '{{.HostConfig.Memory}}' "$c") started $(docker inspect --format '{{.State.StartedAt}}' "$c")"
i=0
while [ "$i" -lt "$samples" ]; do
  sleep "$interval"
  docker exec "$c" sh -c 'echo "$(date -u +%T) max=$(awk "\$1==\"max\"{print \$2}" /sys/fs/cgroup/memory.events) anon=$(awk "\$1==\"anon\"{print \$2}" /sys/fs/cgroup/memory.stat) file=$(awk "\$1==\"file\"{print \$2}" /sys/fs/cgroup/memory.stat)"'
  i=$((i + 1))
done
