#!/bin/sh
# Usage: scripts/fresh-clone-restart-check.sh   (ID97)
# Live check that a fresh clone leaves the main stack startable: brings the
# main stack up, runs a fresh clone (targets "build"), and then the main
# stack's next make up must succeed. stack-baseline refuses a container that
# stopped with an exit other than 0 or 143, and the registry exits 2 on
# SIGTERM, so a fresh clone that only stops the main project fails here.
# Ends with make down (volumes kept). Output in
# runs/fresh-clone-restart-check-<time>/.
set -eu
UID=$(id -u) GID=$(id -g)
export UID GID
out=runs/fresh-clone-restart-check-$(date -u +%Y%m%dt%H%M%Sz)-$$
mkdir -p "$out"
log() { echo "fresh-clone-restart-check: $*" | tee -a "$out/check.log"; }

set +e
make up > "$out/up-before.txt" 2>&1
up_before=$?
set -e
log "make up before the fresh clone exited $up_before"
[ "$up_before" = 0 ] || { log "FAILED: the main stack did not start before the fresh clone"; exit 1; }

set +e
FRESH_TARGETS="build" scripts/fresh-clone.sh > "$out/fresh-clone.txt" 2>&1
fresh_rc=$?
set -e
log "fresh clone exited $fresh_rc"
states=$(docker ps -a --filter label=com.docker.compose.project=ch-cloud-developer-platform \
  --filter label=com.docker.compose.oneoff=False --format '{{.Label "com.docker.compose.service"}} {{.Status}}')
log "main project containers after the fresh clone: $(printf '%s' "$states" | grep -c . || true)"
printf '%s\n' "$states" | sed '/^$/d; s/^/fresh-clone-restart-check:   /' | tee -a "$out/check.log"

set +e
make up > "$out/up-after.txt" 2>&1
up_after=$?
set -e
log "make up after the fresh clone exited $up_after"
grep 'stopped abnormally' "$out/up-after.txt" | sed 's/^/fresh-clone-restart-check:   /' | tee -a "$out/check.log" || true

set +e
make down > "$out/down.txt" 2>&1
down_rc=$?
set -e
log "make down exited $down_rc"
if [ "$fresh_rc" = 0 ] && [ "$up_after" = 0 ] && [ "$down_rc" = 0 ]; then
  log "passed: after a fresh clone the main stack's next make up succeeded"
  exit 0
fi
log "FAILED"
exit 1
