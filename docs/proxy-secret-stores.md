# Secret stores: secrets and certificates from OpenBao

A secret store is a service outside the proxy that keeps secrets and hands them only to those who may have them. The proxy logs in to it by itself. OpenBao, an open source fork of HashiCorp Vault, is the first kind the proxy knows. Why it works as it does: [decisions/secret-stores.md](decisions/secret-stores.md).

A store does two things for the proxy:

- **It keeps a value**, such as a login token for your collector, or a certificate with its key. The proxy reads it at start and looks for a new one once a minute.
- **It issues certificates.** The proxy makes a key, sends the public half with the name it needs, and gets a certificate back. The key of the certificate authority (the key that vouches for others) stays in OpenBao.

Every secret in the config says where it comes from: a file, an environment variable or a store. So each is your choice, one by one.

## The config

```yaml
secretStores:
  main:                                  # a name of your choice
    openbao:
      address: https://bao.example:8200  # the address of the whole cluster, not of one machine in it
      namespace: shop                    # optional
      caCert: /etc/hotline/bao-ca.pem    # optional; an authority to trust for this address, on top of the usual ones
      login:
        kubernetes: { role: hotline-proxy }

certs:
  proxy:                                 # kept in the store, shown to apps
    cert: { secretStore: main, path: secret/hotline/proxy, field: cert }
    key: { secretStore: main, path: secret/hotline/proxy, field: key }
  sites:                                 # issued by the store, one for each site an app calls
    issued: { secretStore: main, pkiMount: pki, pkiRole: vendor-hosts }
    fallback: sites-file                 # signs while the store is down
  sites-file:
    cert: { file: /etc/hotline/ca/tls.crt }
    key: { file: /etc/hotline/ca/tls.key }
  records:                               # issued by the store, one for each hourly key
    issued: { secretStore: main, pkiMount: pki-records/cel, pkiRole: batches }

listeners:
  apps:
    address: tcp://:8080
    tls: { cert: proxy }
    connect: { cert: sites }

ledger:
  signing: { cert: records }

exporters:
  - otlp:
      endpoint: https://otel.example.com
      headers:
        Authorization: { secretStore: main, path: secret/hotline/otlp, field: token }
      signals: [metrics]
```

A reference to a store works wherever `{ env: NAME }` and `{ file: path }` do, except inside `secretStores` itself: what the proxy logs in with comes from its own machine.

With a control plane, an admin adds the store on the page **Secret stores**, and the proxy config form then offers it beside variables and files. The control plane keeps the address and the names, never a secret, and never talks to the store: each proxy does.

## How the proxy logs in

Choose one under `login`. Each has a `mount`, the path where the way to log in is switched on in OpenBao, if it is not the usual one.

| Way | Written as | Good for |
|---|---|---|
| Kubernetes | `kubernetes: { role: hotline-proxy }` | proxies in Kubernetes: the pod's own identity, no secret to hand out |
| AppRole | `appRole: { roleId: ..., secretId: { file: ... } }` | virtual machines and Docker |
| JWT | `jwt: { role: ..., token: { file: ... } }` | a signed token that your platform gives the program |
| TLS client certificate | `certificate: { role: ..., cert: { file: ... }, key: { file: ... } }` | machines that already have a certificate; the address must be https |
| Ready token | `token: { env: BAO_TOKEN }` | trying it out, or an OpenBao Agent that keeps a token in a file |

The proxy renews its login for as long as OpenBao lets it, and logs in again after that. A ready token that ends cannot be replaced by the proxy: give it a new one in the file. Certificates already issued stay in use. OpenBao answers a wrong token as it answers one that may not ask about itself, so the proxy cannot always tell a wrong ready token at start: it then warns that the token is wrong or may not ask `auth/token/lookup-self`.

## Setting up OpenBao

These steps use OpenBao's own program, `bao`. They were run against OpenBao 2.7.4.

### What the proxy may do

```
bao policy write hotline-proxy - <<'END'
path "secret/data/hotline/*"            { capabilities = ["read"] }
path "pki/sign/vendor-hosts"            { capabilities = ["update"] }
path "pki-records/cel/sign/batches"     { capabilities = ["update"] }
END
```

Keep only the lines you need. `secret/data/...` is for the newer key and value engine, which keeps versions; for the older one leave `data/` out. In the proxy's config the path is always without `data/`.

### The login with Kubernetes

```
bao auth enable kubernetes
bao write auth/kubernetes/config kubernetes_host=https://kubernetes.default.svc
bao write auth/kubernetes/role/hotline-proxy \
  bound_service_account_names=hotline-proxy bound_service_account_namespaces=shop \
  token_policies=hotline-proxy token_ttl=1h
```

### A kept secret

```
bao kv put secret/hotline/otlp token="Basic ..."
```

### Certificates for the sites apps call

```
bao secrets enable -path=pki pki
bao secrets tune -max-lease-ttl=87600h pki
bao write -field=certificate pki/root/generate/internal \
  common_name="Hotline for our apps" key_type=ec key_bits=384 ttl=87600h > hotline-ca.pem

bao write pki/roles/vendor-hosts \
  allowed_domains=stripe.com,adyen.com allow_bare_domains=true allow_subdomains=true allow_ip_sans=false \
  require_cn=false key_type=ec key_bits=384 max_ttl=24h no_store=true
```

Your apps must trust `hotline-ca.pem`, and the authority of the fallback too if there is one.

- `allowed_domains` is the list of sites. Apps get no certificate for a site that is not on it, and the fallback does not sign for it either.
- `require_cn=false` is needed: a name longer than 64 characters, or an address, does not fit in the old place for it, the common name, so the proxy leaves that empty.
- The key is always ECDSA P-384.
- `no_store=true` keeps OpenBao from storing each certificate, as the proxy asks for one per site and day.
- For vendors called by address, such as `10.1.2.3`, set `allow_ip_sans=true`.

### Certificates for the keys that sign records

The proxy signs its [records](proxy-ledger.md) with a key it makes every hour. OpenBao can vouch for each of these keys.

`hotline-proxy verify` takes only a certificate that holds Hotline's batch signing policy (a number that says what the certificate is for), so that one issued for something else cannot sign records. The number is longer than an ordinary OpenBao role takes: it answers `value out of range`. A role written in CEL, a small language for rules that OpenBao runs, can hold it. So use an engine for records alone, and save this as `batches.json`:

```json
{ "cel_program": { "expression": "ValidationOutput{template: CertTemplate{Subject: PKIX.Name{CommonName: 'hotline-proxy'}, NotBefore: now - duration('30s'), NotAfter: now + duration('4h'), KeyUsage: KeyUsage.KeyUsageDigitalSignature, BasicConstraintsValid: true, ExtraExtensions: [PKIX.Extension{Id: [2, 5, 29, 32], Value: b'\\x30\\x18\\x30\\x16\\x06\\x14\\x69\\x83\\x94\\x8d\\xe7\\xbe\\xc7\\x8d\\x9a\\x82\\xed\\xb8\\xdb\\xaa\\xee\\x86\\xee\\xd3\\x93\\x54'}]}, no_store: true}" } }
```

```
bao secrets enable -path=pki-records pki
bao secrets tune -max-lease-ttl=87600h pki-records
bao write -field=certificate pki-records/root/generate/internal \
  common_name="Hotline records" key_type=mldsa key_bits=87 ttl=87600h > hotline-records-ca.pem
bao write pki-records/cel/roles/batches @batches.json
```

The role decides everything in the certificate: the name, four hours of life, and the policy, which is the long value (`2.25.268575753008719489395938004073652210132` as a certificate writes it). It takes only the public key from the proxy. The name must be the proxy's `service.name`, which is `hotline-proxy` unless a label under `records.transform` changes it: the proxy refuses a certificate that names another, as `verify` would. Proxies with different names need a role each. In the proxy's config, `pkiMount` ends in `/cel`: `pki-records/cel`.

Keep `ledger.batch.every` well below the life the role gives: the proxy looks for a new key at the end of each batch window.

Check records with `hotline-proxy verify <folder> --root-authority hotline-records-ca.pem`.

## When the store is down

| Where the proxy needs it | What happens |
|---|---|
| At start, for a kept secret | It waits: `/livez` says yes, `/readyz` says no, and it starts once the store is back. |
| While it runs, for a kept secret | It goes on with the value it last read, over a config reload too. |
| A certificate for a site | The ones it has stay in use until they end, up to a day. A new site is signed by the fallback. Without one, the app's connection fails. |
| A certificate for the hourly key | The fallback vouches. Without one, the key before signs on until its certificate ends, about three hours. After that, batch records are let go with a warning, and `verify` shows them missing. A role that gives less than four hours leaves less. After a reload that changes `service.name`, no key signs until the store has issued one for the new name. After one that changes only the store or the role, the key before signs until the new one is there. |

A fallback may be another entry with `issued`, such as a second OpenBao, which may have a fallback itself, or a certificate authority from files. It signs only while the store cannot be reached or cannot answer. When the store says no, that is its rule, and the fallback does not get around it.

An OpenBao cluster shares its secrets among its own machines and picks a new leader by itself when one fails. So give the proxy the address of the whole cluster, and a fallback only for when all of it is away.

The log says `trouble with a secret store` with the reason, once, and `the secret store answers again` when it is over.

## What the proxy refuses

- **The key of a certificate authority read from a store**, also when nothing uses the entry. It would leave the store. Give the proxy no right to read such a key there either. Have the store issue the certificates with `issued`.
- **An `issued` entry where one certificate is shown as it is**, such as `tls` of a listener. Keep that one in the store with `cert` and `key`.
- **A login the store does not take, or a path with nothing at it**, at start and in a reload. A running proxy then keeps its old config, and tries again once the secret is there.

## Without the proxy logging in

OpenBao Agent, the Kubernetes Secrets Store CSI driver and the External Secrets operator can write secrets into files or Kubernetes Secrets. The proxy reads those with `{ file: path }` and takes a change within 5 seconds, so they need nothing of this page. Only a login of its own lets OpenBao issue certificates with a key that stays there.

## Tests

`features/secret-stores.feature` drives the whole proxy against a stand-in for OpenBao, and `end-to-end-secret-stores.feature` the program. `make openbao` and `make test-openbao` run the adapter against a real OpenBao, with each way to log in and the roles above.
