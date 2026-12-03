HashiCorp Vault
===============

CKE depends on [Vault][] for the following features:

- Issuing certificates for etcd and Kubernetes.
  - CKE has a certificate authority (CA) for each purpose, and Vault works as these CAs.
  - See [Secrets engines](#secrets-engines) for the list.
- Removing expired and revoked certificates periodically.
  - CKE enables the automatic tidy of Vault for it.
  - See [Automatic tidy of expired certificates](#automatic-tidy-of-expired-certificates).
- Storing SSH private keys to log in to nodes.
- Storing cipher keys to encrypt Kubernetes Secrets at rest.

CKE logs in to Vault with the [AppRole auth method][AppRole].

This document has two parts.

- [Specifications](#specifications) describes how CKE uses Vault.
- [Configuring Vault for CKE](#configuring-vault-for-cke) describes how `ckecli vault init` configures Vault.

## Specifications

This section describes how CKE uses Vault.

### Secrets engines

CKE uses the following secrets engines in Vault.
`ckecli vault init` mounts all of them.

| Path | Type | Description |
| --- | --- | --- |
| `cke/ca-server` | [PKI][PKI secrets engine] | The CA for the server certificates of etcd. |
| `cke/ca-etcd-peer` | [PKI][PKI secrets engine] | The CA for the connections between etcd peers. |
| `cke/ca-etcd-client` | [PKI][PKI secrets engine] | The CA for the client certificates of etcd. |
| `cke/ca-kubernetes` | [PKI][PKI secrets engine] | The CA for Kubernetes components and users. |
| `cke/ca-kubernetes-aggregation` | [PKI][PKI secrets engine] | The CA for aggregated API servers. |
| `cke/ca-kubernetes-webhook` | [PKI][PKI secrets engine] | The CA for admission webhooks. |
| `cke/secrets` | [KV version 1][KV secrets engine v1] | The SSH private keys and the cipher keys. See [Secrets in `cke/secrets`](#secrets-in-ckesecrets). |

### Root certificates

Each PKI secrets engine works as a CA, and issues the certificates of the CA.
The root certificate of each CA is generated in its PKI secrets engine.
The private keys stay in Vault.

The root certificates are also stored in etcd.
They are public, so they are not encrypted.
See [CA certificates](schema.md#ca-certificates) for the keys.

### Automatic tidy of expired certificates

Vault removes expired and revoked certificates from the PKI secrets engines by its [automatic tidy][PKI auto-tidy API].
`ckecli vault init` configures it for each PKI secrets engine listed in [Secrets engines](#secrets-engines).
The interval of the automatic tidy is 1 hour.

For a cluster set up by an older version of `ckecli vault init`, run `ckecli vault init` again to configure the automatic tidy.

### Secrets in `cke/secrets`

The KV secrets engine at `cke/secrets` holds the following secrets.

| Secret | Contents | Keys |
| --- | --- | --- |
| `ssh` | SSH private keys to log in to nodes | Node addresses. The empty key holds the default key for nodes without their own key. |
| `k8s` | Cipher keys to [encrypt data at rest](https://kubernetes.io/docs/tasks/administer-cluster/encrypt-data/) | The provider name. Currently, only `aescbc` is used. The value is JSON data of cipher keys. |

Store SSH private keys with [`ckecli vault ssh-privkey`](ckecli.md#ckecli-vault-ssh-privkey---hosthost-file).
Rotate the cipher key with [`ckecli vault enckey`](ckecli.md#ckecli-vault-enckey).

### Policy

CKE needs permissions on the secrets engines under `cke/` for the following operations:

- Issuing certificates.
- Managing the roles of the PKI secrets engines.
- Reading and writing the secrets in `cke/secrets`.
- Generating the root certificates in `ckecli vault init`.
- Configuring the automatic tidy in `ckecli vault init`.

So CKE is allowed to do almost all operations on the secrets engines under `cke/`.
`ckecli vault init` creates the `cke` policy with the following settings.

```hcl
path "cke/*"
{
  capabilities = ["create", "read", "update", "delete", "list", "sudo"]
}
```

### AppRole

CKE logs in to Vault with the `cke` AppRole.
The AppRole has the following settings:

- It gives the [`cke` policy](#policy) to the token.
- Its `period` is 1h.
  The `cke` server renews the token before it expires.

Specifically, `ckecli vault init` creates the AppRole as follows:

```console
$ vault write auth/approle/role/cke policies=cke period=1h
```

The `role-id` and `secret-id` of the AppRole are stored in the `vault` key of etcd.
See [schema.md](schema.md#vault) for the format.
The `cke` server reads them, and logs in to Vault.

The `secret-id` is not encrypted in etcd.
So restrict the access to the etcd of CKE.

## Configuring Vault for CKE

This section describes how to configure Vault for CKE with `ckecli vault init`.

### Prerequisites

`ckecli vault init` writes the Vault configuration to the etcd of CKE.
It also writes the root certificates to the etcd.
So `ckecli` must be able to access the etcd.
See [ckecli.md](ckecli.md) for the configuration of `ckecli`.

Enable the [AppRole auth method][AppRole] before running `ckecli vault init`.
`ckecli vault init` does not enable it.

```console
$ vault auth enable approle
```

### Connecting to Vault

`ckecli vault init` uses the following options to connect to Vault.

| Option | Environment variable | Description |
| --- | --- | --- |
| `--endpoint` | `VAULT_ADDR` | The address of Vault. |
| `--cacert` | - | The CA certificate of Vault, if Vault uses its own CA. |

`ckecli vault init` also stores the address and the CA certificate in the Vault configuration of CKE.
The `cke` server uses them to connect to Vault.
So specify the address that the `cke` server can reach.
They are stored only when CKE does not have the Vault configuration yet.

Use `--cacert` instead of the `VAULT_CACERT` environment variable.
`VAULT_CACERT` works for `ckecli vault init`, but CKE does not store it.

`ckecli vault init` logs in to Vault as an administrator.
It uses the token in the `VAULT_TOKEN` environment variable.
If `VAULT_TOKEN` is not set, it asks for the username and password of the userpass auth method.

### What `ckecli vault init` does

`ckecli vault init` does the following steps in order.

1. Mounts the secrets engines listed in [Secrets engines](#secrets-engines).
2. Creates the `cke` policy.
   See [Policy](#policy).
3. Creates the `cke` AppRole, and configures CKE to log in to Vault with it.
   See [AppRole](#approle).
4. Generates the root certificate of each CA, and stores it in etcd.
   It also configures the automatic tidy of the PKI secrets engine of the CA.
   See [Root certificates](#root-certificates) and [Automatic tidy of expired certificates](#automatic-tidy-of-expired-certificates).
5. Creates the initial cipher key in the `k8s` secret.
   See [Secrets in `cke/secrets`](#secrets-in-ckesecrets).

`ckecli vault init` uses the administrator token for steps 1 to 3.
For steps 4 and 5, it logs in to Vault with the `cke` AppRole.
So the administrator does not need permissions on the data under `cke/`.
It uses the Vault configuration in etcd for the login.
So if the Vault configuration in etcd is wrong, steps 4 and 5 fail.

You can run `ckecli vault init` again.
It does not overwrite the existing secrets engines, Vault configuration, root certificates and cipher key.
It overwrites the automatic tidy configuration and the `cke` policy every time.


[Vault]: https://www.vaultproject.io/
[PKI secrets engine]: https://developer.hashicorp.com/vault/docs/secrets/pki
[KV secrets engine v1]: https://developer.hashicorp.com/vault/docs/secrets/kv/kv-v1
[AppRole]: https://developer.hashicorp.com/vault/docs/auth/approle
[PKI auto-tidy API]: https://developer.hashicorp.com/vault/api-docs/secret/pki#set-automatic-tidy-configuration
