#!/bin/sh
# make fresh-clone (KTD19, R15): clone the committed HEAD into a new scratch
# directory and run `make build up demo` (or the targets in FRESH_TARGETS),
# then `make clean purge-backups`, there under its
# own compose project, with the main project stopped. Records what proves
# the conditions: the clone's commit and clean tree, its filesystem, the
# exec bits it got, which projects had containers while it ran, and the
# demo log and clean inventory. It refuses unless the ch-cdp-fresh project
# has nothing left from an earlier run, and the clone must be on a
# filesystem that keeps exec bits (not fuseblk) with every script 100755 in
# the index. Runs under one-runner.sh (make fresh-clone). Removes only what
# it created.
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
# count CMD...: the number of lines CMD prints; a failing CMD stops the
# script (an assignment, not a pipeline, so its status is not lost).
count() { lines=$("$@"); printf '%s' "$lines" | grep -c . || true; }
containers=$(count docker ps -aq --filter label=com.docker.compose.project=$fresh)
volumes=$(count docker volume ls -q --filter label=com.docker.compose.project=$fresh)
networks=$(count docker network ls -q --filter label=com.docker.compose.project=$fresh)
names=$(docker images --format '{{.Repository}}')
images=$(printf '%s\n' "$names" | grep -c "^$fresh-" || true)
names=$(docker volume ls -q)
backups=$(printf '%s\n' "$names" | grep -cx "$fresh-backups" || true)
leftover="containers=$containers volumes=$volumes networks=$networks images=$images backups=$backups"
if [ "$leftover" != "containers=0 volumes=0 networks=0 images=0 backups=0" ]; then
  note "refusing: project $fresh is not empty ($leftover); remove what an earlier run left first"
  exit 1
fi
note "project $fresh is empty: $leftover"

dir=$(mktemp -d "${TMPDIR:-/tmp}/ch-cdp-fresh.XXXXXX")
cleanup() {
  case $dir in
    "${TMPDIR:-/tmp}"/ch-cdp-fresh.*) rm -rf "$dir" ;;
  esac
}
trap cleanup EXIT
git clone --no-local --quiet "$here" "$dir/repo"
cd "$dir/repo"
clone_head=$(git rev-parse HEAD)
source_head=$(git -C "$here" rev-parse HEAD)
porcelain=$(git status --porcelain)
dirty=0
[ -z "$porcelain" ] || dirty=$(printf '%s\n' "$porcelain" | grep -c .)
note "clone HEAD $clone_head; source HEAD $source_head"
note "clone git status --porcelain lines: $dirty"
fstype=$(stat -f -c %T .)
note "clone filesystem: $fstype"
[ "$fstype" != fuseblk ] || { note "refusing: the clone is on fuseblk, which shows every file executable"; exit 1; }
git ls-files -s bin scripts deploy/compose/postgres-init >> "$log"
for f in bin/platform scripts/*.sh; do
  [ "$f" = scripts/lib.sh ] && want=100644 || want=100755
  mode=$(git ls-files -s -- "$f" | cut -d' ' -f1)
  [ "$mode" = "$want" ] || { note "$f is $mode in the index, want $want"; exit 1; }
  [ "$want" = 100644 ] || [ -x "$f" ] || { note "not executable in the clone: $f"; exit 1; }
done
note "bin/platform and every script in scripts/ is 100755 in the index and executable in the clone (scripts/lib.sh, sourced, is 100644)"

export COMPOSE_PROJECT_NAME=$fresh
status=0
# FRESH_TARGETS: the make targets to run in the clone, in order (default
# "build up demo"; the release evidence runs ci and every drill, ID93).
targets=${FRESH_TARGETS:-build up demo}
note "targets: $targets"
for target in $targets; do
  rc=0
  make "$target" > "$out/make-$target.txt" 2>&1 || rc=$?
  note "make $target -> exit status $rc"
  [ "$rc" = 0 ] || { status=$rc; break; }
done
docker ps --filter "label=jobs.repo=cloud-developer-platform" --format '{{.Names}} {{.Label "com.docker.compose.project"}}' > "$out/containers-during.txt"
note "projects with running containers after the demo: $(cut -d' ' -f2 "$out/containers-during.txt" | sort -u | paste -sd' ' -)"
cp runs/demo-*/demo.log "$out/demo.log" 2>/dev/null || note "no demo log"
# Every run directory the targets wrote in the clone (drills, ci, demo).
mkdir -p "$out/clone-runs"
for d in runs/*/; do
  [ -d "$d" ] && cp -r "${d%/}" "$out/clone-runs/"
done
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
