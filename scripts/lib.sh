# Shared by the drills (demo, interrupted-destroy); sourced, not run. Before
# sourcing, set drill (the name that starts each line), out (the run's
# directory), run_id (the run's lease ID) and cli (how to run the CLI:
# "platform" in dev, "dev platform" on the host).

# step NAME CMD...: runs CMD with its output in $out/NAME.txt and in the
# drill log, and records "<drill>: NAME -> exit status N" in $out/steps.txt.
# It never stops the drill; expect does. CMD runs in a subshell with set -e,
# outside any condition: a shell function called from if, &&, || or ! runs
# with set -e off, so a failing command inside it would not fail the step.
step() {
  name=$1; shift
  case $- in *e*) errexit=1 ;; *) errexit= ;; esac
  set +e
  ( set -e; "$@" ) > "$out/$name.txt" 2>&1
  rc=$?
  [ -z "$errexit" ] || set -e
  { echo "\$ $*"; cat "$out/$name.txt"; } >> "$out/$drill.log"
  echo "$drill: $name -> exit status $rc" | tee -a "$out/steps.txt" "$out/$drill.log"
  return 0
}

# expect NAME STATUS: the last run of step NAME exited STATUS, or the drill
# stops.
expect() {
  got=$(sed -n "s/^$drill: $1 -> exit status //p" "$out/steps.txt" | tail -n 1)
  [ "$got" = "$2" ] || fail "$1 exited $got, want $2"
}

fail() {
  echo "$drill: $*" | tee -a "$out/steps.txt" "$out/$drill.log" >&2
  exit 1
}

# require_unknown_service SERVICE NAME: the node must answer 404
# unknown_service for SERVICE. A drill never adopts a service it did not
# create, so its destroy can never remove someone else's.
require_unknown_service() {
  step "$2" $cli status "$1"
  expect "$2" 1
  grep -q '^platform status: node answered 404 unknown_service:' "$out/$2.txt" \
    || fail "the node already has state for $1 (or could not say); this drill only works on a service it creates; see $out/$2.txt"
}

# require_own_releases SERVICE NAME: every release of SERVICE was made by
# this run, checked right before the drill destroys it.
require_own_releases() {
  step "$2" $cli status "$1"
  expect "$2" 0
  all=$(grep -c "^  $1/r[0-9]* " "$out/$2.txt" || true)
  own=$(grep -c "^  $1/r[0-9]* .* run $run_id digest " "$out/$2.txt" || true)
  [ "$all" -gt 0 ] && [ "$all" = "$own" ] \
    || fail "$own of $all releases of $1 carry run $run_id; not destroying a service this run did not make"
}

# release_of NAME: the release a succeeded deploy or rollback step reports.
release_of() {
  sed -n 's/^\(deploy\|rollback\) .* succeeded: release \([^ ]*\) .*/\2/p' "$out/$1.txt" | tail -n 1
}
