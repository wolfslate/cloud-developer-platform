---
title: Destroy deleted the shared base image because a release record referenced it; delete only what the platform provably created
date: 2026-10-12
category: security-issues
module: local node destroy (internal/node/destroy.go)
problem_type: security_issue
component: infrastructure
symptoms:
  - "After the M2 failure check and a destroy, the next ko build failed with MANIFEST_UNKNOWN for registry:5000/ch/base, the shared distroless base mirror"
  - "Destroy reported success; nothing flagged that it had deleted an image every build depends on"
  - "Earlier runs looked clean because every make target that runs make up re-mirrors the base, silently repairing the damage"
root_cause: missing_validation
resolution_type: code_fix
severity: high
tags: [destroy, teardown, cleanup, ownership, registry, shared-resource, data-loss, recurring, cross-track, delete-only-what-you-created]
---

# Destroy deleted the shared base image because a release record referenced it; delete only what the platform provably created

## Problem

`destroy` builds its step list from the service's release records. For registry images, it deleted every image any release had referenced, failed releases included. The M2 failure check deliberately deploys the shared base image (`registry:5000/ch/base@sha256:afa5c872…`) as its "bad image": the registry has it, but the node cannot run it, so the deploy ends `failed(image_pull)`. The destroy after it then deleted the base mirror that every `ko` build and every service depends on.

This is the fourth time across the workspace's tracks that cleanup has deleted something it did not create. KW hit it three times with names (`--force` targets, `.partial` staging; `KW/llm-evaluation-platform/docs/solutions/security-issues/delete-only-what-you-provably-created.md`, workspace-relative), and the workspace `CLAUDE.md` lists "Delete only what you provably created" as a cross-track rule. Here the claim was not a name but a reference: "my record points at it" was treated as "I own it".

## Symptoms

- The next `ko` build after a destroy failed with `MANIFEST_UNKNOWN` for the base (`docs/evidence/m2.md`, "Incident").
- The destroy itself exited 0; nothing in its output said a shared image was gone.
- Nothing showed up in ordinary runs. Each `make up` re-mirrors the base (`scripts/mirror-base.sh`), so the next target quietly put back what destroy had deleted. It surfaced only when a build ran after a destroy with no `make up` in between, during the M2 evidence work.

## What Didn't Work

- **"Delete what the record references."** A record names things it *uses*: the image it tried to run, a secret, a database. Using something is not creating it. The failure check's whole point is to reference something the service does not own.
- **Relying on later steps to notice.** The self-healing `make up` turned a destructive bug into an invisible one. A cleanup bug that another step repairs is still a bug; it just waits for the run order that skips the repair.
- **Treating failed releases as harmless.** A failed release is exactly where a record points at something unexpected (a wrong digest, someone else's image).

## Solution

Destroy deletes only what lies in the service's own namespace or carries the node's own marker. Everything else a record references is reported as `retained`, with the reason (plan ID47 amended, ID55):

- **Registry images:** only manifests in `ch/<service>` and `ch/<service>-drillbad`, the repositories `platform build` pushes to (`ownRepository` in `internal/node/destroy.go`). Any other image a release referenced gets the step state `retained`: "the image is not in the service's repository; left in place".
- **Release directories:** removed only when the marker the node wrote into the directory names that release.
- **Database objects:** dropped only when the node's own record says it created them.
- **Failures are never skipped:** a remove that fails is `failed-to-delete` with its error, and the destroy ends `destroy_incomplete`.

`TestDestroyKeepsImagesOutsideTheServiceRepositories` deploys a release naming `ch/base` and asserts that destroy never calls the registry for it and lists it as retained. It failed before the fix ("destroy touched the shared base image", `docs/evidence/m2/17-red-destroy-keeps-foreign-images.txt`) and passes after. In the M2 evidence run, the failure check deployed the base, the destroy left it in place, and the next `make up` found it `already present`.

## Why This Works

Ownership has to come from how the thing was created, not from how it is referred to. The platform pushes service images only into the service's repositories and creates release directories with a marker naming the release. It creates databases through its own recorded step. Those are facts the platform made true itself, so they can stand as proof. A reference in a record is just input, and the failure check proves that input can name anything.

## Prevention

- **Gap still open: a namespace is still a name.** The service ID pattern (`^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`, `internal/contracts/manifest.go`) accepts `base` and `records-drillbad`.
  - A service named `base` would own `ch/base`, the shared mirror.
  - A service named `records-drillbad` would own `ch/records-drillbad`, which holds the `records` service's drill images.
  - Either would make destroy delete what it never built. Reserve those names in validation, and refuse a service ID that equals another service's `<id>-drillbad`, or record which digests `platform build` pushed for the service and delete only those. Raised to the M2 review on 2026-10-12.
- Every new cleanup path in this repo states its ownership proof before it deletes anything:
  - restore-target removal (U13): only the `restore-db` it started and `records-restore`;
  - `make purge-backups`: only the labelled external backup volume;
  - registry garbage collection, if ever added;
  - fresh-clone and negative-control teardown: their own compose project only.
- A test for each such path plants a foreign object the record or the name would point at, and asserts that the path leaves it alone and reports it as retained.
- Run evidence in an order that does not self-heal: build after destroy, with no `up` in between. A cleanup bug that the next setup step repairs shows only then.
- Read the KW doc above before writing any cleanup, `--force` or "remove leftovers" path; it covers the name-based forms of the same mistake.

## Related Issues

- KW: `KW/llm-evaluation-platform/docs/solutions/security-issues/delete-only-what-you-provably-created.md` (three earlier instances, name-based), workspace-relative.
- Workspace `CLAUDE.md`, "Cross-track rules": "Delete only what you provably created."
- This repo: `docs/evidence/m2.md` "Incident", plan ID47 and ID55, `docs/runbooks/teardown.md`.
