#!/bin/sh
# Usage: scripts/inventory-host.sh <compose project> <output file>
# Lists, one JSON object per line, every container, volume and network of the
# compose project and the project's external backups volume. The node cannot
# see Docker (no socket), so this host-side listing completes its inventory
# (KTD15). Each docker command's own exit status is checked: a failed listing
# is an error, never an empty one.
set -eu
project=${1:?usage: $0 <project> <output>}
out=${2:?usage: $0 <project> <output>}
tmp=$(mktemp)
trap 'rm -f "$tmp" "$tmp.list"' EXIT
# list KIND CMD...: runs CMD (one name per line) and appends a JSON object
# per name; fails if CMD fails.
list() {
  kind=$1; shift
  "$@" > "$tmp.list" || { echo "inventory-host: listing ${kind}s failed: $*" >&2; exit 1; }
  sed "s/.*/{\"kind\":\"$kind\",\"name\":\"&\"}/" "$tmp.list" >> "$tmp"
}
list container docker ps -a --filter "label=com.docker.compose.project=$project" --format '{{.Names}}'
list volume docker volume ls -q --filter "label=com.docker.compose.project=$project"
docker volume ls -q --filter "label=jobs.repo=cloud-developer-platform" --filter "label=jobs.retained=backups" > "$tmp.list" \
  || { echo "inventory-host: listing the backups volume failed" >&2; exit 1; }
while IFS= read -r v; do
  [ "$v" != "$project-backups" ] || echo "{\"kind\":\"volume\",\"name\":\"$v\"}" >> "$tmp"
done < "$tmp.list"
list network docker network ls -q --filter "label=com.docker.compose.project=$project" --format '{{.Name}}'
sort "$tmp" > "$out"
