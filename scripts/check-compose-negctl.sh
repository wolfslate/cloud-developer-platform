#!/usr/bin/env sh
# Usage: scripts/check-compose-negctl.sh <output dir> [fixture...]
# With fixture names (as in the pinned list), only those controls run.
# Proves scripts/check-compose.sh can fail: runs it once per fixture in
# tests/fixtures/compose/negative-*.yaml, in a separate compose project, and
# asserts it exits 1, that each of the fixture's "# expect-fail:" patterns
# matches a FAIL line, and that there are no other FAIL lines. A fixture marked "# replaces: compose.ports.yaml"
# stands in for the ports override instead of being merged into the stack; one
# marked "# stale-baseline: SERVICE" runs with a container identity baseline
# whose entry for SERVICE no container can match.
# Keeps each raw output, removes the project and its images afterwards, and
# asserts nothing of it is left.
set -eu

outdir=${1:?usage: $0 <output dir>}
mkdir -p "$outdir"
main=ch-cloud-developer-platform
# A project name of its own per run, so leftovers of an earlier run can
# never be mistaken for, or removed as, this run's.
neg=ch-cdp-negctl-$$
UID=$(id -u) GID=$(id -g)
export UID GID

# One stack at a time: both projects together would exceed the track budget.
if [ -n "$(docker ps -q --filter "label=com.docker.compose.project=$main")" ]; then
  echo "negctl: the $main stack is running; run 'make down' first" >&2
  exit 1
fi

# negative-volume-bind-opts.yaml binds this directory (inside the repo, the
# one host path the workspace allows) behind a named volume.
mkdir -p runs/negctl-bind
# The control set is pinned by name: a fixture that is deleted, renamed or
# added without being listed here fails the run.
fixtures="build-key cap-add container-replaced extra-bind grafana-no-provisioning group-add labels memory-events-unreadable no-mem-limit oom over-budget ports-all-interfaces prometheus-no-rules restore-db-whole-ops-volume swap-uncapped sysctls unlisted-service user volume-bind-opts waiver-anon-bound"
failed=0
present=$(ls tests/fixtures/compose/ | sed -n 's/^negative-\(.*\)\.yaml$/\1/p' | sort | paste -sd' ' -)
[ "$present" = "$fixtures" ] || { echo "negctl: fixtures on disk '$present' differ from the pinned list '$fixtures'" >&2; failed=1; }
selected=$fixtures
if [ $# -gt 1 ]; then
  shift
  selected=$*
  for name in $selected; do
    case " $fixtures " in *" $name "*) ;; *) echo "negctl: $name is not in the pinned list" >&2; exit 1 ;; esac
  done
fi
for name in $selected; do
  f=tests/fixtures/compose/negative-$name.yaml
  [ -f "$f" ] || { echo "negctl: missing fixture $f" >&2; failed=1; continue; }
  base=$(basename "$f" .yaml)
  expected=$(grep -c '^# expect-fail: ' "$f" || true)
  if grep -q '^# replaces: compose.ports.yaml' "$f"; then
    files=compose.yaml ports=$f
  else
    files=compose.yaml:$f ports=compose.ports.yaml
  fi
  # The stack mounts the project's external backups volume; this run owns
  # the one named after its own project.
  docker volume inspect "$neg-backups" >/dev/null 2>&1 || docker volume create --label jobs.team=ch \
    --label jobs.repo=cloud-developer-platform --label jobs.retained=backups "$neg-backups" >/dev/null
  baseline=runs/.stack-baseline-$neg
  rm -f "$baseline"
  stale=$(sed -n 's/^# stale-baseline: //p' "$f")
  [ -z "$stale" ] || echo "$stale $(printf '0%.0s' $(seq 64)) 2026-01-01T00:00:00Z" > "$baseline"
  rc=0
  COMPOSE_PROJECT_NAME=$neg COMPOSE_FILE=$files CHECK_COMPOSE_PORTS_FILE=$ports \
    scripts/check-compose.sh > "$outdir/$base.raw.txt" 2>&1 || rc=$?
  fails=$(grep -c 'check-compose: FAIL' "$outdir/$base.raw.txt" || true)
  matched=0
  while IFS= read -r pattern; do
    [ -n "$pattern" ] || continue
    if grep -Eq "check-compose: $pattern" "$outdir/$base.raw.txt"; then
      matched=$((matched + 1))
    else
      echo "negctl:   no FAIL line matches: $pattern"
    fi
  done <<PATTERNS
$(sed -n 's/^# expect-fail: //p' "$f")
PATTERNS
  echo "negctl: $base: check-compose exit status $rc; FAIL lines $fails; expected FAIL patterns matched $matched of $expected"
  grep 'check-compose: FAIL' "$outdir/$base.raw.txt" | sed 's/^/negctl:   /'
  if [ "$rc" != 1 ] || [ "$expected" = 0 ] || [ "$matched" != "$expected" ] || [ "$fails" != "$expected" ]; then
    echo "negctl: $base did not fail as expected" >&2
    failed=1
  fi
  docker compose -p "$neg" --profile '*' down -v --remove-orphans > "$outdir/$base.down.txt" 2>&1
  rm -f "$baseline"
done

docker volume rm "$neg-backups" >/dev/null 2>&1 || true
images=$(docker images --format '{{.Repository}}:{{.Tag}}' | grep "^$neg-" || true)
echo "negctl: project $neg"
[ -z "$images" ] || docker rmi $images > /dev/null
left="containers=$(docker ps -aq --filter "label=com.docker.compose.project=$neg" | wc -l)"
left="$left volumes=$(docker volume ls -q --filter "label=com.docker.compose.project=$neg" | wc -l | tr -d ' ')$(docker volume inspect "$neg-backups" >/dev/null 2>&1 && echo "+backups" || true)"
left="$left networks=$(docker network ls -q --filter "label=com.docker.compose.project=$neg" | wc -l)"
left="$left images=$(docker images --format '{{.Repository}}' | grep -c "^$neg-" || true)"
echo "negctl: left after cleanup: $left"
[ "$left" = "containers=0 volumes=0 networks=0 images=0" ] || { echo "negctl: $neg left resources behind" >&2; failed=1; }
exit "$failed"
