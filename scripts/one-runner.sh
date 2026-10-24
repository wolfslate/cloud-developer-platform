#!/bin/sh
# Refuses to start a demo, drill or clean while another run of this repo's
# stack is in progress (KTD5, R28): a running one-off dev container of the
# project is another driver. The node's lease is the second guard.
set -eu
project=${COMPOSE_PROJECT_NAME:-ch-cloud-developer-platform}
running=$(docker ps -q --filter "label=com.docker.compose.project=$project" \
  --filter "label=com.docker.compose.service=dev" --filter "label=com.docker.compose.oneoff=True")
if [ -n "$running" ]; then
  echo "one-runner: another run of $project is in progress (dev containers: $(echo $running)); wait for it to finish" >&2
  exit 1
fi
