#!/bin/sh
# Usage: scripts/fresh-clone-abort-check.sh   (ID95)
# Live check of fresh-clone's unique project and its teardown: starts a
# fresh clone (targets "build up"), and once its project has containers,
# (1) a second fresh clone must refuse, (2) SIGTERM to the first must leave
# nothing of its project (containers, volumes, network, images, backups
# volume) behind. Then, with nothing running, (3) a ch-cdp-fresh* volume this
# check creates must make a third run refuse at the preflight, and that run
# must leave the volume in place. Output in
# runs/fresh-clone-abort-check-<time>/.
set -eu
out=runs/fresh-clone-abort-check-$(date -u +%Y%m%dt%H%M%Sz)-$$
mkdir -p "$out"
log() { echo "fresh-clone-abort-check: $*" | tee -a "$out/check.log"; }

FRESH_TARGETS="build up" scripts/fresh-clone.sh > "$out/first.txt" 2>&1 &
first=$!
project=""
i=0
while [ "$i" -lt 600 ]; do
  project=$(sed -n 's/^fresh-clone: project \(ch-cdp-fresh-[^ ]*\) (unique to this run)$/\1/p' "$out/first.txt" | head -n 1)
  if [ -n "$project" ]; then
    c=$(docker ps -q --filter "label=com.docker.compose.project=$project")
    [ -z "$c" ] || break
  fi
  sleep 1
  i=$((i + 1))
done
[ -n "$project" ] && [ -n "$c" ] || { log "the first fresh clone never started containers"; kill "$first" 2>/dev/null || true; exit 1; }
log "first run uses project $project and has containers"

set +e
FRESH_TARGETS="build" scripts/fresh-clone.sh > "$out/second.txt" 2>&1
second_rc=$?
set -e
# Either refusal protects the first run: its containers are running, and
# its resources carry a ch-cdp-fresh* name.
refused=$(grep -cE 'refusing: (other fresh-clone resources exist|containers of this repo are still running: .*'"$project"')' "$out/second.txt" || true)
log "second run exited $second_rc; refusal lines: $refused"

kill -TERM "$first"
set +e
wait "$first"
first_rc=$?
set -e
log "first run exited $first_rc after SIGTERM"
c=$(docker ps -aq --filter "label=com.docker.compose.project=$project")
v=$(docker volume ls -q --filter "label=com.docker.compose.project=$project")
n=$(docker network ls -q --filter "label=com.docker.compose.project=$project")
names=$(docker images --format '{{.Repository}}')
imgs=$(printf '%s\n' "$names" | grep -c "^$project-" || true)
vols=$(docker volume ls -q)
backups=$(printf '%s\n' "$vols" | grep -cx "$project-backups" || true)
left="containers=$(printf '%s' "$c" | grep -c . || true) volumes=$(printf '%s' "$v" | grep -c . || true) networks=$(printf '%s' "$n" | grep -c . || true) images=$imgs backups=$backups"
log "left of $project: $left"

# (3) The preflight alone: no container runs, one leftover volume exists.
control=ch-cdp-fresh-control-$(date -u +%Y%m%dt%H%M%Sz)-$$
docker volume create --label jobs.team=ch --label jobs.repo=cloud-developer-platform \
  --label jobs.control=fresh-clone-abort-check "$control" > /dev/null
trap 'docker volume rm "$control" > /dev/null 2>&1 || true' EXIT
log "created volume $control"
set +e
FRESH_TARGETS="build" scripts/fresh-clone.sh > "$out/third.txt" 2>&1
third_rc=$?
set -e
preflight=$(grep -c "^fresh-clone: refusing: other fresh-clone resources exist: .*$control" "$out/third.txt" || true)
vols=$(docker volume ls -q)
kept=$(printf '%s\n' "$vols" | grep -cx "$control" || true)
log "third run exited $third_rc; preflight refusal lines: $preflight; $control still exists: $kept"
docker volume rm "$control" > /dev/null
trap - EXIT
log "removed volume $control"

if [ "$second_rc" != 0 ] && [ "$refused" -ge 1 ] && [ "$first_rc" != 0 ] && [ "$left" = "containers=0 volumes=0 networks=0 images=0 backups=0" ] \
  && [ "$third_rc" != 0 ] && [ "$preflight" = 1 ] && [ "$kept" = 1 ]; then
  log "passed: a second run refused while $project existed; SIGTERM left nothing of it; a leftover ch-cdp-fresh* volume made a third run refuse and was kept"
  exit 0
fi
log "FAILED"
exit 1
