#!/usr/bin/env sh
# Host-side check of the workspace rules for every compose service in every
# profile (plan KTD16). It allowlists the keys of the rendered compose config.
# For each service it inspects a running container and compares: CPU and
# memory caps, jobs.* labels, the configured user and the uid its processes
# run as, privilege-related settings (privileged, cap_add, devices, sysctls,
# pid/ipc/userns modes, security options), the project network as its only
# network, no published ports, and its exact mounts (only dev bind-mounts,
# and only the repo). It sums the caps of every running jobs.team=ch
# container against the track budget, checks every project volume is a plain
# local volume, that compose.ports.yaml publishes only Grafana and Prometheus
# and only on 127.0.0.1, and Grafana's anonymous-only access.
#
# Leaves the default-profile stack running; containers it starts for
# profiled services are removed. Prints what it observed for each service,
# every failure, and exits 1 if there was any.
#
# Environment: COMPOSE_PROJECT_NAME and COMPOSE_FILE as for docker compose;
# CHECK_COMPOSE_PORTS_FILE replaces compose.ports.yaml (negative controls).
set -eu

project=${COMPOSE_PROJECT_NAME:-ch-cloud-developer-platform}
uid=$(id -u) gid=$(id -g)
# compose.yaml interpolates ${UID} and ${GID}. Export them so a direct run
# starts the same users as `make check-compose`.
UID=$uid GID=$gid
export UID GID
echo "check-compose: host id -u $uid, id -g $gid (expected user $uid:$gid and process uid $uid for host-user services)"
repo=$(pwd -P)
ports_file=${CHECK_COMPOSE_PORTS_FILE:-compose.ports.yaml}
failed=0
fail() { echo "check-compose: FAIL $*" >&2; failed=1; }
baseline=$repo/runs/.stack-baseline-$project

# One row per service. Adding a service means adding a row.
#   profile: "-" for the default profile
#   start:   up (long-running), run (no long-running command of its own;
#            started with `run ... sleep`), once (one-shot, inspected exited)
#   uid:     uid its processes must run as ("-" for one-shot)
#   groups:  HostConfig.GroupAdd as JSON (null for none)
#   mounts:  every mount, sorted: volume:<name>:<dest>:rw|ro or bind:repo:<dest>:rw
expected="secrets-init - once 100000000 67108864 $uid:$gid - null volume:bootstrap-secrets:/secrets/bootstrap:rw,volume:node-secrets:/secrets/node:rw,volume:ops-secrets:/secrets/ops:rw,volume:pg-data:/pgdata:ro
dev tools run 1250000000 2147483648 $uid:$gid $uid null bind:repo:/workspace:rw,volume:${project}-backups:/backups:rw,volume:gocache:/home/dev/.cache:rw,volume:gomodcache:/home/dev/go/pkg/mod:rw,volume:ops-secrets:/secrets/ops:ro
registry - up 100000000 134217728 $uid:$gid $uid null volume:registry-data:/var/lib/registry:rw
node - up 500000000 671088640 $uid:$gid $uid null volume:bootstrap-secrets:/secrets/bootstrap:ro,volume:node-secrets:/secrets/node:rw,volume:node-state:/var/lib/node:rw,volume:ops-secrets:/secrets/ops:ro
postgres - up 400000000 536870912 postgres 999 [\"$gid\"] volume:bootstrap-secrets:/secrets/bootstrap:ro,volume:pg-data:/var/lib/postgresql/data:rw
prometheus - up 250000000 402653184 $uid:$gid $uid null volume:prometheus-data:/prometheus:rw
loadgen - up 100000000 134217728 $uid:$gid $uid null volume:loadgen-runs:/runs:rw,volume:ops-secrets:/secrets/loadgen-control-token:ro
restore-db restore up 200000000 268435456 postgres 999 [\"$gid\"] volume:ops-secrets:/secrets/restore-db-superuser:ro,volume:restore-data:/var/lib/postgresql/data:rw
grafana - up 200000000 402653184 472 472 null volume:grafana-data:/var/lib/grafana:rw"

# A running container whose memory.events counts `max` (it reached its cap
# and was reclaimed) fails unless it has a waiver here, one per line:
#   service|cap bytes|image|measured anonymous memory|reason|retire when
# A waiver holds only for the cap and image it was measured at (it lapses
# when either changes; an image built on a pinned base is identified by its
# jobs.base-image label, ID70), and only while memory.stat `anon` stays at or below
# 80% of the cap, which check-compose reads for every waived service.
# OOM (memory.events oom, oom_kill, State.OOMKilled) is never waived.
max_waivers="grafana|402653184|grafana/grafana:13.2.3@sha256:b28bae15e219c998fb0e0424ed724930cc61b1f61fb404d47c862f9a23f9e572|anon 184-221 MiB (47-57% of the cap) in 30 samples over 5 minutes after a fresh start of the built image (base pinned in the Dockerfile) on 2026-10-12, docs/evidence/m3/05-sample-memory-grafana.txt; max 552 at the first sample, 557 at the last (an earlier start reached 43123)|page cache fills the rest of the cap and the kernel reclaims it (oom=0)|retire when a fresh start keeps memory.events max at 0 over an hour"
anon_bound_pct=80

for s in $(docker compose --profile '*' config --services); do
  echo "$expected" | grep -q "^$s " || fail "service $s has no row in check-compose.sh"
done

# Only these keys may appear in the rendered config. Anything else (cap_add,
# security_opt, devices, pid, ipc, userns_mode, sysctls, privileged,
# network_mode, ports, volume driver_opts, ...) needs a reviewed change here.
allowed_service_keys=" build command cpus depends_on environment group_add healthcheck image init labels mem_limit memswap_limit networks profiles user volumes working_dir "
allowed_volume_keys=" external labels name "
allowed_network_keys=" labels name "
# Build options run at build time with the daemon's privileges (network,
# privileged, entitlements, ssh, secrets), so they are allowlisted too.
allowed_build_keys=" build.args build.context build.dockerfile build.labels build.target "
keys=$(docker compose --profile '*' config | awk '
  /^[^ ]/ { section = $1; sub(/:$/, "", section); next }
  /^  [^ ]/ { name = $1; sub(/:$/, "", name); next }
  /^    [^ ]/ { key = $1; sub(/:.*/, "", key); print section, name, key; next }
  /^      [^ -]/ && section == "services" && key == "build" { sub_key = $1; sub(/:.*/, "", sub_key); print section, name, "build." sub_key }')
while read -r section name key; do
  case $section:$key in
    services:build.*) allowed=$allowed_build_keys ;;
    services:*) allowed=$allowed_service_keys ;;
    volumes:*) allowed=$allowed_volume_keys ;;
    networks:*) allowed=$allowed_network_keys ;;
    *) continue ;;
  esac
  case $allowed in *" $key "*) ;; *) fail "config: $section.$name sets '$key', which is not allowlisted" ;; esac
done <<KEYS
$keys
KEYS

out=$(docker compose up -d --wait 2>&1) || { echo "$out" >&2; exit 1; }

started="" # containers this script started; removed on exit
upped=""   # profile services this script brought up; removed on exit
cleanup() {
  for c in $started; do docker rm -f "$c" >/dev/null 2>&1; done
  for svc in $upped; do
    docker compose --profile '*' rm -sf "$svc" >/dev/null 2>&1
  done
  # restore-db's data volume, only when this script created it.
  [ -z "$restore_data_created" ] || docker volume rm "${project}_restore-data" >/dev/null 2>&1
}
restore_data_created=""
docker volume inspect "${project}_restore-data" >/dev/null 2>&1 || restore_data_created=1
trap cleanup EXIT
while read -r svc profile start _; do
  [ "$profile" != - ] || continue
  case $start in
    run)
      name="ch-cdp-check-$svc-$$"
      docker compose --profile "$profile" run -d --name "$name" "$svc" sleep 300 >/dev/null
      started="$started $name" ;;
    *)
      if [ -z "$(docker ps -q --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=$svc")" ]; then
        upped="$upped $svc"
      fi
      out=$(docker compose --profile "$profile" up -d --wait "$svc" 2>&1) || { echo "$out" >&2; exit 1; } ;;
  esac
done <<EXPECTED
$expected
EXPECTED

container_of() {
  for c in $started; do
    case $c in "ch-cdp-check-$1-$$") echo "$c"; return ;; esac
  done
  docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=$1" \
    --filter "label=com.docker.compose.oneoff=False"
}

inspect_format='{{.HostConfig.NanoCpus}} {{.HostConfig.Memory}} swap={{.HostConfig.MemorySwap}} {{.Config.User}} group_add={{json .HostConfig.GroupAdd}} {{index .Config.Labels "jobs.team"}} {{index .Config.Labels "jobs.repo"}} privileged={{.HostConfig.Privileged}} cap_add={{json .HostConfig.CapAdd}} devices={{json .HostConfig.Devices}} sysctls={{json (index .HostConfig "Sysctls")}} pid={{.HostConfig.PidMode}} ipc={{.HostConfig.IpcMode}} security_opt={{json .HostConfig.SecurityOpt}} userns={{.HostConfig.UsernsMode}} network={{.HostConfig.NetworkMode}} networks={{len .NetworkSettings.Networks}} ports={{len .HostConfig.PortBindings}} restarts={{.RestartCount}}'
mount_format='{{range .Mounts}}{{.Type}}:{{if eq .Type "volume"}}{{.Name}}{{else}}{{.Source}}{{end}}:{{.Destination}}:{{if .RW}}rw{{else}}ro{{end}}{{"\n"}}{{end}}'

# A here-document keeps the loop in this shell, so fail() can set $failed.
inspected=0 rows=0
while read -r svc profile start cpus mem user puid groups mounts; do
  rows=$((rows + 1))
  c=$(container_of "$svc")
  case $c in
    "") fail "$svc: no container found"; continue ;;
    *[!0-9a-zA-Z_-]*) fail "$svc: more than one container: $c"; continue ;;
  esac
  got=$(docker inspect --format "$inspect_format" "$c") || { fail "$svc: docker inspect failed"; continue; }
  inspected=$((inspected + 1))
  # The container must be the one make up recorded (stack-baseline.sh): a
  # restart or recreation would reset its memory.events unseen.
  # Only long-running services: a one-shot (secrets-init) runs again on
  # every up, so its identity changes by design.
  recorded=
  if [ -f "$baseline" ] && [ "$start" = up ]; then
    recorded=$(awk -v s="$svc" '$1 == s { print $2 " " $3 }' "$baseline")
  fi
  if [ -n "$recorded" ]; then
    identity=$(docker inspect --format '{{.Id}} {{.State.StartedAt}}' "$c")
    [ "$identity" = "$recorded" ] || fail "$svc: container_replaced: it is '$identity', but make up recorded '$recorded'"
  fi
  # Swap capped at the memory limit: MemorySwap counts memory plus swap.
  want="$cpus $mem swap=$mem $user group_add=$groups ch cloud-developer-platform privileged=false cap_add=null devices=null sysctls=null pid= ipc=private security_opt=null userns= network=${project}_default networks=1 ports=0 restarts=0"
  [ "$got" = "$want" ] || fail "$svc: got '$got', want '$want'"

  # Volume names lose the project prefix and the repo path becomes "repo";
  # any other bind source stays a full path and so cannot match.
  got_mounts=$(docker inspect --format "$mount_format" "$c" | grep -v '^$' \
    | sed -e "s|^volume:${project}_|volume:|" -e "s|^bind:$repo:|bind:repo:|" | sort | paste -sd, -)
  [ "$got_mounts" = "$mounts" ] || fail "$svc: mounts are '$got_mounts', want '$mounts'"

  uids=-
  if [ "$puid" != - ]; then
    uids=$(docker top "$c" -o pid,uid | awk 'NR > 1 { print $2 }' | sort -u | paste -sd, -)
    [ "$uids" = "$puid" ] || fail "$svc: processes run as uid '$uids', want '$puid'"
  fi
  # OOM at the cap fails; reaching the cap (memory.events max) fails unless
  # waived. memory.events counts since the container's cgroup was created,
  # so restarts=0 (above) is what makes "no events" cover the whole run.
  state=$(docker inspect --format '{{.State.Running}} {{.State.OOMKilled}}' "$c") || { fail "$svc: docker inspect failed"; continue; }
  [ "${state#* }" = false ] || fail "$svc: State.OOMKilled=true (the kernel OOM-killed a process in the container)"
  events=-
  if [ "${state% *}" = true ]; then
    events=$(docker exec "$c" cat /sys/fs/cgroup/memory.events 2>/dev/null \
      | awk '$1 == "max" || $1 == "oom" || $1 == "oom_kill" { v[$1] = $2; n++ } END { if (n == 3) printf "max=%s oom=%s oom_kill=%s", v["max"], v["oom"], v["oom_kill"] }') || events=""
    if [ -z "$events" ]; then
      fail "$svc: cannot read /sys/fs/cgroup/memory.events"
      events=unreadable
    else
      set -- $events
      max=${1#max=} oom=${2#oom=} oom_kill=${3#oom_kill=}
      [ "$oom" = 0 ] && [ "$oom_kill" = 0 ] || fail "$svc: OOM at the memory cap: memory.events oom=$oom oom_kill=$oom_kill"
      waiver=$(echo "$max_waivers" | grep "^$svc|" || true)
      if [ -n "$waiver" ]; then
        wcap=$(echo "$waiver" | cut -d'|' -f2) wimage=$(echo "$waiver" | cut -d'|' -f3)
        cimage=$(docker inspect --format '{{if index .Config.Labels "jobs.base-image"}}{{index .Config.Labels "jobs.base-image"}}{{else}}{{.Config.Image}}{{end}}' "$c")
        if [ "$wcap" != "$mem" ] || [ "$wimage" != "$cimage" ]; then
          events="$events (waiver lapsed: measured at cap $wcap image $wimage; the container has cap $mem image $cimage)"
          waiver=""
        else
          anon=$(docker exec "$c" cat /sys/fs/cgroup/memory.stat 2>/dev/null | awk '$1 == "anon" { print $2 }') || anon=""
          if [ -z "$anon" ]; then
            fail "$svc: cannot read memory.stat anon for its waiver"
          else
            pct=$((anon * 100 / mem))
            [ "$pct" -le "$anon_bound_pct" ] || fail "$svc: memory.stat anon=$anon is $pct% of its cap, over the waiver's $anon_bound_pct% bound"
            events="$events anon=$anon ($pct% of the cap; waiver: $(echo "$waiver" | cut -d'|' -f4-))"
          fi
        fi
      fi
      if [ "$max" != 0 ] && [ -z "$waiver" ]; then
        fail "$svc: memory.events max=$max (it reached its memory cap) and has no waiver"
      fi
    fi
  fi
  echo "check-compose: observed $svc (profile $profile): $got; mounts $got_mounts; process uids $uids; memory.events $events"
done <<EXPECTED
$expected
EXPECTED
[ "$inspected" -gt 0 ] && [ "$inspected" = "$rows" ] || fail "inspected $inspected of $rows services"

# restore-db and loadgen each see one file of ops-secrets (their own
# credential) through a volume subpath (the plan's M0 note on U13, ID90);
# the mount row above cannot tell a subpath from the whole volume.
for pair in restore-db:restore-db-superuser loadgen:loadgen-control-token; do
  svc=${pair%%:*} want=${pair#*:}
  c=$(container_of "$svc")
  [ -n "$c" ] || continue
  sub=$(docker inspect --format '{{range .HostConfig.Mounts}}{{if eq .Target "/secrets/'"$want"'"}}{{if .VolumeOptions}}{{.VolumeOptions.Subpath}}{{end}}{{end}}{{end}}' "$c")
  [ "$sub" = "$want" ] || fail "$svc: ops-secrets is mounted with subpath '$sub', want $want"
  echo "check-compose: observed $svc ops-secrets subpath $sub"
done

# The whole track, not one service at a time: every running jobs.team=ch
# container (this stack, the containers started above, anything else of the
# track) must have caps, and together they must fit the track budget.
cpu_budget=3000000000 mem_budget=5368709120 # 3 CPUs, 5 GiB
ids=$(docker ps -q --filter label=jobs.team=ch)
[ -n "$ids" ] || fail "budget: no running jobs.team=ch container was found"
# shellcheck disable=SC2086
caps=$(docker inspect --format '{{.Name}} {{.HostConfig.NanoCpus}} {{.HostConfig.Memory}}' $ids) || fail "budget: docker inspect failed"
totals=$(echo "$caps" | awk '
  NF == 3 && ($2 == 0 || $3 == 0) { print "uncapped", $1 }
  NF == 3 { cpu += $2; mem += $3; n++ }
  END { printf "total %d %.0f %.0f\n", n, cpu, mem }')
echo "$totals" | grep '^uncapped' | while read -r _ name; do echo "check-compose: FAIL budget: $name has no CPU or memory cap" >&2; done
echo "$totals" | grep -q '^uncapped' && failed=1
read -r _ n cpu mem <<TOTALS
$(echo "$totals" | grep '^total')
TOTALS
[ "$cpu" -le "$cpu_budget" ] && [ "$mem" -le "$mem_budget" ] \
  || fail "budget: $n running jobs.team=ch containers cap $cpu nano-CPUs and $mem bytes, over $cpu_budget and $mem_budget"
echo "check-compose: observed track total: $n running jobs.team=ch containers, $cpu nano-CPUs, $mem bytes memory (budget $cpu_budget, $mem_budget)"

# The external backups volume carries the repo's labels but no compose
# project label, so it is checked by name.
for name in $(docker volume ls -q --filter "label=com.docker.compose.project=$project") "${project}-backups"; do
  got=$(docker volume inspect --format '{{index .Labels "jobs.team"}} {{index .Labels "jobs.repo"}} {{.Driver}} {{json .Options}}' "$name")
  # driver_opts could bind any host path behind a volume name.
  [ "$got" = "ch cloud-developer-platform local null" ] || fail "volume $name: got '$got', want 'ch cloud-developer-platform local null'"
done
for name in $(docker network ls -q --filter "label=com.docker.compose.project=$project"); do
  got=$(docker network inspect --format '{{index .Labels "jobs.team"}} {{index .Labels "jobs.repo"}}' "$name")
  [ "$got" = "ch cloud-developer-platform" ] || fail "network $name: labels '$got'"
done

# published FILE...: one line "service host_ip target published" per port
# that the merged compose config publishes ("-" for an unset host_ip).
published() {
  args=""
  for f in "$@"; do args="$args -f $f"; done
  # shellcheck disable=SC2086
  docker compose $args --profile '*' config | awk '
    function flush() { if (item) print svc, (h == "" ? "-" : h), t, p; item = 0; h = t = p = "" }
    /^services:/ { s = 1; next }
    /^[^ ]/ { flush(); s = 0; next }
    !s { next }
    /^  [^ ]/ { flush(); svc = $1; sub(/:$/, "", svc); ports = 0; next }
    /^    [^ ]/ { flush(); ports = ($1 == "ports:"); next }
    !ports { next }
    /^      - / { flush(); item = 1 }
    {
      l = $0; sub(/^ *(- )?/, "", l)
      k = l; sub(/:.*/, "", k)
      v = l; sub(/^[^:]*: */, "", v); gsub(/"/, "", v)
      if (k == "host_ip") h = v; else if (k == "target") t = v; else if (k == "published") p = v
    }
    END { flush() }'
}
base_files=$(echo "${COMPOSE_FILE:-compose.yaml}" | tr ':' ' ')
# shellcheck disable=SC2086
got=$(published $base_files | paste -sd, -)
[ -z "$got" ] || fail "ports: default stack publishes '$got', want nothing"
# shellcheck disable=SC2086
got=$(published $base_files "$ports_file" | sort | paste -sd, -)
want="grafana 127.0.0.1 3000 3000,prometheus 127.0.0.1 9090 9090"
[ "$got" = "$want" ] || fail "ports: $ports_file publishes '$got', want '$want'"
echo "check-compose: observed ports with $ports_file: $got"

# Grafana: anonymous Viewer works; the default admin login does not.
dev=$(container_of dev)
anon=$(docker exec "$dev" curl -s -o /dev/null -w '%{http_code}' http://grafana:3000/api/org || true)
[ "$anon" = 200 ] || fail "grafana: anonymous /api/org returned $anon, want 200"
admin=$(docker exec "$dev" curl -s -o /dev/null -w '%{http_code}' -u admin:admin http://grafana:3000/api/admin/settings || true)
[ "$admin" = 401 ] || [ "$admin" = 403 ] || fail "grafana: admin:admin on /api/admin/settings returned $admin, want 401 or 403"
login=$(docker exec "$dev" curl -s -H 'Content-Type: application/json' -d '{"user":"admin","password":"admin"}' http://grafana:3000/login || true)
case $login in *auth.client.notConfigured*) ;; *) fail "grafana: login form answered '$login', want auth.client.notConfigured" ;; esac
echo "check-compose: observed grafana anonymous /api/org=$anon, admin:admin /api/admin/settings=$admin, POST /login=$login"
# Prometheus loaded the alert rules and every rule is healthy (plan U11). A
# rule file it cannot read leaves it running with no rules at all, which
# the first incident drill found.
rules=$(docker exec "$dev" curl -s http://prometheus:9090/api/v1/rules || true)
for alert in RecordsFailureRatioHigh LoadgenTelemetryMissing; do
  case $rules in *"\"name\":\"$alert\""*) ;; *) fail "prometheus: alert rule $alert is not loaded" ;; esac
done
case $rules in *'"health":"err"'*|*'"health":"unknown"'*) fail "prometheus: a rule is not healthy" ;; esac
targets=$(docker exec "$dev" curl -s 'http://prometheus:9090/api/v1/targets?state=active' || true)
for job in loadgen records node; do
  case $targets in *"\"job\":\"$job\""*) ;; *) fail "prometheus: no scrape target for job $job" ;; esac
done
echo "check-compose: observed prometheus rules RecordsFailureRatioHigh and LoadgenTelemetryMissing loaded; targets for loadgen, records, node"

# The provisioned dashboard and data source load (plan U11). Grafana's
# health check passes before provisioning has finished, so each is polled
# for up to 30 s and judged on its last answer.
grafana_code() {
  i=0 code=000
  while [ "$i" -lt 30 ]; do
    code=$(docker exec "$dev" curl -s -o /dev/null -w '%{http_code}' "$1" || true)
    [ "$code" != 200 ] || break
    sleep 1
    i=$((i + 1))
  done
  echo "$code"
}
dash=$(grafana_code http://grafana:3000/api/dashboards/uid/records)
[ "$dash" = 200 ] || fail "grafana: the records dashboard answered $dash, want 200"
ds=$(grafana_code http://grafana:3000/api/datasources/uid/prometheus/health)
[ "$ds" = 200 ] || fail "grafana: the Prometheus data source health answered $ds, want 200"
echo "check-compose: observed grafana dashboard records=$dash, data source prometheus health=$ds"

[ "$failed" = 0 ] || exit 1
echo "check-compose: PASS for $(echo "$expected" | cut -d' ' -f1 | paste -sd' ' -) (project $project)"
