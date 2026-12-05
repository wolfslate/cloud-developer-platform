#!/bin/sh
# Usage: scripts/drill-interrupt-check.sh   (make drill-interrupt-check)
# The live test for an interrupted drill (ID91): starts a real drill
# (fault-rotation), waits until it has deployed records and the load is
# running, sends it SIGINT as Ctrl-C would, and then checks, independently
# of the drill's own cleanup report, that the node no longer knows records,
# the node's lease is not held by the run, and the run's load has stopped.
# Output in runs/drill-interrupt-check-<time>/; exit 1 on any leftover.
set -eu
UID=$(id -u) GID=$(id -g)
export UID GID
out=runs/drill-interrupt-check-$(date -u +%Y%m%dt%H%M%Sz)-$$
mkdir -p "$out"
log() { echo "drill-interrupt-check: $*" | tee -a "$out/check.log"; }

# A background job of a non-interactive shell starts with SIGINT ignored;
# env --default-signal restores it, so the drill sees a real Ctrl-C.
env --default-signal=INT scripts/drill.sh fault-rotation > "$out/drill.txt" 2>&1 &
drill=$!
# The drill's run directory and the moment its load is running.
run=""
i=0
while [ "$i" -lt 300 ]; do
  run=$(sed -n 's/^drill.sh: run \(fault-rotation-[^:]*\): starting.*/\1/p' "$out/drill.txt" | head -n 1)
  if [ -n "$run" ] && grep -q 'phase warmup' "runs/$run/driver.log" 2>/dev/null; then
    break
  fi
  sleep 1
  i=$((i + 1))
done
[ -n "$run" ] && grep -q 'phase warmup' "runs/$run/driver.log" || { log "the drill never reached its load"; kill "$drill" 2>/dev/null || true; exit 1; }
log "run $run deployed records and started the load; sending SIGINT"
kill -INT "$drill"
set +e
wait "$drill"
drill_rc=$?
set -e
log "drill.sh exited $drill_rc (an interrupted drill must not exit 0)"
grep -E 'cleanup:|LEFTOVER' "runs/$run/host.log" | sed 's/^/drill-interrupt-check:   /' | tee -a "$out/check.log"

# The independent check, from dev.
set +e
docker compose run --rm dev sh -c 'go build -o /tmp/drill ./cmd/drill && exec /tmp/drill verify-clean "$0" "$1"' fault-rotation "$run" > "$out/verify.txt" 2>&1
verify_rc=$?
set -e
grep -E '^(verified clean|LEFTOVER)' "$out/verify.txt" | sed 's/^/drill-interrupt-check:   /' | tee -a "$out/check.log"
if [ "$drill_rc" != 0 ] && [ "$verify_rc" = 0 ] && grep -q 'phase warmup' "runs/$run/driver.log"; then
  log "passed: interrupted during the warm-up, the drill destroyed records, stopped its load and gave back the lease"
  exit 0
fi
log "FAILED: drill exit $drill_rc, verify exit $verify_rc"
exit 1
