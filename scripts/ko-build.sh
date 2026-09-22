#!/bin/sh
# Usage: scripts/ko-build.sh records|records-drillbad
# Builds a service image daemonlessly with ko, pushes it to the local
# registry, and prints its digest reference. Runs in dev.
#
# Reproducible: the timestamp is the commit time and nothing else in the
# image depends on when or where it was built, so the same commit gives the
# same digest. records-drillbad is the same package compiled with
# -tags drillbad (the incident drill's bad revision), pushed to its own repo.
set -eu

case ${1:-} in
  records) tags= ;;
  records-drillbad) tags=-tags=drillbad ;;
  *) echo "usage: $0 records|records-drillbad" >&2; exit 2 ;;
esac

SOURCE_DATE_EPOCH=$(git log -1 --format=%ct)
export SOURCE_DATE_EPOCH KO_DATA_DATE_EPOCH="$SOURCE_DATE_EPOCH"
export KO_DOCKER_REPO="registry:5000/ch/$1"
export GOFLAGS="${GOFLAGS:+$GOFLAGS }$tags"

refs=$(mktemp)
trap 'rm -f "$refs"' EXIT
ko build --insecure-registry --bare --sbom=none --tags="$(git rev-parse --short HEAD)" \
  --image-refs="$refs" ./templates/go-records/cmd/records >&2
cat "$refs"
