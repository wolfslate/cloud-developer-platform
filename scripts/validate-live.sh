#!/bin/sh
# platform validate against the live stack (runs in dev): a manifest with a
# digest just pushed (must pass), the fixture's digest the registry lacks
# (image_not_found), an invalid and a policy fixture. Each command's exit
# status is printed on the line after its output.
set -u
ref=$(scripts/ko-build.sh records 2>/dev/null)
echo "pushed image: $ref"
m=$(mktemp --suffix=.yaml)
trap 'rm -f "$m"' EXIT
sed "s|^image: .*|image: registry:5000/ch/records@${ref#*@}|" tests/fixtures/manifests/valid/full.yaml > "$m"
check() { # LABEL FILE
  echo "\$ platform validate $1"
  rc=0
  platform validate "$2" 2>&1 || rc=$?
  echo "exit status: $rc"
}
check "<full.yaml with the pushed digest>" "$m"
check "tests/fixtures/manifests/valid/full.yaml  # digest not in the registry" tests/fixtures/manifests/valid/full.yaml
check tests/fixtures/manifests/invalid/unknown_field--nested.yaml tests/fixtures/manifests/invalid/unknown_field--nested.yaml
check tests/fixtures/manifests/policy/inline_secret--env-password.yaml tests/fixtures/manifests/policy/inline_secret--env-password.yaml
