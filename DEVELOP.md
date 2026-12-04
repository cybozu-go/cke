How to develop CKE
==================

## Go environment

Use the Go version specified in [`go.mod`](go.mod).

## Starting development for a new Kubernetes minor release

Each CKE release corresponds to a Kubernetes version.
For example, CKE 1.36.x corresponds to Kubernetes 1.36.x.

When we start development for a new Kubernetes minor release on the `main` branch,
create a maintenance branch for the previous Kubernetes minor release.
For example, when we start development for Kubernetes 1._37_, create and push `release-1.36`
branch as follows:

```console
$ MINOR_VERSION=1.36
$ git fetch origin
$ git checkout -b release-${MINOR_VERSION} origin/main
$ git push -u origin release-${MINOR_VERSION}
```

Then, clear the change log entries in `CHANGELOG.md` on the `main` branch,
and add a link to the change log of the maintenance branch to the "Ancient changes" section as follows:

```markdown
## Ancient changes

- See [release-1.36/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.36/CHANGELOG.md) for changes in CKE 1.36.
```

### Update `k8s.io` modules

CKE depends on several modules under `k8s.io`, such as `k8s.io/client-go` and `k8s.io/api`.
These modules are released together, and `v0.X.Y` corresponds to Kubernetes `1.X.Y`.
Update all of them to the same version as follows:

```console
$ MODULE_VERSION=0.37.0
$ go get \
    k8s.io/api@v${MODULE_VERSION} \
    k8s.io/apimachinery@v${MODULE_VERSION} \
    k8s.io/apiserver@v${MODULE_VERSION} \
    k8s.io/client-go@v${MODULE_VERSION} \
    k8s.io/kube-proxy@v${MODULE_VERSION} \
    k8s.io/kube-scheduler@v${MODULE_VERSION} \
    k8s.io/kubelet@v${MODULE_VERSION}
$ go mod tidy
```

### Update container images

`internal/images/images.json` contains the container image references (repository, tag and digest) used by CKE.
It is updated by `hack/update-images`.
The tool fetches the highest version tag of each image from the GitHub Packages API.
CKE embeds `internal/images/images.json` and uses the images in it.

An entry of `internal/images/images.json` may have `tag_prefix`, e.g. `"1.36"` for Kubernetes.
Then `hack/update-images` uses only the tags that start with it, such as `1.36.6.1`.
The minor version of Kubernetes does not go up by itself.

To change the minor version of Kubernetes, update `tag_prefix` as follows, and then run `make images`:

```console
$ K8S_MINOR=1.37
$ jq --arg v ${K8S_MINOR} '.cke.kubernetes.tag_prefix = $v | .localproxy.kubernetes.tag_prefix = $v' \
    internal/images/images.json > images.json.tmp
$ mv images.json.tmp internal/images/images.json
$ make images
```

To add an image, follow these steps:

1. Add an entry that has only `repository` to `internal/images/images.json`.
2. Define the variable in `internal/images/images.go`.
3. Run `make images`. It fills in the tag and the digest.

Prerequisites: the `gh` CLI must be installed and authenticated with the `read:packages` scope.

```console
$ gh auth login -s "read:packages"
```

Then run:

```console
$ make images
```

This rewrites only `internal/images/images.json`.
`internal/static/resources.go` is not updated automatically; update it manually as described in the next section.

### Update the Kubernetes resource definitions embedded in CKE

The Kubernetes resource definitions embedded in CKE are defined in `./internal/static/resources.go`.
This needs to be updated by `make static` whenever `internal/images/images.json` or `./internal/static/*.yml` updates.

### Update `cke-tools`

Edit [`tools/Makefile`](tools/Makefile) and update `CNI_PLUGIN_VERSION` for the [latest release](https://github.com/containernetworking/plugins/releases).
Edit [`tools/CHANGELOG.md`](tools/CHANGELOG.md) to prepare the new version.

After these changes are merged, create and push a tag like `tools-1.37.0`.
Read [`tools/RELEASE.md`](tools/RELEASE.md) for details.

## Back-porting fixes

When vulnerabilities or critical issues are found in the main branch,
consider back-porting the fixes to older branches as follows:

```console
$ MINOR_VERSION=1.36
$ PR_NUMBER=123 # The number of the pull request to back-port

$ MERGE_COMMIT=$(gh pr view ${PR_NUMBER} --json mergeCommit -q .mergeCommit.oid)
$ PR_TITLE=$(gh pr view ${PR_NUMBER} --json title -q .title)
$ git fetch origin
$ git checkout -b backport-${PR_NUMBER}-${MINOR_VERSION} origin/release-${MINOR_VERSION}
$ git cherry-pick -m 1 ${MERGE_COMMIT}
$ git push -u origin backport-${PR_NUMBER}-${MINOR_VERSION}
$ gh pr create --base release-${MINOR_VERSION} \
    --title "[release-${MINOR_VERSION}] ${PR_TITLE} (backport of #${PR_NUMBER})" \
    --body "Backport of #${PR_NUMBER}"
```

After the pull request is merged, release a new patch version from the `release-${MINOR_VERSION}` branch
following [RELEASE.md](RELEASE.md).
