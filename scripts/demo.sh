#!/bin/sh
# make demo (U9): under the node's run lease, create the sample service, build
# it, validate, deploy, show status, deploy a second release that changes one
# non-secret configuration value, roll back, show status and destroy, with no
# manual edits. Runs in dev; the log is runs/<run-id>/demo.log.
set -eu
service=${DEMO_SERVICE:-records}
run_id=demo-$(date -u +%Y%m%dT%H%M%SZ)-$$
out=runs/$run_id
mkdir -p "$out"
log=$out/demo.log
export PLATFORM_RUN_ID=$run_id

# step CMD...: runs CMD with its output in the log; prints one summary line.
step() {
  echo "\$ $*" >> "$log"
  rc=0
  "$@" >> "$log" 2>&1 || rc=$?
  echo "demo: $* -> exit status $rc" | tee -a "$log"
  return "$rc"
}
release_of() { sed -n 's/^deploy .* succeeded: release \([^ ]*\) .*/\1/p;s/^rollback .* succeeded: release \([^ ]*\) .*/\1/p' "$log" | tail -n 1; }

if [ -e "services/$service" ]; then
  echo "demo: services/$service already exists; a finished demo removes its own copy, so remove this one first" >&2
  exit 2
fi
step platform lease acquire "$run_id" demo
( while sleep 15; do platform lease heartbeat "$run_id" >/dev/null 2>&1 || exit 0; done ) &
heartbeat=$!
cleanup() {
  kill "$heartbeat" 2>/dev/null || true
  platform lease release "$run_id" >> "$log" 2>&1 || echo "demo: could not release the lease $run_id" >&2
  # Remove the service copy only if `platform create` made it.
  if [ "$(cat "services/$service/.platform-created" 2>/dev/null)" = "$service" ]; then
    rm -r "services/$service"
  fi
}
trap cleanup EXIT

step platform create "$service"
step platform build "$service"
step platform validate "services/$service/service.yaml"
step platform deploy "services/$service/service.yaml"
first=$(release_of)
step platform status "$service"

# The second release changes one non-secret value, so its manifest hash and
# configuration revision differ.
sed 's/^env:$/env:\n  DEMO_REVISION: "2"/' "services/$service/service.yaml" > "$out/service-v2.yaml"
grep -q '^  DEMO_REVISION: "2"$' "$out/service-v2.yaml"
step platform deploy "$out/service-v2.yaml"
second=$(release_of)
if [ -z "$first" ] || [ -z "$second" ] || [ "$first" = "$second" ]; then
  echo "demo: the second deploy did not create a new release ($first, then $second)" | tee -a "$log" >&2
  exit 1
fi
echo "demo: first release $first, second release $second" | tee -a "$log"

step platform rollback "$service"
rolled=$(release_of)
step platform status "$service"
grep -q "^  $rolled rollback serving from $first " "$log" || { echo "demo: $rolled is not a serving rollback to $first" | tee -a "$log" >&2; exit 1; }
step platform destroy "$service"
step platform inventory
echo "demo: passed (run $run_id): $first, $second, rollback $rolled to $first, destroyed; log $log" | tee -a "$log"
