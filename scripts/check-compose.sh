#!/usr/bin/env sh
# Host-side check of the workspace rules for every compose service (plan
# KTD16): CPU and memory caps, jobs.* labels, the user each service runs as
# (configured and observed), no privilege, the project network, no published
# ports, no Docker socket, only the repo bind-mounted (into dev), and the
# secret-volume mounts from KTD9. Grafana's anonymous-Viewer settings are
# checked over HTTP from dev. Brings the stack up with `up -d --wait` and
# leaves it running; dev runs as a throwaway container that is removed.
# Prints every failure, then exits 1 if there was any.
set -eu

project=${COMPOSE_PROJECT_NAME:-ch-cloud-developer-platform}
uid=$(id -u) gid=$(id -g)
repo=$(pwd -P)
failed=0
fail() { echo "check-compose: FAIL $*" >&2; failed=1; }

# service | NanoCpus | Memory bytes | Config.User | observed process uid ("-" for one-shot)
expected="secrets-init 100000000 67108864 $uid:$gid -
dev 1250000000 2147483648 $uid:$gid $uid
registry 100000000 134217728 $uid:$gid $uid
postgres 400000000 536870912 postgres 999
prometheus 250000000 402653184 $uid:$gid $uid
grafana 200000000 268435456 472 472"

# Every defined service must have a row above, so a new service cannot skip the check.
for s in $(docker compose --profile tools config --services); do
  echo "$expected" | grep -q "^$s " || fail "service $s has no expected row in check-compose.sh"
done

out=$(docker compose up -d --wait 2>&1) || { echo "$out" >&2; exit 1; }
dev="ch-cdp-check-dev-$$"
docker compose run -d --name "$dev" dev sleep 300 >/dev/null
trap 'docker rm -f "$dev" >/dev/null 2>&1' EXIT

container_of() {
  if [ "$1" = dev ]; then echo "$dev"; return; fi
  docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=$1" | head -n 1
}

# expected mounts: "<type>:<source or volume name>:<destination>:<rw>" sorted, one per line
expected_mounts() {
  v="${project}_"
  case $1 in
    secrets-init) printf '%s\n' "volume:${v}bootstrap-secrets:/secrets/bootstrap:true" "volume:${v}node-secrets:/secrets/node:true" "volume:${v}ops-secrets:/secrets/ops:true" ;;
    dev) printf '%s\n' "bind:$repo:/workspace:true" "volume:${v}gocache:/home/dev/.cache:true" "volume:${v}gomodcache:/home/dev/go/pkg/mod:true" "volume:${v}ops-secrets:/secrets/ops:false" ;;
    registry) printf '%s\n' "volume:${v}registry-data:/var/lib/registry:true" ;;
    postgres) printf '%s\n' "volume:${v}bootstrap-secrets:/secrets/bootstrap:false" "volume:${v}pg-data:/var/lib/postgresql/data:true" ;;
    prometheus) printf '%s\n' "volume:${v}prometheus-data:/prometheus:true" ;;
    grafana) printf '%s\n' "volume:${v}grafana-data:/var/lib/grafana:true" ;;
  esac | sort
}

# A here-document keeps the loop in this shell, so fail() can set $failed.
while read -r svc cpus mem user puid; do
  c=$(container_of "$svc")
  if [ -z "$c" ]; then fail "$svc: no container found"; continue; fi
  got=$(docker inspect --format '{{.HostConfig.NanoCpus}} {{.HostConfig.Memory}} {{.Config.User}} {{index .Config.Labels "jobs.team"}} {{index .Config.Labels "jobs.repo"}} {{.HostConfig.Privileged}} {{.HostConfig.NetworkMode}} ports={{len .HostConfig.PortBindings}}' "$c")
  want="$cpus $mem $user ch cloud-developer-platform false ${project}_default ports=0"
  [ "$got" = "$want" ] || fail "$svc: got '$got', want '$want'"

  mounts=$(docker inspect --format '{{range .Mounts}}{{.Type}}:{{if eq .Type "volume"}}{{.Name}}{{else}}{{.Source}}{{end}}:{{.Destination}}:{{.RW}}{{"\n"}}{{end}}' "$c" | grep -v '^$' | sort)
  # Anonymous volumes from an image's VOLUME line are allowed; they are not host paths.
  mounts=$(echo "$mounts" | grep -Ev '^volume:[0-9a-f]{64}:' || true)
  [ "$mounts" = "$(expected_mounts "$svc")" ] || fail "$svc: mounts are
$mounts
want
$(expected_mounts "$svc")"
  docker inspect --format '{{range .Mounts}}{{.Source}} {{.Destination}}{{"\n"}}{{end}}' "$c" | grep -q 'docker.sock' && fail "$svc: mounts the Docker socket"

  if [ "$puid" != "-" ]; then
    uids=$(docker top "$c" -o pid,uid | awk 'NR > 1 { print $2 }' | sort -u | tr '\n' ' ')
    [ "$uids" = "$puid " ] || fail "$svc: processes run as uid '$uids', want '$puid'"
  fi
done <<EXPECTED
$expected
EXPECTED

for kind in volume network; do
  for name in $(docker "$kind" ls -q --filter "label=com.docker.compose.project=$project"); do
    labels=$(docker "$kind" inspect --format '{{index .Labels "jobs.team"}} {{index .Labels "jobs.repo"}}' "$name")
    [ "$labels" = "ch cloud-developer-platform" ] || fail "$kind $name has labels '$labels'"
  done
done

# Grafana: anonymous Viewer works; the default admin login does not.
anon=$(docker exec "$dev" curl -s -o /dev/null -w '%{http_code}' http://grafana:3000/api/org || true)
[ "$anon" = 200 ] || fail "grafana: anonymous /api/org returned $anon, want 200"
admin=$(docker exec "$dev" curl -s -o /dev/null -w '%{http_code}' -u admin:admin http://grafana:3000/api/admin/settings || true)
[ "$admin" = 401 ] || [ "$admin" = 403 ] || fail "grafana: admin:admin on /api/admin/settings returned $admin, want 401 or 403"
login=$(docker exec "$dev" curl -s -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -d '{"user":"admin","password":"admin"}' http://grafana:3000/login || true)
[ "$login" != 200 ] || fail "grafana: login form accepted admin:admin"

[ "$failed" = 0 ] || exit 1
echo "check-compose: PASS for $(echo "$expected" | cut -d' ' -f1 | tr '\n' ' ')(project $project)"
echo "check-compose: caps, labels, users (configured and observed), unprivileged, ${project}_default network, no published ports, no Docker socket, repo bind-mounted only into dev, secret mounts as KTD9, volumes and network labelled"
echo "check-compose: grafana anonymous /api/org=$anon, admin:admin=$admin, login form=$login"
