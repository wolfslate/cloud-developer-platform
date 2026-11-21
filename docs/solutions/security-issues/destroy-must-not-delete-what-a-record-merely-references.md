---
title: Destroy deleted the shared base image because a release record referenced it; delete only what the platform provably created
date: 2026-10-12
last_updated: 2026-10-12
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
- **Ownership by namespace (the first fix, 6c09881).** Deleting only images in `ch/<service>` and `ch/<service>-drillbad` still trusted a name. The service ID pattern accepted `base` and `records-drillbad`. A service called `base` would have owned the shared mirror, and a service called `records-drillbad` would have owned the records service's drill repository. A digest that `ko-build.sh` pushed into `ch/records` by hand, or one a second service also deploys, also sat inside the namespace without being this service's build. The M2 review accepted the incident fix but required ownership by record (ID61).

## Solution

Destroy deletes only what the platform recorded creating for this service. Everything else a record references is reported as `retained`, with the reason (plan ID47, ID55, ID60, ID61, ID64):

- **Registry images: ownership by recorded build digest (ID61).** After a successful push, `platform build` registers `{digest, repository, variant}` with the node (`POST /v1/services/{id}/images`, admin token plus the run's lease). The repository must be the service's own. The node saves the record before it answers. Destroy plans a registry deletion only for recorded digests. Every other referenced digest is `retained`, "not built by platform build for this service". Before deleting a recorded digest, destroy also checks that no other stored service references it; if one does, it is `retained`, "still referenced by <service> (…)". Deletes go only to `registry:5000` (ID62).
- **Names that could collide are refused.** `base` and every `*-drillbad` service ID are reserved (`contracts.ReservedServiceID` in `internal/contracts/manifest.go`). The node's `NODE_SERVICES` also refuses an ID that is another service's, or that names another service's drill repository.
- **Release directories:** removed only when the marker the node wrote into the directory names that release.
- **Database objects:** the node records each role and database before its `CREATE`, and drops only recorded objects. Objects of the service that exist without a record are reported as `retained` with their names, never `removed` (ID64).
- **Demos and drills touch only services they created (ID60).** They refuse a service the node already knows. Before destroying, they require every release to carry their own run ID.
- **Failures are never skipped:** a remove that fails is `failed-to-delete` with its error, and the destroy ends `destroy_incomplete`.

Tests in `internal/node/destroy_test.go`:
- `TestDestroyKeepsImagesOutsideTheServiceRepositories` failed before the first fix ("destroy touched the shared base image", `docs/evidence/m2/17-red-destroy-keeps-foreign-images.txt`).
- `TestDestroyDeletesOnlyRecordedImagesNoOtherServiceUses` deploys four images: the recorded build, a digest `ko-build.sh` pushed under `ch/records` that was never recorded, the shared base, and a recorded digest that `records-restore` also uses. It asserts that only the recorded build is deleted and that the other three are retained, each with its reason.

The M2 review accepted the result at 86b0fa5 (evidence `docs/evidence/m2.md`, `m2-fixes/`).

### Recurrence in M3: a marker that named the service, not the run (ID86)

The M3 review found the same mistake one level up, in the drills' cleanup. Each drill creates its own copy of the service with `platform create` (`services/records`), and removes it at the end. The marker the drill checked before removing held only the service ID. Every `platform create` writes that same marker, so any copy, including one a person or another run had created, passed the check. The cleanup was also set up before the drill's refusal checks. A drill that refused to start, because the node already knew `records`, could still remove a `services/records` it had never created.

Fix (`internal/drill`, `Env.Begin` / `Session.Close`):
- `platform create` writes `.platform-created` as `<svc> run=<PLATFORM_RUN_ID>` (`run=-` outside a run).
- `Begin` refuses before it creates anything: the node must not know any owned service, both before and under the lease, and `services/<svc>` must not exist. It gives the lease back on any refusal.
- `Close` removes the copy only if this run's create succeeded and the marker names this run. It reports a refused or failed removal instead of swallowing it.
- `make demo` and `make interrupted-destroy` compare the full marker.
- Tests: `TestBeginNeverTouchesAServiceCopyItDidNotCreate` (another run's marker, no marker, the node already knowing either service) and `TestCloseRemovesOnlyThisRunsCopy`.

The lesson for this repo: a marker is proof only if it names the creator, here the run. A marker that names the kind of thing (the service) is just another name. Cleanup is armed only after the refusals pass, and only for what this run then created.

## Why This Works

Ownership has to come from how the thing was created, not from how it is referred to or where it sits. The node records each image `platform build` pushed for the service, each release directory it marked and each database object it was about to create. It writes the record before the thing exists or before it answers. Those are facts the platform made true itself, so they can stand as proof. A reference in a release record is just input, and the failure check proves that input can name anything. A repository or service name is also just input, and reserved names only close the collisions known so far. The recorded digest is what makes the delete safe.

## Prevention

- Markers must name the creator (the run ID), not the kind of thing created, and cleanup is armed only after the refusal checks pass (M3, ID86).
- Name-based ownership is the wrong tool even after narrowing it: the first fix (namespace only) was still unsafe for reserved-looking IDs and hand-pushed digests. Start every new cleanup from "what did we record creating?", never from "what is in our namespace?".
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
