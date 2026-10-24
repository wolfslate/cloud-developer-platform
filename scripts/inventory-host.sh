#!/bin/sh
# Usage: scripts/inventory-host.sh <compose project> <output file>
# Lists, one JSON object per line, every container, volume and network of the
# compose project and the project's external backups volume. The node cannot
# see Docker (no socket), so this host-side listing completes its inventory
# (KTD15).
set -eu
project=${1:?usage: $0 <project> <output>}
out=${2:?usage: $0 <project> <output>}
{
  docker ps -a --filter "label=com.docker.compose.project=$project" --format '{{.Names}}' | sed 's/.*/{"kind":"container","name":"&"}/'
  docker volume ls -q --filter "label=com.docker.compose.project=$project" | sed 's/.*/{"kind":"volume","name":"&"}/'
  docker volume ls -q --filter "label=jobs.repo=cloud-developer-platform" --filter "label=jobs.retained=backups" \
    | grep -x "$project-backups" | sed 's/.*/{"kind":"volume","name":"&"}/' || true
  docker network ls -q --filter "label=com.docker.compose.project=$project" --format '{{.Name}}' | sed 's/.*/{"kind":"network","name":"&"}/'
} | sort > "$out"
