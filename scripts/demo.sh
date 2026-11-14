#!/bin/sh
# make demo (U9): under the node's run lease, create the sample service, build
# it, validate, deploy, show status, deploy a second release that changes one
# non-secret configuration value, roll back, show status and destroy, with no
# manual edits. It refuses a service the node already knows, and destroys only
# a service whose every release this run made. Runs in dev; each step's
# output is in runs/<run-id>/ and the whole run in runs/<run-id>/demo.log.
set -eu
service=${DEMO_SERVICE:-records}
drill=demo
run_id=demo-$(date -u +%Y%m%dT%H%M%SZ)-$$
out=runs/$run_id
cli=platform
mkdir -p "$out"
export PLATFORM_RUN_ID=$run_id
. scripts/lib.sh

if [ -e "services/$service" ]; then
  echo "demo: services/$service already exists; a finished demo removes its own copy, so remove this one first" >&2
  exit 2
fi
require_unknown_service "$service" unknown-before-lease
step lease platform lease acquire "$run_id" demo; expect lease 0
( while sleep 15; do platform lease heartbeat "$run_id" >/dev/null 2>&1 || exit 0; done ) &
heartbeat=$!
cleanup() {
  kill "$heartbeat" 2>/dev/null || true
  platform lease release "$run_id" >> "$out/demo.log" 2>&1 || echo "demo: could not release the lease $run_id" >&2
  # Remove the service copy only if `platform create` made it.
  # Only the copy this run's create made (its marker names this run).
  marker=$(cat "services/$service/.platform-created" 2>/dev/null || true)
  if [ "$marker" = "$service run=$run_id" ]; then
    rm -r "services/$service"
  fi
}
trap cleanup EXIT
require_unknown_service "$service" unknown-under-lease

step create platform create "$service"; expect create 0
step build platform build "$service"; expect build 0
step validate platform validate "services/$service/service.yaml"; expect validate 0
step deploy platform deploy "services/$service/service.yaml"; expect deploy 0
first=$(release_of deploy)
step status platform status "$service"; expect status 0

# The second release changes one non-secret value, so its manifest hash and
# configuration revision differ.
sed 's/^env:$/env:\n  DEMO_REVISION: "2"/' "services/$service/service.yaml" > "$out/service-v2.yaml"
grep -q '^  DEMO_REVISION: "2"$' "$out/service-v2.yaml"
step deploy-v2 platform deploy "$out/service-v2.yaml"; expect deploy-v2 0
second=$(release_of deploy-v2)
if [ -z "$first" ] || [ -z "$second" ] || [ "$first" = "$second" ]; then
  fail "the second deploy did not create a new release ($first, then $second)"
fi
echo "demo: first release $first, second release $second" | tee -a "$out/demo.log"

step rollback platform rollback "$service"; expect rollback 0
rolled=$(release_of rollback)
step status-after-rollback platform status "$service"; expect status-after-rollback 0
grep -q "^  $rolled rollback serving from $first run $run_id " "$out/status-after-rollback.txt" \
  || fail "$rolled is not a serving rollback to $first made by this run"
require_own_releases "$service" own-before-destroy
step destroy platform destroy "$service"; expect destroy 0
step inventory platform inventory; expect inventory 0
echo "demo: passed (run $run_id): $first, $second, rollback $rolled to $first, destroyed; outputs in $out" | tee -a "$out/demo.log"
