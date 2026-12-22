Release procedure
=================

This document describes how to release a new version of CKE.

## Versioning

CKE uses the MAJOR.MINOR.PATCH versioning scheme.
The MAJOR and MINOR versions match those of Kubernetes.
The PATCH version is incremented with each CKE update.

## Release a new version

1. Choose the base branch.
   - Use `main` in most cases.
   - To release a patch version for an older minor version of CKE,
     use the `release-X.Y` branch. Make sure all necessary backport
     pull requests have been merged into the branch.
2. Update the [VERSION](VERSION) file with a new version
   without the `v` prefix.
3. Create a pull request against the base branch.
4. When releasing `X.Y.0` or its release candidate,
   manually run the [Sonobuoy workflow](.github/workflows/sonobuoy.yaml)
   and make sure the tests pass.
5. Merge the pull request.

The [release workflow](.github/workflows/release-images.yaml)
automatically runs [Sonobuoy](./sonobuoy) tests, publishes container
images to [ghcr.io](https://github.com/cybozu-go/cke/pkgs/container/cke),
creates a Git tag, and creates a GitHub release with generated release notes.

For a stable release, both `X.Y.Z` and `X.Y` image tags are published. 
For a pre-release, only the full version tag is published.

The Sonobuoy test results are attached to the GitHub release
and can be submitted to [cncf/k8s-conformance](https://github.com/cncf/k8s-conformance).

**Do not manually create Git tags or GitHub releases.**

Wait until the previous release has completed before updating VERSION again.

If the release workflow fails, re-run it after resolving the cause. 
If a Git tag exists without a GitHub release, manual recovery is required.

See [GitHub Releases](https://github.com/cybozu-go/cke/releases) for the release history.

## Maintain Docker Compose

After releasing a new version of CKE, update the CKE image tag
in [docker-compose.yml](example/docker-compose.yml) if necessary.
