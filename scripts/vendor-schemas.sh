#!/bin/sh
# Fetches the Kubernetes JSON schemas the Helm check validates against, once,
# from a pinned commit of yannh/kubernetes-json-schema, and writes their
# checksums. Validation reads only the vendored copies (plan KTD8), so it
# works offline; a changed file fails the checksum check. Runs in dev.
set -eu

commit=817113f21a2643311cbc3e992bb44ffe1c416c54
version=v1.34.1-standalone-strict
kinds="deployment-apps-v1 service-v1 serviceaccount-v1"
dest=deploy/helm/schemas/$version

mkdir -p "$dest"
for kind in $kinds; do
  curl -fsSL --retry 3 -o "$dest/$kind.json" \
    "https://raw.githubusercontent.com/yannh/kubernetes-json-schema/$commit/$version/$kind.json"
done
(cd deploy/helm/schemas && find "$version" -name '*.json' | sort | xargs sha256sum > SHA256SUMS)
echo "vendor-schemas: $(wc -l < deploy/helm/schemas/SHA256SUMS) schemas from commit $commit"
