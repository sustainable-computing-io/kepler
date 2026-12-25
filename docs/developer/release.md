# Kepler Release Workflow

This document describes the release workflow for Kepler.

## Notes

- The release is automatically triggered by a tag push
- Container images are stored in Quay.io
- The workflow is fully automated through GitHub Actions
- After the GitHub release is created, the [Bump kepler-doc](../../.github/workflows/bump-kepler-doc.yaml) workflow opens a PR in [kepler-doc](https://github.com/sustainable-computing-io/kepler-doc) that moves its `kepler` submodule to the new tag. It is skipped for patches on an older minor, and can be re-run manually from the Actions tab.
- The docs bump uses a GitHub App installed on `kepler-doc` with read and write access to contents and pull requests. Its client ID goes in the `KEPLER_DOC_APP_CLIENT_ID` repository variable and its private key in the `KEPLER_DOC_APP_PRIVATE_KEY` secret.

## Release tags

The release workflow rejects a version tag unless its commit is on `main`.
Maintainers must also configure an active GitHub tag ruleset for `v*` that
restricts tag creation, updates, and deletion to release maintainers. GitHub
loads a tag-triggered workflow from the tagged commit, so the workflow check
cannot replace the tag ruleset.

## Archive signatures

The release workflow signs the final binary and Helm chart archives with
Sigstore Cosign. Each archive has a matching `.sigstore.json` bundle. The
signing job verifies both bundles. The release job verifies them again after
it downloads the signed artifacts. A failed check stops release publication.

## Registry signatures

The build records the digest of the published multi-architecture image index
and the digest of the OCI Helm chart. The signing job signs and verifies both
digests with keyless Cosign.
The release job verifies the signatures again before it publishes the GitHub
Release. Users verify both registry digests and pin the image digest when they
install the chart.

## Release SBOMs

Syft generates SPDX software bills of materials (SBOMs) from the release
binary and each Linux image manifest in the published image index. The
GitHub Release includes the binary SBOM and its Cosign bundle. Quay stores
a signed SPDX attestation for each platform image digest.

## Release Process Overview

![Release Workflow](assets/release.png)

## After Publishing a Release

Once the release workflow succeeds and both the Helm chart archive and container
image are published, open a follow-up PR to `main`:

1. Update the default `BASELINE_VERSION` in
   [`hack/test-helm.sh`](../../hack/test-helm.sh) to the new release version,
   without the leading `v`.
2. Update the script's `--help` default and the baseline version documented in
   [Helm Validation](e2e-testing.md#helm-validation).
3. Follow that guide to verify both upgrade modes.
