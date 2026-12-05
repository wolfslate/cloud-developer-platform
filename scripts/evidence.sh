#!/bin/sh
# Usage: scripts/evidence.sh <output dir> <step>...
# Runs milestone checks one after another (one runner at a time) and keeps
# each step's output in <dir>/NN-<step>.txt with its exit status captured on
# the same line, in <dir>/steps.txt. Artifacts a step writes under runs/
# (demo log, clean inventory, interrupted-destroy outputs, fresh-clone
# outputs) are copied next to it. Steps: context build up test
# test-integration lint toolchain validate-live build-check demo
# failure-deploys interrupted-destroy check-compose clean fresh-clone
# fresh-clone-abort-check negctl
# rules-test incident-drill restore-drill fault-drill sample-memory-grafana.
# No set -e: every step runs and its own exit status is recorded; nothing
# here is a function called inside a condition.
set -u
out=${1:?usage: $0 <output dir> <step>...}
shift
mkdir -p "$out"
n=0
# latest KIND: the newest runs/KIND-*/ created by the current step, or none.
latest() {
  for d in $(ls -d runs/"$1"-*/ 2>/dev/null); do
    case "
$before
" in *"
$d
"*) ;; *) newest=$d ;; esac
  done
  echo "${newest:-}"
  newest=
}
# context: what the run is about. Runs in a subshell with set -e, outside any
# condition; every command substitution is assigned to a variable before it
# is used, so a failing git or docker fails the step (an argument
# substitution is never checked).
context() {
  head=$(git rev-parse HEAD)
  porcelain=$(git status --porcelain)
  date=$(date -u +%FT%TZ)
  kernel=$(uname -srm)
  cpus=$(nproc)
  mem=$(free -g)
  mem=$(printf '%s\n' "$mem" | awk '/Mem:/{print $2}')
  server=$(docker version --format '{{.Server.Version}}')
  compose=$(docker compose version)
  uid=$(id -u)
  fs=$(stat -f -c %T .)
  filemode=$(git config core.fileMode)
  ids=$(docker ps -q --filter label=jobs.team=ch)
  tree=$(git ls-tree HEAD bin/ scripts/)
  dirty=$(lines "$porcelain")
  running=$(lines "$ids")
  echo "commit: $head"
  echo "git status --porcelain lines: $dirty"
  echo "date: $date"
  echo "host: $kernel, $cpus CPUs, $mem GiB RAM; docker $server; $compose"
  echo "host id -u $uid; workspace fs $fs; core.fileMode=$filemode"
  echo "jobs.team=ch containers running: $running"
  printf '%s\n' "$tree"
}
# lines TEXT: the number of non-empty lines (pure shell, cannot fail).
lines() { [ -z "$1" ] && echo 0 || printf '%s\n' "$1" | grep -c .; }
for step in "$@"; do
  n=$((n + 1))
  file=$(printf '%s/%02d-%s.txt' "$out" "$n" "$step")
  rc=0
  # The run directories that exist before the step: a step's artifacts are
  # only the ones it created (an old run of the same kind is never copied).
  before=$(ls -d runs/*/ 2>/dev/null || true)
  case $step in
    context)
      ( set -e; context ) > "$file" 2>&1
      rc=$? ;;
    validate-live) docker compose run --rm dev scripts/validate-live.sh > "$file" 2>&1 || rc=$? ;;
    negctl)
      make down > "${file%.txt}.down.txt" 2>&1; rc=$?
      if [ "$rc" = 0 ]; then scripts/check-compose-negctl.sh "${file%.txt}" > "$file" 2>&1; rc=$?; fi ;;
    sample-memory-grafana) scripts/sample-memory.sh grafana 30 10 > "$file" 2>&1; rc=$? ;;
    fresh-clone|fresh-clone-abort-check|clean|demo|failure-deploys|interrupted-destroy|check-compose|build|down|up|test|test-integration|lint|toolchain|build-check|rules-test|incident-drill|restore-drill|fault-drill)
      make "$step" > "$file" 2>&1 || rc=$? ;;
    *) echo "evidence: unknown step $step" > "$file"; rc=2 ;;
  esac
  echo "evidence: $step -> exit status $rc" | tee -a "$out/steps.txt"
  case $step in
    demo) d=$(latest demo); [ -n "$d" ] && mkdir -p "${file%.txt}" && { cp -r "$d". "${file%.txt}/" || echo "evidence: copying $d failed" | tee -a "$out/steps.txt"; } ;;
    clean) d=$(latest clean); [ -n "$d" ] && mkdir -p "${file%.txt}" && cp "$d"*.txt "$d"*.json* "${file%.txt}/" 2>/dev/null ;;
    interrupted-destroy) d=$(latest interrupted-destroy); [ -n "$d" ] && mkdir -p "${file%.txt}" && { cp -r "$d". "${file%.txt}/" || echo "evidence: copying $d failed" | tee -a "$out/steps.txt"; } ;;
    fresh-clone-abort-check) d=$(latest fresh-clone-abort-check); [ -n "$d" ] && mkdir -p "${file%.txt}" && { cp -r "$d". "${file%.txt}/" || echo "evidence: copying $d failed" | tee -a "$out/steps.txt"; } ;;
    fresh-clone) d=$(latest fresh-clone); [ -n "$d" ] && mkdir -p "${file%.txt}" && { cp -r "$d". "${file%.txt}/" || echo "evidence: copying $d failed" | tee -a "$out/steps.txt"; } ;;
    incident-drill|restore-drill|fault-drill)
      # The drill's whole run directory (report, raw JSONL, timeline, host
      # steps), under its run ID.
      kinds=${step%-drill}
      [ "$step" != fault-drill ] || kinds="fault-outage fault-rotation"
      for k in $kinds; do
        d=$(latest "$k")
        [ -n "$d" ] && mkdir -p "${file%.txt}" && cp -r "${d%/}" "${file%.txt}/"
      done ;;
  esac
done
if porcelain=$(git status --porcelain); then
  dirty=$(lines "$porcelain")
  echo "evidence: git status --porcelain lines at the end: $dirty" | tee -a "$out/steps.txt"
else
  echo "evidence: git status --porcelain failed at the end" | tee -a "$out/steps.txt"
  exit 1
fi
