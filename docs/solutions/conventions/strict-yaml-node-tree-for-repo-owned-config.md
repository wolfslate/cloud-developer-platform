---
title: Read repo-owned YAML as a strict node tree so YAML 1.1 and 1.2 parsers cannot disagree about it
date: 2026-10-12
category: conventions
module: contracts (internal/contracts/manifest.go) and later YAML readers
problem_type: convention
component: data_model
severity: medium
applies_when:
  - "Go code reads a YAML file this repo defines: the service manifest today; drill configs (drills/*/config.yaml) from M3"
  - "The same YAML may also be read by another tool or language (Helm, a Python script, a reviewer's yq)"
tags: [yaml, yaml-1.1, yaml-1.2, implicit-typing, aliases, merge-keys, duplicate-keys, go-yaml, manifest, untrusted-input]
---

# Read repo-owned YAML as a strict node tree so YAML 1.1 and 1.2 parsers cannot disagree about it

## Context

The service manifest is YAML written by a developer and read by `platform validate`, the node (which re-validates every deploy, KTD1) and the Helm values mapping. YAML 1.1 parsers (PyYAML, older yq) and YAML 1.2 parsers (go-yaml v3) read the same unquoted scalar differently. `on`, `yes`, `off` and `no` are booleans in 1.1 and strings in 1.2, sexagesimal and octal-looking numbers differ, and timestamps resolve differently. Aliases, merge keys and duplicate keys can each make one file mean two things depending on the reader. DC hit the timestamp and boolean drift between a Java YAML 1.2 parser and PyYAML, and moved its fixtures to JSON (`DC/streaming-reference-platform/docs/plans/2026-10-12-0436-feat-streaming-reference-platform-plan.md`, KTD32, workspace-relative).

## Guidance

Keep YAML for files people edit, but accept only the subset on which every parser agrees. M1's manifest parser does this (`internal/contracts/manifest.go`; rules and codes in `docs/decisions/0001-service-manifest-v1.md`):

1. Parse into a `yaml.Node` tree (`go.yaml.in/yaml/v3`), not straight into a struct.
2. Refuse alias nodes, `<<` merge keys and custom (`!`) tags (`unsupported_yaml`), and refuse more than one document.
3. Walk the tree against the Go type. Every key must be a known field (`unknown_field`) and appear once (`duplicate_key`).
4. Check each scalar's resolved tag against the field's type (`invalid_type`). A string field must be `!!str`, so `port: "8080"` and `DEBUG: true` both fail instead of being silently converted.
5. Decode into the struct only after the walk finds no problems. Error messages name the path and line and never echo a value.

Any new repo-owned YAML that Go reads goes through the same walker, starting with the drill configs. Do not use a plain `yaml.Unmarshal`, or a `KnownFields(true)` decode alone, which accepts aliases and implicit types and cannot report an unknown field's path (plan ID22). Where a file is machine-written and never hand-edited, JSON with the canonical-JSON rules is simpler, as DC chose.

## Why This Matters

A lenient decode in one reader and a different YAML version in another means a manifest can validate here and deploy something else elsewhere. Examples: a value that looked like a string arrives as a boolean, or a duplicate key keeps the first value in one parser and the last in another. Validation exists to stop exactly that, so it has to reject the ambiguous file, not interpret it. Rejecting implicit typing also keeps the manifest-to-Helm mapping one-to-one (plan ID22).

## When to Apply

- A Go reader for a new YAML file the repo defines (drill configs, any future service template file).
- A tool outside Go reads a file Go also reads (a Python report helper, `yq` in a script): the strict subset is what keeps them agreeing.
- Third-party YAML formats the repo only writes or passes through (compose, Prometheus rules, Helm templates) are out of scope. Their own tools define them and are checked with `docker compose config`, `promtool` and `helm template` plus `kubeconform`.

## Examples

Rejected by the manifest parser, each with its code (fixtures under `tests/fixtures/manifests/invalid/`):

```yaml
port: "8080"            # invalid_type: port must be an integer
env:
  DEBUG: true           # invalid_type: env values must be strings
resources: *limits      # unsupported_yaml: alias (fixture unsupported_yaml--alias.yaml)
```

## Related

- `docs/decisions/0001-service-manifest-v1.md`, "Parsing untrusted YAML".
- Plan `docs/plans/2026-10-12-0436-feat-local-platform-lifecycle-plan.md`, ID22 and KTD1 (the node re-validates).
- DC's JSON-not-YAML decision: `DC/streaming-reference-platform/docs/plans/2026-10-12-0436-feat-streaming-reference-platform-plan.md` KTD32 (workspace-relative).
