#!/bin/sh
# make clean (KTD15): destroy every service through the node, save the node's
# inventory, list the project's Docker objects, `docker compose down -v`,
# list again, and merge the three offline in a container with no network and
# only the repo mounted. Prints the inventory: every object owned-removed,
# retained (the backups volume, with its removal command) or
# failed-to-delete. Exits non-zero if anything failed.
set -eu
project=${COMPOSE_PROJECT_NAME:-ch-cloud-developer-platform}
UID=$(id -u) GID=$(id -g)
export UID GID
scripts/one-runner.sh
out=runs/clean-$(date -u +%Y%m%dT%H%M%SZ)-$$
mkdir -p "$out"

docker volume inspect "$project-backups" >/dev/null 2>&1 || docker volume create --label jobs.team=ch \
  --label jobs.repo=cloud-developer-platform --label jobs.retained=backups "$project-backups" >/dev/null
docker compose up -d --wait > "$out/up.txt" 2>&1
status=0
docker compose run --rm dev platform destroy --all > "$out/destroy.txt" 2>&1 || status=$?
echo "clean: platform destroy --all exit status $status"
docker compose run --rm dev platform inventory --save "$out/node.json" > "$out/save.txt" 2>&1
# The merge runs after the volumes (and their Go caches) are gone, so build
# the CLI now.
docker compose run --rm dev go build -o "$out/platform" ./cmd/platform > "$out/build.txt" 2>&1
scripts/inventory-host.sh "$project" "$out/host-before.jsonl"
docker compose --profile '*' down -v --remove-orphans > "$out/down.txt" 2>&1
scripts/inventory-host.sh "$project" "$out/host-after.jsonl"
merge=0
docker run --rm --network none --user "$UID:$GID" --cpus 0.5 --memory 256m --memory-swap 256m \
  --label jobs.team=ch --label jobs.repo=cloud-developer-platform -v "$(pwd -P)":/workspace -w /workspace \
  --entrypoint "/workspace/$out/platform" "$project-dev:local" inventory --merge --node "$out/node.json" \
  --before "$out/host-before.jsonl" --after "$out/host-after.jsonl" --backups "$project-backups" \
  > "$out/inventory.txt" 2>&1 || merge=$?
cat "$out/inventory.txt"
echo "clean: inventory merge exit status $merge; files in $out"
rm -f "$out/platform"
[ "$status" = 0 ] && [ "$merge" = 0 ]
