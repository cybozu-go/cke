# Change Log

All notable changes to this project will be documented in this file.
This project employs a versioning scheme described in [RELEASE.md](RELEASE.md#versioning).


## [Unreleased]

## [1.35.10]

### Changed

- Update the kubernetes image to 1.35.12.1 in [#972](https://github.com/cybozu-go/cke/pull/972)

## [1.35.9]

### Changed

- Manage the container image versions with `internal/images/images.json` in [#968](https://github.com/cybozu-go/cke/pull/968)
- Sort the output of `ckecli images` by the image reference in [#968](https://github.com/cybozu-go/cke/pull/968)

## [1.35.8]

### Changed

- Restrict the modes of the kube-proxy kubeconfig and etcd backups, and update cke-tools to 1.35.1 in [#948](https://github.com/cybozu-go/cke/pull/948)

## [1.35.7]

### Changed

- Remove admissionregistration v1beta1 support from CA injection in [#942](https://github.com/cybozu-go/cke/pull/942)
- Run mtest on draft pull requests in [#943](https://github.com/cybozu-go/cke/pull/943)
- Use constants for the API server and etcd ports and resource names in [#944](https://github.com/cybozu-go/cke/pull/944)
- Update dependencies to fix vulnerabilities in [#946](https://github.com/cybozu-go/cke/pull/946)
- Update etcd, kubernetes, pause and coredns images in [#941](https://github.com/cybozu-go/cke/pull/941)

## [1.35.6]

### Changed

- Add update-images tool in [#929](https://github.com/cybozu-go/cke/pull/929)
- Move compile_resources to hack/compile-resources and improve validation in [#930](https://github.com/cybozu-go/cke/pull/930)
- Use the same etcd setup for unit tests locally and in CI in [#931](https://github.com/cybozu-go/cke/pull/931)
- Clean up Makefile targets and CI steps in [#932](https://github.com/cybozu-go/cke/pull/932)
- Refresh development and release procedures in [#934](https://github.com/cybozu-go/cke/pull/934)
- Reorganize directories into cmd/ and internal/ in [#936](https://github.com/cybozu-go/cke/pull/936)
- Clean up GCP settings in mtest in [#938](https://github.com/cybozu-go/cke/pull/938)
- **BREAKING** Pin container images to digest and automate updates; `ckecli images` now prints `<repository>:<tag>@<digest>` instead of `<repository>:<tag>` in [#884](https://github.com/cybozu-go/cke/pull/884)

## [1.35.5]

### Added

- Add ckecli repair-queue wait command in [#910](https://github.com/cybozu-go/cke/pull/910)

### Changed

- Add audit_webhook_config to pass audit webhook config inline in [#902](https://github.com/cybozu-go/cke/pull/902)
- Remove well.Go from ckecli commands in [#915](https://github.com/cybozu-go/cke/pull/915)
- Fix debug message typo in [#917](https://github.com/cybozu-go/cke/pull/917)
- rivers: Drop cybozu-go/log and cybozu-go/well dependencies in [#919](https://github.com/cybozu-go/cke/pull/919)
- Unify reboot/repair operation loggin in [#914](https://github.com/cybozu-go/cke/pull/914)
- ci: declare GITHUB_TOKEN permissions in all workflows in [#924](https://github.com/cybozu-go/cke/pull/924)
- Update Kubernetes version to 1.35.9 in [#926](https://github.com/cybozu-go/cke/pull/926)

## [1.35.4]

### Changed

- stop etcd compaction itself in [#913](https://github.com/cybozu-go/cke/pull/913)

    **Upgrade note**: etcd permits the Compact API only for users having the `root`
    role, and CKE grants the role to the `kube-apiserver` user only when it
    bootstraps an etcd cluster.  If your etcd cluster was bootstrapped by CKE older
    than v1.35.0, `kube-apiserver` has never been able to compact, and nothing
    compacts the keyspace once etcd's auto-compaction is disabled by this release.
    The keyspace then keeps growing until etcd reaches its backend quota and stops
    accepting writes.  Grant the role **before** upgrading to this release:

    ```console
    $ etcdctl user get kube-apiserver               # "root" must be in Roles
    $ etcdctl user grant-role kube-apiserver root   # grant it if missing
    ```

    Note also that etcd members are restarted one by one to apply the new
    parameters.  Read [docs/etcd.md](docs/etcd.md#compaction) about compaction.
- **BREAKING** `ckecli kubernetes issue` now issues certificates for `cke:user:admin` instead of `admin`, so that audit logs can tell operators from CKE itself (pass `--user=admin` to restore the old name) in [#911](https://github.com/cybozu-go/cke/pull/911)
- Replace custom-checker with golangci-lint in [#905](https://github.com/cybozu-go/cke/pull/905)
- Replace well.CommandContext to local exec helper in [#912](https://github.com/cybozu-go/cke/pull/912)

## [1.35.3]

### Changed

- Add feature to delete Job-managed Pod in [#903](https://github.com/cybozu-go/cke/pull/903)
- Improve CI in [#904](https://github.com/cybozu-go/cke/pull/904)

## [1.35.2]

### Changed

- Add feature to repair control-plane in [#896](https://github.com/cybozu-go/cke/pull/896)

## [1.35.1]

### Changed

- Check volumesInUse in CheckDrainCompletion in [#890](https://github.com/cybozu-go/cke/pull/890)

## [1.35.0]

### Changed

- update etcd to 3.6.11 in [#877](https://github.com/cybozu-go/cke/pull/877)

## [1.35.0-rc.1]

### Changed

- Support Kubernetes 1.35 in [#873](https://github.com/cybozu-go/cke/pull/873)
  - Update Go modules and GitHub Actions in [#871](https://github.com/cybozu-go/cke/pull/871)

## Ancient changes

- See [release-1.34/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.34/CHANGELOG.md) for changes in CKE 1.34.
- See [release-1.33/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.33/CHANGELOG.md) for changes in CKE 1.33.
- See [release-1.32/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.32/CHANGELOG.md) for changes in CKE 1.32.
- See [release-1.31/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.31/CHANGELOG.md) for changes in CKE 1.31.
- See [release-1.30/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.30/CHANGELOG.md) for changes in CKE 1.30.
- See [release-1.29/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.29/CHANGELOG.md) for changes in CKE 1.29.
- See [release-1.28/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.28/CHANGELOG.md) for changes in CKE 1.28.
- See [release-1.27/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.27/CHANGELOG.md) for changes in CKE 1.27.
- See [release-1.26/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.26/CHANGELOG.md) for changes in CKE 1.26.
- See [release-1.25/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.25/CHANGELOG.md) for changes in CKE 1.25.
- See [release-1.24/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.24/CHANGELOG.md) for changes in CKE 1.24.
- See [release-1.23/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.23/CHANGELOG.md) for changes in CKE 1.23.
- See [release-1.22/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.22/CHANGELOG.md) for changes in CKE 1.22.
- See [release-1.21/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.21/CHANGELOG.md) for changes in CKE 1.21.
- See [release-1.20/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.20/CHANGELOG.md) for changes in CKE 1.20.
- See [release-1.19/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.19/CHANGELOG.md) for changes in CKE 1.19.
- See [release-1.18/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.18/CHANGELOG.md) for changes in CKE 1.18.
- See [release-1.17/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.17/CHANGELOG.md) for changes in CKE 1.17.
- See [release-1.16/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.16/CHANGELOG.md) for changes in CKE 1.16.
- See [release-1.15/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.15/CHANGELOG.md) for changes in CKE 1.15.
- See [release-1.14/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.14/CHANGELOG.md) for changes in CKE 1.14.
- See [release-1.13/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.13/CHANGELOG.md) for changes in CKE 1.13.
- See [release-1.12/CHANGELOG.md](https://github.com/cybozu-go/cke/blob/release-1.12/CHANGELOG.md) for changes in CKE 1.12.

[Unreleased]: https://github.com/cybozu-go/cke/compare/v1.35.10...release-1.35
[1.35.10]: https://github.com/cybozu-go/cke/compare/v1.35.9...v1.35.10
[1.35.9]: https://github.com/cybozu-go/cke/compare/v1.35.8...v1.35.9
[1.35.8]: https://github.com/cybozu-go/cke/compare/v1.35.7...v1.35.8
[1.35.7]: https://github.com/cybozu-go/cke/compare/v1.35.6...v1.35.7
[1.35.6]: https://github.com/cybozu-go/cke/compare/v1.35.5...v1.35.6
[1.35.5]: https://github.com/cybozu-go/cke/compare/v1.35.4...v1.35.5
[1.35.4]: https://github.com/cybozu-go/cke/compare/v1.35.3...v1.35.4
[1.35.3]: https://github.com/cybozu-go/cke/compare/v1.35.2...v1.35.3
[1.35.2]: https://github.com/cybozu-go/cke/compare/v1.35.1...v1.35.2
[1.35.1]: https://github.com/cybozu-go/cke/compare/v1.35.0...v1.35.1
[1.35.0]: https://github.com/cybozu-go/cke/compare/v1.35.0-rc.1...v1.35.0
[1.35.0-rc.1]: https://github.com/cybozu-go/cke/compare/v1.34.2...v1.35.0-rc.1
