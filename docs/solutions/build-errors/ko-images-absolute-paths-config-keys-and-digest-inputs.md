---
title: ko images use absolute tar paths, key build configs by main package, and change digest with KO_DATA_DATE_EPOCH
date: 2026-10-12
last_updated: 2026-10-12
category: build-errors
module: image builds (scripts/ko-build.sh, .ko.yaml, tests/e2e)
problem_type: build_error
component: development_workflow
symptoms:
  - "The build test pulled a ko image, looked for the tar entry ko-app/records, and failed with 'has no ko-app/records' although the binary was in the image"
  - "A second .ko.yaml entry for the same main package (planned for the records-drillbad variant) was silently ignored: the later entry won and no error was printed"
  - "The same commit gave a different digest from an ad-hoc ko build than from scripts/ko-build.sh, which looked like broken reproducibility"
root_cause: wrong_api
resolution_type: code_fix
severity: medium
retire_when: "ko changes any of these behaviors. Check with a ko upgrade: list an image's tar entries (crane export <ref> - | tar -t | grep ko-app), add two .ko.yaml builds for one main package and see whether ko errors, and build one commit with and without KO_DATA_DATE_EPOCH and compare digests"
tags: [ko, image-refs, repo-tag-digest, dirty-tree, vcs-modified, go-containerregistry, oci-image, tar, absolute-path, reproducible-builds, digest, ko-data-date-epoch, source-date-epoch, ko-yaml]
---

# ko images use absolute tar paths, key build configs by main package, and change digest with KO_DATA_DATE_EPOCH

## Problem

The platform builds service images with `ko` and later extracts them in the local node (plan KTD1, U6) and in tests. Three ko behaviors surprised M0 and will matter again in U6, U7 and the incident drill: the binary's tar entry is an absolute path, `.ko.yaml` can hold only one build per main package, and the image digest depends on `KO_DATA_DATE_EPOCH` as well as `SOURCE_DATE_EPOCH`.

## Symptoms

- `TestDrillbadBuildDiffersAndCarriesItsTag` failed with `... has no ko-app/records`. Listing the image showed the entry as `/ko-app/records`, next to relative entries such as `usr/share/zoneinfo/...` from the distroless base.
- With two `.ko.yaml` builds pointing at `./templates/go-records/cmd/records` (one for `records`, one for `records-drillbad` with `-tags drillbad`), ko built only one of them and gave no warning. The implementer checked this directly: the later entry silently wins.
- Ad-hoc builds during M0 gave digests that differed from the script's for the same commit, so "same commit, same digest" looked broken.

## What Didn't Work

- **Comparing `h.Name` with `ko-app/records`.** `mutate.Extract` returns ko's entry name as written, `/ko-app/records`, so an exact match on the relative name never hits.
- **Expressing the drill variant as a second `.ko.yaml` entry.** ko keys build configs by main package (import path), not by the `id` field, so the two entries collapse into one.
- **Setting only `SOURCE_DATE_EPOCH`.** The image builds reproducibly, but its digest differs from a build that also sets `KO_DATA_DATE_EPOCH`. ko applies that variable to its kodata layer even when the service has no `kodata` directory.

## Solution

1. Normalize tar entry names before matching or writing them. The build test does this (`tests/e2e/build_test.go`, in `buildInfo`):

   ```go
   // ko writes this entry with an absolute path.
   if strings.TrimLeft(path.Clean(h.Name), "/") != "ko-app/records" {
       continue
   }
   ```

   The U6 extractor must do the same before joining a name to the release root. With `os.Root`, an absolute name must be made relative first. Otherwise a correct ko image is rejected as escaping the root, or a naive `filepath.Join` puts it in the wrong place. The entrypoint in the image config is also absolute (`/ko-app/records`) and needs the same re-rooting.

2. Choose a build variant in the build script, not in `.ko.yaml`. `scripts/ko-build.sh` builds `records-drillbad` from the same package by adding `-tags=drillbad` to `GOFLAGS` and pushing to its own repo (`registry:5000/ch/records-drillbad`). `.ko.yaml` keeps one entry per main package, with a comment that says why.

3. Pin both timestamps, and compare digests only between builds made the same way. `scripts/ko-build.sh` sets both variables to the commit time:

   ```sh
   SOURCE_DATE_EPOCH=$(git log -1 --format=%ct)
   export SOURCE_DATE_EPOCH KO_DATA_DATE_EPOCH="$SOURCE_DATE_EPOCH"
   ```

   Checked on 2026-10-12 at `c1ea2c9` with `--push=false --tarball`: two builds with `KO_DATA_DATE_EPOCH` unset gave the same digest (`sha256:f81d8d6a…`), and a build with it set to the commit time gave a different one (`sha256:aaaddbae…`). Either setting is reproducible on its own; they are just not comparable with each other.

## Why This Works

ko builds image layers itself instead of using a Dockerfile, and it writes the binary's layer with the path it will have at runtime, `/ko-app/<name>`. go-containerregistry passes tar names through unchanged, so every consumer has to normalize them. ko resolves `.ko.yaml` builds by import path, because a build is selected by the package given on the command line. The kodata layer exists in every ko image, so its timestamps, which `KO_DATA_DATE_EPOCH` sets, are part of the digest whatever `SOURCE_DATE_EPOCH` says.

### Two more from the M2 review fix round

4. **ko prints the pushed reference as `repo:tag@sha256:…` when `--tags` is set.** `scripts/ko-build.sh` passes `--tags=<short sha>`, so its `--image-refs` output is `registry:5000/ch/records:<sha>@sha256:…`. On 4206ecc, `scripts/validate-live.sh` matched only `registry:5000/ch/records@sha256:*` and treated a successful build as a failure (exit 1). Fixed in 694922b: accept both forms (`repo@sha256:*` and `repo:*@sha256:*`). Anything that parses ko's output must allow the optional tag, or take the digest after `@`.
5. **A dirty working tree changes the image.** Go stamps `vcs.modified=true` into the binary's build info when the tree has uncommitted changes, so the binary bytes and the digest differ from a clean build of the same commit. `ko-build.sh` also tags the push `<sha>-dirty`. The evidence run on 4206ecc wrote its outputs into the repo while building, so its builds were `-dirty`, and the run was discarded. M1's ID8 comparison ran with an uncommitted plan edit in the tree and recorded it (`docs/evidence/m0/16-id8-drillbad-config-equivalence.txt`). Evidence runs write outside the repo and copy in afterwards, and the evidence header records `git status --porcelain` and the build tag.


- Every digest comparison (plan KTD6, the U2 build check, the incident drill's bad-revision check) goes through `scripts/ko-build.sh`, never a hand-typed `ko build`, from a clean tree. A tag ending `-dirty` means the digest is not the commit's.
- U6 extractor tests include a ko image entry with an absolute name (`/ko-app/<name>`) and assert that it lands at `<root>/ko-app/<name>`. They also keep the existing check that `../` escapes are rejected.
- U7's `platform build` for created services under `services/<id>/` must keep one `.ko.yaml` build per main package, or pass flags in the script. The `TestDrillbadBuildDiffersAndCarriesItsTag` check (the binary's build info carries `-tags=drillbad`, the plain one does not) catches a variant that silently collapsed.

## Related Issues

- `docs/evidence/m0.md`: the reproducible-digest and drillbad rows.
- Plan `docs/plans/2026-10-12-0436-feat-local-platform-lifecycle-plan.md`: KTD1 (extraction rules), KTD6 (ko builds), U6, U7.
