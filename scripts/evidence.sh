#!/bin/sh
# Usage: scripts/evidence.sh <output dir> <step>...
# Runs milestone checks one after another (one runner at a time) and keeps
# each step's output in <dir>/NN-<step>.txt with its exit status captured on
# the same line, in <dir>/steps.txt. Artifacts a step writes under runs/
# (demo log, clean inventory, interrupted-destroy outputs, fresh-clone
# outputs) are copied next to it. Steps: context build up test
# test-integration lint toolchain validate-live build-check demo
# failure-deploys interrupted-destroy check-compose clean fresh-clone negctl.
# No set -e: every step runs and its own exit status is recorded; nothing
# here is a function called inside a condition.
set -u
out=${1:?usage: $0 <output dir> <step>...}
shift
mkdir -p "$out"
n=0
latest() { ls -d runs/"$1"-*/ 2>/dev/null | tail -n 1; }
for step in "$@"; do
  n=$((n + 1))
  file=$(printf '%s/%02d-%s.txt' "$out" "$n" "$step")
  rc=0
  case $step in
    context)
      ( set -e
        echo "commit: $(git rev-parse HEAD)"
        echo "git status --porcelain lines: $(git status --porcelain | wc -l)"
        echo "date: $(date -u +%FT%TZ)"
        echo "host: $(uname -srm), $(nproc) CPUs, $(free -g | awk '/Mem:/{print $2}') GiB RAM; docker $(docker version --format '{{.Server.Version}}'); $(docker compose version)"
        echo "host id -u $(id -u); workspace fs $(stat -f -c %T .); core.fileMode=$(git config core.fileMode)"
        echo "jobs.team=ch containers running: $(docker ps -q --filter label=jobs.team=ch | wc -l)"
        git ls-tree HEAD bin/ scripts/ ) > "$file" 2>&1; rc=$? ;;
    validate-live) docker compose run --rm dev scripts/validate-live.sh > "$file" 2>&1 || rc=$? ;;
    negctl)
      make down > "${file%.txt}.down.txt" 2>&1; rc=$?
      if [ "$rc" = 0 ]; then scripts/check-compose-negctl.sh "${file%.txt}" > "$file" 2>&1; rc=$?; fi ;;
    fresh-clone|clean|demo|failure-deploys|interrupted-destroy|check-compose|build|up|test|test-integration|lint|toolchain|build-check)
      make "$step" > "$file" 2>&1 || rc=$? ;;
    *) echo "evidence: unknown step $step" > "$file"; rc=2 ;;
  esac
  echo "evidence: $step -> exit status $rc" | tee -a "$out/steps.txt"
  case $step in
    demo) d=$(latest demo); [ -n "$d" ] && mkdir -p "${file%.txt}" && cp "$d"* "${file%.txt}/" ;;
    clean) d=$(latest clean); [ -n "$d" ] && mkdir -p "${file%.txt}" && cp "$d"*.txt "$d"*.json* "${file%.txt}/" 2>/dev/null ;;
    interrupted-destroy) d=$(latest interrupted-destroy); [ -n "$d" ] && mkdir -p "${file%.txt}" && cp "$d"* "${file%.txt}/" ;;
    fresh-clone) d=$(latest fresh-clone); [ -n "$d" ] && mkdir -p "${file%.txt}" && cp "$d"* "${file%.txt}/" ;;
  esac
done
echo "evidence: git status --porcelain lines at the end: $(git status --porcelain | wc -l)" | tee -a "$out/steps.txt"
