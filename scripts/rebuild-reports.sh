#!/bin/sh
# Usage: scripts/rebuild-reports.sh [run dir...]   (runs in dev)
# Rebuilds each drill report from its raw files alone (attempts.jsonl,
# timeline.json, alert-polls.jsonl) in a scratch copy and compares the
# result byte for byte with the committed report.json and report.md
# (KTD13: a report is a function of the raw data). Default: every run under
# docs/evidence/runs/. Exits 1 if any report differs or cannot be rebuilt.
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
go build -o "$tmp/drill" ./cmd/drill
[ $# -gt 0 ] || set -- docs/evidence/runs/*/
status=0
for d in "$@"; do
  d=${d%/}
  id=$(basename "$d")
  kind=${id%%-*}
  t=$tmp/$id
  mkdir -p "$t"
  cp "$d/timeline.json" "$d/attempts.jsonl" "$t/"
  [ ! -f "$d/alert-polls.jsonl" ] || cp "$d/alert-polls.jsonl" "$t/"
  rc=0
  "$tmp/drill" report "$kind" "$t" > "$t/rebuild.txt" 2>&1 || rc=$?
  if [ "$rc" != 0 ]; then
    echo "$id: rebuild exited $rc: $(cat "$t/rebuild.txt")"
    status=1
  elif cmp -s "$t/report.json" "$d/report.json" && cmp -s "$t/report.md" "$d/report.md"; then
    echo "$id: report.json and report.md identical to the rebuild"
  else
    echo "$id: DIFFERENT from the rebuild"
    status=1
  fi
done
exit "$status"
