#!/bin/sh
# make fresh-clone (KTD19, R15): clone the committed HEAD into a new scratch
# directory and run `make build up demo` (or the targets in FRESH_TARGETS),
# then `make clean purge-backups`, there under a compose project of its own,
# with the main project taken down (volumes kept; ID97). Records what proves the conditions: the
# clone's commit and clean tree, its filesystem, the exec bits it got, which
# projects had containers while it ran, and the demo log and clean
# inventory. Runs under one-runner.sh (make fresh-clone).
#
# The project name is unique per run, ch-cdp-fresh-<time>-<pid> (ID95). The
# script refuses while anything of any ch-cdp-fresh* project exists (another
# run, or a leftover), and an EXIT/INT/TERM trap, set as soon as the name
# exists, tears down only that exact project: its containers, volumes and
# network, its images and its backups volume, and the clone directory. The
# clone must be on a filesystem that keeps exec bits (not fuseblk), with
# every script 100755 in the index.
set -eu
main=${COMPOSE_PROJECT_NAME:-ch-cloud-developer-platform}
here=$(pwd -P)
stamp=$(date -u +%Y%m%dt%H%M%Sz)
fresh=ch-cdp-fresh-$stamp-$$
out=$here/runs/fresh-clone-$stamp-$$
mkdir -p "$out"
log=$out/fresh-clone.log
note() { echo "fresh-clone: $*" | tee -a "$log"; }
echo "$fresh" > "$out/project.txt"
UID=$(id -u) GID=$(id -g)
export UID GID

# resources PROJECT: counts of what exists of a project, by its exact name.
resources() {
  c=$(docker ps -aq --filter "label=com.docker.compose.project=$1")
  v=$(docker volume ls -q --filter "label=com.docker.compose.project=$1")
  n=$(docker network ls -q --filter "label=com.docker.compose.project=$1")
  i=$(docker images --format '{{.Repository}}')
  b=$(docker volume ls -q)
  printf 'containers=%s volumes=%s networks=%s images=%s backups=%s\n' \
    "$(lines "$c")" "$(lines "$v")" "$(lines "$n")" \
    "$(printf '%s\n' "$i" | grep -c "^$1-" || true)" "$(printf '%s\n' "$b" | grep -cx "$1-backups" || true)"
}
lines() { [ -z "$1" ] && echo 0 || printf '%s\n' "$1" | grep -c .; }

dir=""
# teardown: remove whatever of this run's own project is left, and the
# clone; the name is this run's, so nothing else can match it.
teardown() {
  status=$?
  trap - EXIT
  trap '' INT TERM
  left=$(resources "$fresh")
  if [ "$left" != "containers=0 volumes=0 networks=0 images=0 backups=0" ]; then
    note "teardown: $fresh still has $left; removing it"
    docker compose -p "$fresh" --profile '*' down -v --remove-orphans > "$out/teardown.txt" 2>&1 || true
    imgs=$(docker images --format '{{.Repository}}:{{.Tag}}' | grep "^$fresh-" || true)
    [ -z "$imgs" ] || docker rmi $imgs >> "$out/teardown.txt" 2>&1 || true
    if docker volume inspect "$fresh-backups" > /dev/null 2>&1; then
      docker volume rm "$fresh-backups" >> "$out/teardown.txt" 2>&1 || true
    fi
    left=$(resources "$fresh")
    note "teardown: left of $fresh: $left"
    [ "$left" = "containers=0 volumes=0 networks=0 images=0 backups=0" ] || status=1
  fi
  case $dir in
    "${TMPDIR:-/tmp}"/ch-cdp-fresh.*) rm -rf "$dir" ;;
  esac
  note "fresh-clone exit status $status"
  exit "$status"
}
trap teardown EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
note "project $fresh (unique to this run)"

# down, not stop (ID97): the registry exits 2 on SIGTERM, and a stopped
# container with that status makes the main stack's next make up refuse
# (stack-baseline). down removes the containers and keeps every volume.
COMPOSE_PROJECT_NAME=$main docker compose --profile '*' down > "$out/main-stop.txt" 2>&1
running=$(docker ps --filter "label=jobs.repo=cloud-developer-platform" --format '{{.Names}}')
if [ -n "$running" ]; then
  note "refusing: containers of this repo are still running: $(echo $running)"
  exit 1
fi
note "main project $main taken down (containers removed, volumes kept); no container of this repo running"
# Another fresh-clone run, or one that left things behind: refuse.
projects=$(docker ps -a --format '{{.Label "com.docker.compose.project"}}')
vols=$(docker volume ls -q)
imgs=$(docker images --format '{{.Repository}}')
others=$(printf '%s\n%s\n%s\n' "$projects" "$vols" "$imgs" | grep '^ch-cdp-fresh' | sort -u || true)
if [ -n "$others" ]; then
  note "refusing: other fresh-clone resources exist: $(echo $others)"
  exit 1
fi
note "no other ch-cdp-fresh* containers, volumes or images exist"

dir=$(mktemp -d "${TMPDIR:-/tmp}/ch-cdp-fresh.XXXXXX")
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
during=$(cut -d' ' -f2 "$out/containers-during.txt" | sort -u | paste -sd' ' -)
note "projects with running containers after the targets: $during"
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
imgs=$(docker images --format '{{.Repository}}:{{.Tag}}' | grep "^$fresh-" || true)
[ -z "$imgs" ] || docker rmi $imgs > "$out/rmi.txt" 2>&1
left=$(resources "$fresh")
note "left of $fresh: $left"
exit "$status"
