# 0003. The Helm chart is the deployment contract, rendered but not installed

Status: accepted (M2, U8). Decided by the team lead in KTD8; implementation choices by the implementer (plan ID46).

## Context

Kubernetes is the source doc's target, and the chart must stay the contract a cluster would use. No cluster can run in this release (B1).

## Decision

- `deploy/helm/records-service` renders a Deployment (image by digest, readiness probe, resources, non-root, read-only root filesystem, all capabilities dropped, RuntimeDefault seccomp, no service-account token), a Service and a ServiceAccount. Secrets are mounted by name (`secretName: <reference>`, file `value`) and never rendered.
- `values.schema.json` sets `additionalProperties: false`, so Helm itself refuses an unknown value.
- `internal/contracts.HelmValues` is the only mapping from manifest to values; the CLI and the tests use it.
- `platform deploy` runs `helm template` and then `kubeconform -strict` against Kubernetes 1.34.1 schemas vendored in `deploy/helm/schemas` from commit `817113f21a2643311cbc3e992bb44ffe1c416c54` of `yannh/kubernetes-json-schema` (`scripts/vendor-schemas.sh`). It checks `SHA256SUMS` first, so validation is offline and a changed schema fails. A render or schema failure exits 2 before the node is called. The SHA-256 of the rendered output goes into the release record.

## Consequences

Every deploy proves the chart renders and its objects are valid Kubernetes 1.34 objects. It does not prove they run: that is labelled "rendered and schema-validated; not installed (B1)" wherever it is reported.
