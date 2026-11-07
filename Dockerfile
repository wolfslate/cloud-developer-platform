# syntax=docker/dockerfile:1
# Base images are pinned by digest; the human-readable tag sits next to each one.
# Tool versions are the ARG lines below; tests/toolchain reads them from here.
# Host and tool binaries are linux/amd64 only.

# golang:1.27.2-trixie
FROM golang:1.27.2-trixie@sha256:e58d6f83b3416618d8bcac2b3dde1b7f7e3c4a77d25e88637f8bbae81536c48d AS go
# prom/prometheus:v3.15.0 (also the source of promtool)
FROM prom/prometheus:v3.15.0@sha256:efd719c99d83b060d9daefdcf00360461adf279f45ef5391f8d111892118753e AS prometheus-base
# registry:3.1.2 (CNCF Distribution)
FROM registry:3.1.2@sha256:ddf754342cfc8acc51a56d5d0ab6af06826461864460636d8bd5c546dab2a7b8 AS registry-base
# debian:trixie-slim (the node's base: a shell and cat for check-compose)
FROM debian:trixie-slim@sha256:a29215f6a35e51e22adffa17f89e9d2ef06214e64a2bad10d765c46aea49f11f AS node-base
# postgres:17.11-trixie
FROM postgres:17.11-trixie@sha256:2d2b8998d31037bf721cfdf764d76ba74171b4fab3431b7f72c27c56ddbdf9e3 AS postgres-base
# grafana/grafana:13.2.3
FROM grafana/grafana:13.2.3@sha256:b28bae15e219c998fb0e0424ed724930cc61b1f61fb404d47c862f9a23f9e572 AS grafana-base

# secrets-init runs this binary from the dev image without the repo mount.
FROM go AS secretsinit-build
WORKDIR /src
COPY go.* ./
COPY cmd/secretsinit ./cmd/secretsinit
COPY internal/scram ./internal/scram
RUN CGO_ENABLED=0 GOTOOLCHAIN=local go build -trimpath -o /out/secretsinit ./cmd/secretsinit

FROM go AS dev
ARG GO_VERSION=1.27.2
ARG KO_VERSION=0.19.1
ARG KO_SHA256=635ac6ea3fd376c935fee597fbb29ab2c2449f49ef1655085fe3aa9c25fed7a5
ARG GGCR_VERSION=0.22.1
ARG GGCR_SHA256=0ab7a1d6932a213aed964ce97666c3077fe691c8606413674a8b3e0b9ec4cda0
ARG HELM_VERSION=4.3.0
ARG HELM_SHA256=86584a54def73570558f66f5111cc53dfed56689637ae32c1201205d494f54fb
ARG KUBECONFORM_VERSION=0.8.0
ARG KUBECONFORM_SHA256=9bc2bffbf71f261128533edaf912153948b7ff238f9a531ae6d34466ec287883
ARG GOLANGCI_LINT_VERSION=2.14.0
ARG GOLANGCI_LINT_SHA256=ab90aeb7b066f92a33415b638a50fe5344bbb75a0d32ad30cc248d88f81032ab
ARG ACTIONLINT_VERSION=1.7.12
ARG ACTIONLINT_SHA256=8aca8db96f1b94770f1b0d72b6dddcb1ebb8123cb3712530b08cc387b349a3d8
ARG PROMETHEUS_VERSION=3.15.0
# Debian trixie's client matches the PostgreSQL 17 server, so no extra apt repository.
ARG PG_CLIENT_VERSION=17.11-0+deb13u1
ARG UID=1000
ARG GID=1000

RUN apt-get update \
    && apt-get install -y --no-install-recommends postgresql-client-17="${PG_CLIENT_VERSION}" \
    && rm -rf /var/lib/apt/lists/*

# fetch URL SHA256 FILE...: download one release tarball, check it, and put
# the named members on PATH.
RUN set -eu; \
    fetch() { \
      url=$1 sum=$2; shift 2; \
      curl -fsSL --retry 3 -o /tmp/t.tgz "$url"; \
      echo "$sum  /tmp/t.tgz" | sha256sum -c -; \
      tar -xzf /tmp/t.tgz -C /usr/local/bin --no-same-owner --strip-components="$STRIP" "$@"; \
      rm /tmp/t.tgz; \
    }; \
    gh=https://github.com; \
    STRIP=0 fetch "$gh/ko-build/ko/releases/download/v${KO_VERSION}/ko_${KO_VERSION}_Linux_x86_64.tar.gz" "$KO_SHA256" ko; \
    STRIP=0 fetch "$gh/google/go-containerregistry/releases/download/v${GGCR_VERSION}/go-containerregistry_Linux_x86_64.tar.gz" "$GGCR_SHA256" crane; \
    STRIP=1 fetch "https://get.helm.sh/helm-v${HELM_VERSION}-linux-amd64.tar.gz" "$HELM_SHA256" linux-amd64/helm; \
    STRIP=0 fetch "$gh/yannh/kubeconform/releases/download/v${KUBECONFORM_VERSION}/kubeconform-linux-amd64.tar.gz" "$KUBECONFORM_SHA256" kubeconform; \
    STRIP=1 fetch "$gh/golangci/golangci-lint/releases/download/v${GOLANGCI_LINT_VERSION}/golangci-lint-${GOLANGCI_LINT_VERSION}-linux-amd64.tar.gz" "$GOLANGCI_LINT_SHA256" "golangci-lint-${GOLANGCI_LINT_VERSION}-linux-amd64/golangci-lint"; \
    STRIP=0 fetch "$gh/rhysd/actionlint/releases/download/v${ACTIONLINT_VERSION}/actionlint_${ACTIONLINT_VERSION}_linux_amd64.tar.gz" "$ACTIONLINT_SHA256" actionlint
COPY --from=prometheus-base /bin/promtool /usr/local/bin/promtool
COPY --from=secretsinit-build /out/secretsinit /usr/local/bin/secretsinit

# `platform` inside dev builds the CLI from the bind-mounted repo, so it is
# always the working tree's version.
RUN printf '%s\n' '#!/bin/sh' 'set -e' \
      'go build -C /workspace -o /tmp/platform ./cmd/platform' \
      'exec /tmp/platform "$@"' > /usr/local/bin/platform \
    && chmod 0755 /usr/local/bin/platform

# Pre-create every named-volume mount path owned by the host user, so fresh
# volumes initialize writable for `user: UID:GID`. The secret directories are
# 0750: only the owner and the group (which postgres joins) can list them.
RUN groupadd --gid "${GID}" dev \
    && useradd --uid "${UID}" --gid "${GID}" --home-dir /home/dev --create-home dev \
    && mkdir -p /home/dev/go/pkg/mod /home/dev/.cache /workspace /backups \
         /secrets/bootstrap /secrets/node /secrets/ops \
    && chown -R "${UID}:${GID}" /home/dev /workspace /secrets /backups \
    && chmod 0750 /secrets/bootstrap /secrets/node /secrets/ops

ENV HOME=/home/dev \
    GOPATH=/home/dev/go \
    GOMODCACHE=/home/dev/go/pkg/mod \
    GOCACHE=/home/dev/.cache/go-build \
    GOLANGCI_LINT_CACHE=/home/dev/.cache/golangci-lint \
    GOTOOLCHAIN=local \
    PATH=/home/dev/go/bin:/usr/local/go/bin:/usr/local/bin:/usr/local/sbin:/usr/sbin:/usr/bin:/sbin:/bin

USER ${UID}:${GID}
WORKDIR /workspace

# Registry and Prometheus run as the host user; their data directories are
# re-owned so a fresh named volume initializes writable for that user.
FROM registry-base AS registry
ARG UID=1000
ARG GID=1000
RUN mkdir -p /var/lib/registry && chown "${UID}:${GID}" /var/lib/registry

FROM prometheus-base AS prometheus
ARG UID=1000
ARG GID=1000
USER root
RUN chown "${UID}:${GID}" /prometheus
# Scrape targets and the alert rules (plan U11), unit-tested with promtool.
COPY --chmod=0644 observability/prometheus/prometheus.yml /etc/prometheus/prometheus.yml
COPY --chmod=0644 observability/prometheus/rules/records.yml /etc/prometheus/rules/records.yml
USER ${UID}:${GID}

# Grafana with its data source and the record service dashboard provisioned;
# it keeps the image's own grafana user (uid 472).
FROM grafana-base AS grafana
# check-compose keys Grafana's memory waiver to this base image (ID70).
LABEL jobs.base-image="grafana/grafana:13.2.3@sha256:b28bae15e219c998fb0e0424ed724930cc61b1f61fb404d47c862f9a23f9e572"
COPY --chmod=0755 observability/grafana/provisioning/datasources/ /etc/grafana/provisioning/datasources/
COPY --chmod=0755 observability/grafana/provisioning/dashboards/ /etc/grafana/provisioning/dashboards/
COPY --chmod=0755 observability/grafana/dashboards/ /var/lib/grafana-dashboards/

# The local node: one static Go binary. It runs release binaries (static, by
# KTD1) from its state volume as its own user.
FROM go AS node-build
WORKDIR /src
COPY go.* ./
RUN --mount=type=cache,target=/root/go/pkg/mod GOTOOLCHAIN=local go mod download
COPY cmd/node ./cmd/node
COPY internal ./internal
RUN --mount=type=cache,target=/root/go/pkg/mod CGO_ENABLED=0 GOTOOLCHAIN=local go build -trimpath -o /out/node ./cmd/node

FROM node-base AS node
ARG UID=1000
ARG GID=1000
COPY --from=node-build /out/node /usr/local/bin/node
RUN mkdir -p /var/lib/node /secrets/bootstrap /secrets/node /secrets/ops \
    && chown -R "${UID}:${GID}" /var/lib/node /secrets \
    && chmod 0750 /var/lib/node /secrets/bootstrap /secrets/node /secrets/ops
USER ${UID}:${GID}
ENTRYPOINT ["/usr/local/bin/node"]

# The restore drill's target: the same PostgreSQL, without the live
# server's init script (the node sets up roles there, KTD14 step 6).
FROM postgres-base AS restore-db

# The synthetic client (plan U10, KTD11). debian-slim, like the node, so
# check-compose can read its memory.events with cat.
FROM go AS loadgen-build
WORKDIR /src
COPY go.* ./
RUN --mount=type=cache,target=/root/go/pkg/mod GOTOOLCHAIN=local go mod download
COPY cmd/loadgen ./cmd/loadgen
COPY internal ./internal
RUN --mount=type=cache,target=/root/go/pkg/mod CGO_ENABLED=0 GOTOOLCHAIN=local go build -trimpath -o /out/loadgen ./cmd/loadgen

FROM node-base AS loadgen
ARG UID=1000
ARG GID=1000
COPY --from=loadgen-build /out/loadgen /usr/local/bin/loadgen
RUN mkdir -p /runs && chown "${UID}:${GID}" /runs && chmod 0750 /runs
USER ${UID}:${GID}
ENTRYPOINT ["/usr/local/bin/loadgen"]

# Only `dev` gets the repo bind mount, so the init script is baked in.
FROM postgres-base AS postgres
COPY --chmod=0755 deploy/compose/postgres-init/ /docker-entrypoint-initdb.d/
