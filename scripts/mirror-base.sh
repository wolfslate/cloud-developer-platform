#!/bin/sh
# Copies the pinned distroless base into the local registry once, at the same
# index digest .ko.yaml names, so builds and pulls stay local. Runs in dev.
set -eu

dest=$(sed -n 's/^defaultBaseImage: //p' .ko.yaml)
digest=${dest#*@}
case $digest in sha256:????????????????????????????????????????????????????????????????) ;; *)
  echo "mirror-base: .ko.yaml defaultBaseImage '$dest' is not pinned by digest" >&2; exit 1 ;;
esac
repo=${dest%@*}

if crane digest --insecure "$dest" >/dev/null 2>&1; then
  echo "mirror-base: $dest already present"
else
  crane copy --insecure "gcr.io/distroless/static-debian12@$digest" "$repo:static-debian12-nonroot"
fi
got=$(crane digest --insecure "$dest")
[ "$got" = "$digest" ] || { echo "mirror-base: registry has $got, want $digest" >&2; exit 1; }
echo "mirror-base: $dest"
