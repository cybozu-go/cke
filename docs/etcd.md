etcd
====

CKE bootstraps and maintains an [etcd][] cluster for Kubernetes.

The etcd cluster is not only for Kubernetes, but users can use it
for other applications.

Administration
--------------

First of all, read [Role-based access control][RBAC] for etcd.
Since the etcd cluster has RBAC enabled, you need to be authenticated as `root` to manage it.
The cluster also enables [TLS-based user authentication](https://github.com/etcd-io/etcd/blob/master/Documentation/op-guide/authentication.md#using-tls-common-name)

`ckecli etcd root-issue` issues a TLS client certificate for the `root` user that are valid for only 2 hours.  Use it to connect to etcd:

```console
$ CERT=$(ckecli etcd root-issue)
$ echo "$CERT" | jq -r .ca_certificate > /tmp/etcd-ca.crt
$ echo "$CERT" | jq -r .certificate > /tmp/etcd-root.crt
$ echo "$CERT" | jq -r .private_key > /tmp/etcd-root.key
$ export ETCDCTL_CACERT=/tmp/etcd-ca.crt
$ export ETCDCTL_CERT=/tmp/etcd-root.crt
$ export ETCDCTL_KEY=/tmp/etcd-root.key

$ etcdctl --endpoints=CONTROL_PLANE_NODE_IP:2379 member list
```

Application
-----------

### User and key prefix

Kubernetes is authenticated as `kube-apiserver` and its keys are prefixed by `/registry/`.

Other applications should use different user names and prefixes.

To create an etcd user and grant a prefix, use `ckecli` as follows:

```console
$ ckecli etcd user-add USER PREFIX
```

### TLS certificate for a user

Use `ckecli etcd issue` to issue a TLS client certificate for a user.
The command can specify TTL of the certificate long enough for application usage (default is 10 years).

```console
$ CERT=$(ckecli etcd issue -ttl=24h -output=json USER)

$ echo "$CERT" | jq -r .ca_certificate > etcd-ca.crt
$ echo "$CERT" | jq -r .certificate > USER.crt
$ echo "$CERT" | jq -r .private_key > USER.key
```

### Etcd endpoints

Since CKE automatically adds or removes etcd members, applications need
to change the list of etcd endpoints.  To help applications running on
Kubernetes, CKE exports the endpoint list as a Kubernetes resource.

[`Endpoints`][Endpoints] is a Kubernetes resource to list service endpoints.
CKE creates and maintains an `Endpoints` resource named `cke-etcd` in `kube-system` namespace.
It also maintains an [`EndpointSlice`][EndpointSlice] resource with the same name in the same namespace.

To view the contents, use `kubectl` as follows:

```console
$ kubectl -n kube-system get endpoints/cke-etcd -o yaml
$ kubectl -n kube-system get endpointslices/cke-etcd -o yaml
```

Furthermore, these endpoints address records are registered at CoreDNS.

The domain name is `cke-etcd.kube-system.svc.<cluster-domain>`.

Compaction
----------

Compaction of the etcd keyspace is done only by `kube-apiserver`, which compacts
revisions older than 5 minutes with `--etcd-compaction-interval=5m`.
etcd's own auto-compaction is disabled not to run compaction twice.

Note that compaction is not per key prefix but for the whole keyspace.  The old
revisions of the keys of the other applications are therefore removed as well
by the compaction requested by `kube-apiserver`.

To be able to compact, the `kube-apiserver` user is granted the `root` role.
etcd permits the Compact API only for users having the role, and
`kube-apiserver` also updates `compact_rev_key`, which is out of its own key
prefix.  Without the role, `kube-apiserver` only logs an error and no
compaction happens.

The role is granted when CKE bootstraps the etcd cluster and is never
reconciled afterwards, so upgrading CKE does not grant it to an existing
cluster.  etcd clusters bootstrapped by CKE older than v1.35.0 need the role to
be granted once:

```console
$ etcdctl --endpoints=CONTROL_PLANE_NODE_IP:2379 user get kube-apiserver
$ etcdctl --endpoints=CONTROL_PLANE_NODE_IP:2379 user grant-role kube-apiserver root
```

Whether compaction is actually running can be seen in the logs.  etcd logs
`finished scheduled compaction` for each compaction, and `kube-apiserver` logs
`compact failed` when it is not permitted to compact.

[Data corruption detection][DataCorruption] is not affected by this.  etcd
stores KV hashes on every compaction regardless of who requests it, so
`CompactHashCheck` works as well.  `InitialCorruptCheck` and the periodic check
by `--corrupt-check-time` are independent of compaction.

Defragmentation
---------------

Compaction does not shrink the database file of etcd.  It only leaves free
space in the file, and the file keeps growing little by little even if the
amount of data is stable.  [Defragmentation][Defragmentation] is necessary to
shrink the file, and etcd stops accepting writes if the file reaches the quota
given by `--quota-backend-bytes`.

CKE can defragment etcd members automatically.  This is disabled by default;
see below for how to enable it.  When it is enabled, a member is defragmented
when both of the following conditions are met:

- The size of the database file is 70% of the quota or more.
- The space to be reclaimed, i.e. the difference between the size of the
  database file and the size in use, is 20% of the quota or more.

The latter keeps CKE from defragmenting over and over when the database is
really filled with data.  In that case, raise the quota or reduce the data.

Since a member does not respond while it is being defragmented, CKE takes the
following precautions:

- Members are defragmented one by one, and only when all members are in sync.
- No member is defragmented if the etcd cluster has fewer than three members,
  because the cluster would lose its quorum during defragmentation.
- The leader is defragmented after the other members, and the leadership is
  moved to another member just before defragmenting it.
- No member is defragmented while a control plane node is being rebooted or
  repaired through the reboot queue or the repair queue.
- Defragmentation is done only when CKE has nothing else to do, so a failing
  defragmentation does not block the other operations.

Note that the clients connected to the member being defragmented, including
`kube-apiserver`, may see their requests delayed until it finishes.  If a
snapshot of the member is being taken, e.g. by `ckecli etcd local-backup`, the
member may not respond until the snapshot finishes.

Automatic defragmentation is disabled by default.  It can be enabled and
disabled again with [`ckecli etcd auto-defrag`](ckecli.md#ckecli-etcd-auto-defrag-enabledisable):

```console
$ ckecli etcd auto-defrag enable
$ ckecli etcd auto-defrag is-enabled
true
```

The operation is recorded as `etcd-defrag` in [the operation records](record.md).

Backup
------

You can take a backup of CKE-managed etcd with `ckecli etcd local-backup`.

Read [ckecli.md](ckecli.md##ckecli-etcd-local-backup) about the usage.

[etcd]: https://github.com/etcd-io/etcd
[RBAC]: https://github.com/etcd-io/etcd/blob/master/Documentation/op-guide/authentication.md
[Defragmentation]: https://etcd.io/docs/v3.6/op-guide/maintenance/#defragmentation
[DataCorruption]: https://etcd.io/docs/v3.6/op-guide/data_corruption/
[Endpoints]: https://kubernetes.io/docs/concepts/services-networking/service/#services-without-selectors
[EndpointSlice]: https://kubernetes.io/docs/concepts/services-networking/endpoint-slices/
