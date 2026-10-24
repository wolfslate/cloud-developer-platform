#!/bin/sh
# make fresh-clone (KTD19, R15): clone the committed HEAD into a new scratch
# directory and run `make build up demo clean purge-backups` there under its
# own compose project, with the main project stopped. Records what proves
# the conditions: the clone's commit and clean tree, its filesystem, the
# exec bits it got, which projects had containers while it ran, and the
# demo log and clean inventory. Removes only what it created.
set -eu
main=${COMPOSE_PROJECT_NAME:-ch-cloud-developer-platform}
fresh=ch-cdp-fresh
here=$(pwd -P)
out=$here/runs/fresh-clone-$(date -u +%Y%m%dT%H%M%SZ)-$$
mkdir -p "$out"
log=$out/fresh-clone.log
note() { echo "fresh-clone: $*" | tee -a "$log"; }

UID=$(id -u) GID=$(id -g)
export UID GID
COMPOSE_PROJECT_NAME=$main docker compose --profile '*' stop > "$out/main-stop.txt" 2>&1
running=$(docker ps --filter "label=jobs.repo=cloud-developer-platform" --format '{{.Names}}')
if [ -n "$running" ]; then
  note "refusing: containers of this repo are still running: $(echo $running)"
  exit 1
fi
note "main project $main stopped (volumes kept); no container of this repo running"

dir=$(mktemp -d "${TMPDIR:-/tmp}/ch-cdp-fresh.XXXXXX")
cleanup() {
  case $dir in
    "${TMPDIR:-/tmp}"/ch-cdp-fresh.*) rm -rf "$dir" ;;
  esac
}
trap cleanup EXIT
git clone --no-local --quiet "$here" "$dir/repo"
cd "$dir/repo"
note "clone HEAD $(git rev-parse HEAD); source HEAD $(git -C "$here" rev-parse HEAD)"
note "clone git status --porcelain lines: $(git status --porcelain | wc -l)"
note "clone filesystem: $(stat -f -c %T .)"
git ls-files -s bin scripts deploy/compose/postgres-init >> "$log"
for f in bin/platform scripts/*.sh; do [ -x "$f" ] || { note "not executable in the clone: $f"; exit 1; }; done
note "every script in bin/ and scripts/ is executable in the clone"

export COMPOSE_PROJECT_NAME=$fresh
status=0
for target in build up demo; do
  rc=0
  make "$target" > "$out/make-$target.txt" 2>&1 || rc=$?
  note "make $target -> exit status $rc"
  [ "$rc" = 0 ] || { status=$rc; break; }
done
docker ps --filter "label=jobs.repo=cloud-developer-platform" --format '{{.Names}} {{.Label "com.docker.compose.project"}}' > "$out/containers-during.txt"
note "projects with running containers after the demo: $(cut -d' ' -f2 "$out/containers-during.txt" | sort -u | paste -sd' ' -)"
cp runs/demo-*/demo.log "$out/demo.log" 2>/dev/null || note "no demo log"
rc=0
make clean > "$out/make-clean.txt" 2>&1 || rc=$?
note "make clean -> exit status $rc"
[ "$rc" = 0 ] || status=$rc
cp runs/clean-*/inventory.txt "$out/clean-inventory.txt" 2>/dev/null || note "no clean inventory"
rc=0
make purge-backups > "$out/make-purge-backups.txt" 2>&1 || rc=$?
note "make purge-backups -> exit status $rc"
[ "$rc" = 0 ] || status=$rc
images=$(docker images --format '{{.Repository}}:{{.Tag}}' | grep "^$fresh-" || true)
[ -z "$images" ] || docker rmi $images > "$out/rmi.txt" 2>&1
note "left of $fresh: containers=$(docker ps -aq --filter label=com.docker.compose.project=$fresh | wc -l) volumes=$(docker volume ls -q --filter label=com.docker.compose.project=$fresh | wc -l) networks=$(docker network ls -q --filter label=com.docker.compose.project=$fresh | wc -l) images=$(docker images --format '{{.Repository}}' | grep -c "^$fresh-" || true) backups=$(docker volume ls -q | grep -cx "$fresh-backups" || true)"
note "fresh-clone exit status $status"
exit "$status"
