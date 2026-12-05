# 0001. Service manifest, contract platform.ch/v1

Status: accepted (M1, U3). Decided by the implementer (autonomous) within plan KTD9 and U3; the plan's Implementation Decisions (ID22-ID25) point here.

## Context

The manifest is the only input a developer writes to deploy a service. The source doc requires the contract version, service ID, image digest, port, readiness path, resources, configuration references, secret references and telemetry settings. Unknown fields and unresolvable references must fail before any deploy, and secrets appear only as references (R3-R6).

## Decision

### Shape

```yaml
contractVersion: platform.ch/v1          # required, exactly this value
serviceId: records                       # required, lower-case DNS label, at most 40 characters
image: registry:5000/ch/records@sha256:<64 hex>   # required, digest only, no tag
port: 8080                               # required, integer 1024-65535 (the Helm containerPort)
readinessPath: /readyz                   # required, absolute HTTP path
resources:                               # required, both lists, both quantities
  requests: {cpu: 100m, memory: 64Mi}
  limits: {cpu: 500m, memory: 256Mi}
env:                                     # optional, configuration: NAME -> string
  LOG_LEVEL: info
secretRefs:                              # optional, NAME -> secret://<name>
  DATABASE_PASSWORD_FILE: secret://records-db-app
telemetry:                               # required
  metricsPath: /metrics
```

- `env` holds non-secret configuration ("configuration references" in the source doc) as literal strings. The platform sets `LISTEN_ADDR`, `ADMIN_ADDR`, `DATABASE_USER`, `DATABASE_HOST`, `DATABASE_PORT`, `DATABASE_NAME`, `GOMEMLIMIT` and `GOMAXPROCS` itself; a manifest that sets one is refused (`reserved_env_name`). The database endpoint comes from the service's database target on the node, so no manifest can point a release at another server (plan ID87).
- `secretRefs` maps an environment variable to a secret. At start the node writes the secret's current value to a file under the release directory and sets the variable to that file's path (KTD9 step 5). Names ending in `_FILE` say so; the contract does not require the suffix.
- Quantities follow Kubernetes: CPU in millicores (`500m`) or cores with up to three decimals (`0.5`), memory in bytes or `Ki`/`Mi`/`Gi`. A request may not exceed its limit.
- `internal/contracts` is authoritative. `internal/contracts/schema/service-manifest.v1.json` publishes the shape for editors, and a test keeps its fields and required set equal to the Go types.

### Parsing untrusted YAML

The manifest is read as a YAML node tree and compared with the Go types before it is decoded:

- at most 64 KiB and exactly one YAML document;
- no aliases, merge keys (`<<`), explicit tags (`!!int "8080"`, `!!binary`) or tags outside the YAML core set, including `%TAG` directives (anchors alone are harmless and ignored);
- every key is a plain string scalar: never an alias, a merge key or a tagged key (`unsupported_yaml`);
- every key must be a field (`unknown_field`) and appear once (`duplicate_key`); required fields must be present (`missing_field`);
- scalars must have the YAML type the field needs (`invalid_type`): strings must be strings (`port: "8080"` and `DEBUG: true` both fail), and integers must be plain decimal digits, so YAML 1.1 forms such as `017620` (octal) or `0x1F90` cannot turn into 8080 silently.

Messages name the field path and the rule and never repeat a value, since a wrongly placed value may be a credential; the YAML parser's and the resolvers' own error text is never shown (it can quote values). `TestNoProblemEchoesAValue` plants a canary in every field. A key's own text is part of a problem's path (an unknown field `replicas` is reported at `replicas`), since the path is how the field is found; it is the one manifest-derived text that appears. Printed problems escape every control, format and separator character in the path, message and hint, so a hostile key cannot move the cursor or forge an output line. Go RE2 is the authority for every pattern; the JSON Schema copies them.

### Codes

Each problem has a stable code, a field path (`resources.limits.cpu`, `env.DB_PASSWORD`), a line, a message and a hint. Fixtures under `tests/fixtures/manifests/{invalid,policy}/` are named `<code>--<case>.yaml`, and a table test covers every file.

| Stage | Codes |
|---|---|
| Parse and schema | `manifest_too_large`, `parse_error`, `unsupported_yaml`, `unknown_field`, `duplicate_key`, `missing_field`, `invalid_type` |
| Contract and policy | `unsupported_contract_version`, `invalid_service_id`, `missing_image_digest`, `image_tag_not_allowed`, `invalid_image`, `invalid_image_digest`, `invalid_port`, `invalid_readiness_path`, `invalid_metrics_path`, `invalid_quantity`, `request_above_limit`, `invalid_env_name`, `env_conflict`, `inline_secret`, `invalid_secret_ref` |
| References | `image_not_found`, `secret_not_found`, `registry_unreachable`, `node_unreachable` |

`inline_secret` fires when an `env` name looks like a credential (password, secret, token, API key, credential, private key), when a value carries URL credentials or a PEM block, or when a `secret://` reference sits in `env`.

### References

References are checked only after the manifest passes every other check, so a manifest that fails on its own causes no call outside the process. That is the M1 meaning of "no deployment is attempted"; from U7 on, `deploy` runs the same validation before it contacts the node.

- Image: a registry `HEAD` of the manifest by digest (`go-containerregistry`, plain HTTP for the compose registry). 404 is `image_not_found`; anything else is `registry_unreachable`.
- Secrets: `GET <node>/v1/secrets/<name>` with `Authorization: Bearer <node admin token>` from `ops-secrets`. 200 means it exists (the body may carry its version, never its value), 404 is `secret_not_found`, anything else or no answer is `node_unreachable`. U6 implements this endpoint on the node.

An unreachable registry or node is a failure, never a pass. `platform validate` exits 0 with one success line, 2 for an invalid manifest, and 3 when a reference could not be checked.

### Release record and backup manifest

`internal/contracts/record.go` defines the release record (the source doc's deployment record: environment, service ID, manifest hash, image digest, release ID, previous release, phase, timestamps, plus kind, source, rendered Helm hash, configuration revision and secret versions from KTD2-KTD4) and the backup manifest (KTD14). U6 and U13 write them.

## Consequences

- Every manifest field is explicit, so U8 maps it to Helm values with one function and no defaults hidden in templates.
- A new field needs a contract version or an additive change recorded here, plus a fixture.
- Until U6 exists, `platform validate` against the live stack ends in `node_unreachable` (exit 3) for any manifest with `secretRefs`, which is the intended behavior.
