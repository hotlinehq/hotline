# The hotline-control-plane program

The control plane hands Hotline proxies their configs. It manages who uses it, the organizations, their members and the tokens for their proxies, and keeps their proxy configs, their API specs, the apis of vendors and the integrations that use them, and the API keys of programs. Proxies connect to it, are listed, and get the proxy config that fits their tags. It is being built: proxies do not recognise integrations yet. Its users work with it in a browser, or through its API. Why it is built this way: [docs/decisions/control-plane.md](../../docs/decisions/control-plane.md).

## Running it

The quickest way is its [Docker image](../../docs/control-plane-docker-image.md), with an example that starts the database too.

To run it from the source, it needs a PostgreSQL 19 database. `migrate` makes the tables in it, and brings them up to date before a new version starts; running it again changes nothing.

```
cd src/hotline-control-plane
export DATABASE_URL=postgres://hotline@127.0.0.1:5432/hotline
make -C ../.. app     # builds the browser app into the program, needs Node.js 22
go run ./cmd migrate --database-url-env DATABASE_URL
go run ./cmd run --database-url-env DATABASE_URL
curl http://127.0.0.1:8090/readyz
```

Then open http://127.0.0.1:8090. Without `make app` the program has the API and no pages. To look at the app with no database, run `make app-demo`; its source is in [`src/hotline-control-plane-app`](../hotline-control-plane-app/README.md).

`/livez` says the program runs. `/readyz` gives a 503 until the database answers and has its tables; each such call logs which is missing.

## The first user

`create-server-admin` makes the first user, the server admin, who creates organizations. It works while there is none. The admin API cannot do it: only someone who can reach the database makes the server admin.

```
read -rs PASSWORD && export PASSWORD     # 15 to 200 characters, not shown while you type
go run ./cmd create-server-admin --email eva@acme.example --password-env PASSWORD --database-url-env DATABASE_URL
unset PASSWORD
```

They then log in on the page, or with `POST /api/v1/session`, which takes `{"email":"...","password":"..."}` and sets a cookie. `GET /api/v1/me` asks for the cookie and tells who is logged in. A browser sends it only over HTTPS, or to localhost.

## Logging in with Google

Users can log in with Google in place of a password, once you set it up:

1. In the [Google Cloud console](https://console.cloud.google.com/auth/clients), create a client of the type "Web application". Under "Authorized redirect URIs", add `https://HOST/login/callback`, where `HOST` is the control plane's own.
2. Download its JSON file. It has a secret, so let only the control plane's user read it.
3. Start with `run --google-client-file google.json`.

The login page and the page of an invitation then have a button for it. It lets in only users who were invited, with the email of their Google account: one of gmail.com, or of a company account at Google. Nobody else gets in, and somebody new needs no password. After the first login another Google account cannot take the user's place, even with the same email.

A login with Google takes the user's password away, and logs them out elsewhere the first time. Otherwise an admin who once set a password for them could still get in with it, also into an organization that they join later. When a user has to get in while Google is down, make them a [password link](#organizations-and-members) on the command line.

To try it with the demo, use the redirect address `http://127.0.0.1:8090/login/callback`, and run `make app-demo GOOGLE_FILE=~/google.json GOOGLE_EMAIL=you@gmail.com`. You are then an admin of the sample organization.

## An organization's own login service

An organization can let its users log in with a service of its own, such as Google, Microsoft Entra ID, Okta or Keycloak. It has to speak OpenID Connect and answer on the internet, and has to put the user's email into what it signs (the ID token). The control plane needs [a key for secrets](#a-key-for-the-secrets-of-organizations) for it. An admin of the organization does the rest in the browser app, on the page "Login service":

1. Pick a short name, such as `acme`. Users will log in at `https://HOST/login/acme`.
2. At the login service, make a client for a web application, with the return address that the page shows: `https://HOST/login/acme/callback`.
3. Enter the service's address, and the ID and the secret of the client. For Google the address is `https://accounts.google.com`.
4. Log in through it once, as a test, with an account that has the same email as you have here. Then switch it on, and save the ten recovery codes. They are shown only once.

From then on the organization opens only this way. Everybody logs in again, and an old password or Google login does not open it any more. Users still have to be invited first: they join by logging in with the email they were invited with. A login through the service opens this organization alone, so a user of two organizations logs in for each.

When the service is broken, an admin gets in with a recovery code and their email, from the link "Use a recovery code" on the login page. Each code works once. When no code is left, whoever runs the control plane prints ten new ones:

```
go run ./cmd recovery-codes --login-name acme --database-url-env DATABASE_URL
```

An organization can change to another login service on the same page, but not yet go back to passwords.

To try it with Google, run the demo [with your Google account](#logging-in-with-google), and add the return address that the page shows to the same client at Google.

## A key for the secrets of organizations

An organization's own login service needs a secret that the service gave out. The control plane keeps such a secret in the database, encrypted with a key that you give it and that is never in the database. Without a key everything else works, and the page "Login service" says what is missing.

Make the key once, and give it at every start. The first command refuses to overwrite a key:

```
(umask 077 && set -C && openssl rand -base64 32 > ~/hotline-secrets-1.key)
go run ./cmd run --secrets-key-file ~/hotline-secrets-1.key --database-url-env DATABASE_URL
```

Keep a copy in a safe place, and never in the same backup as the database: who has both can read the secrets. When the key is lost, each organization has to enter its secrets again.

To change the key, such as after somebody saw it:

1. Make the new key in a file of its own, as you still need the old one, and keep a copy of it too:

   ```
   (umask 077 && set -C && openssl rand -base64 32 > ~/hotline-secrets-2.key)
   ```

2. Start every copy of the control plane again with the new key as `--secrets-key-file` and the one before as `--old-secrets-key-file`. It reads secrets with both, and encrypts with the new one. A copy that still has the old key alone cannot read a secret that is saved meanwhile.
3. Run `change-secrets-key` with both keys until it ends without an error and says `"changed":0`. It encrypts every secret with the new key. One that neither key reads is an error that names it: that organization has to enter it again, or delete it.

   ```
   go run ./cmd change-secrets-key --secrets-key-file ~/hotline-secrets-2.key --old-secrets-key-file ~/hotline-secrets-1.key --database-url-env DATABASE_URL
   ```
4. Start every copy again without the old key.

Keep the old key for as long as you keep backups of the database from before, as they open with it alone. So when somebody may have both, the organizations also have to replace the secrets themselves.

## Organizations and members

The browser app has pages for all of this: Organizations, for the server admin, and Users and Invitations. By hand, or from a script:

The server admin makes an organization with `POST /api/v1/organizations`, and invites its first admin, or becomes it with `POST /api/v1/organizations/{organizationId}/first-admin/me`. From then on the organization's own admins invite others, change roles and remove members; a viewer only looks. [`openapi.yaml`](internal/adminapi/openapi.yaml) has every call and says which role it needs. The same is on the docs site: [Control plane API](https://hotlinehq.github.io/hotline/reference/control-plane-api/).

The control plane sends no email. An invitation is a token, shown once, that the admin passes on by hand and that works once, within 24 hours. As a link it is `https://HOST/invitation#TOKEN`, where `HOST` is the control plane's own. What follows the `#` stays in the browser, so no server on the way writes it down. With `POST /api/v1/invitation/accept` someone new chooses a password, and a user who has an account already gives the one they have.

A member who forgot their password gets a one-time token from their admin (`POST /api/v1/members/{userId}/password-link`), and sets a new one at `https://HOST/password#TOKEN`, or with `POST /api/v1/password`. An admin cannot make one for a member who is also in another organization that a password opens, nor for the server admin, as it would let the admin in there. In an organization with its own login service nobody can make one. Whoever runs the control plane makes theirs, printed to standard output:

```
go run ./cmd password-link --email eva@acme.example --database-url-env DATABASE_URL
```

## Which organization a call is for

A user may be in several organizations, so each call inside one names it in a header, `X-Org: ID`. `GET /api/v1/me` lists the organizations of a user with their IDs. A call with an [API key](#api-keys) needs no such header, as a key belongs to one organization.

## Proxies

A proxy connects to the control plane with a proxy token, on port 4320. [Connecting a proxy](../../docs/connect-a-proxy.md) has the steps. The page "Add a proxy" leads through them. An admin makes a token there, or with `POST /api/v1/proxy-tokens`, which takes `{"name":"prod sidecars","tags":{"env":"prod"}}`, and gets it once. `tags` may be left out; with them, only a proxy that has these tags may use the token. Many proxies may use the same one. Deleting it is the only way to end it, and closes its connections within 10 seconds. `GET /api/v1/proxies` lists the proxies.

## Proxy configs

A proxy config says where apps reach a proxy, where its records go, and which certificates it has. An admin makes one on the page Proxy configs, or a program with an [API key](#api-keys) that may do `proxy-configs:write`:

```
POST /api/v1/proxy-configs

{
  "name": "prod",
  "tags": { "env": "prod" },
  "certs": { "ours": { "cert": { "file": "/etc/hotline/ca.pem" }, "key": { "file": "/etc/hotline/ca-key.pem" } } },
  "listeners": { "apps": { "address": "tcp://:8080", "connect": { "cert": "ours" } } },
  "exporters": [{ "otlp": {
    "endpoint": "https://collector.acme.example:4318",
    "headers": { "Authorization": { "env": "OTLP_AUTHORIZATION" } },
    "queueFolder": "/var/lib/hotline/queue",
    "queueDisk": "1GiB"
  } }]
}
```

`listeners`, `certs` and `exporters` are written as in [a proxy's own config file](../../README.md). The files and the variables are those on the machine of the proxy. Nothing secret is in a proxy config, so the value of a header is always `{ "env": "NAME" }`, `{ "file": "PATH" }` or a place in a secret store.

### Secret stores

A secret store is a service, such as OpenBao, that proxies log in to themselves for secrets and certificates. An admin adds one on the page Secret stores, or a program with an API key that may do `secret-stores:write` with `POST /api/v1/secret-stores`. A proxy config names it by its id, as `{ "secretStore": "<id>", "path": "secret/hotline/otlp", "field": "token" }`, and lists it in `secretStoreIds`. A change to a store goes to every proxy config that uses it at once. The control plane keeps its address and how to log in, never a secret, and never talks to it. What each setting means and how to set up OpenBao: [secret stores](../../docs/proxy-secret-stores.md).

- **Who gets it.** Every proxy that has all its `tags`, within seconds. When several are for one proxy, it gets the one with the most tags. Two that one proxy could get, with as many tags, are refused. Without `tags` it is for every proxy that no other one is for.
- **Apis are not in it.** A proxy also gets the apis that its integrations use, each with its version of a spec.
- **To change it**, send all of it with `PUT /api/v1/proxy-configs/{proxyConfigId}`, and with the `version` you changed. That makes the next version. When somebody saved a newer one, the reply is a 409.
- **To go back**, read `GET /api/v1/proxy-configs/{proxyConfigId}/versions` and send an older one again. The page has a button for it.
- **What proxies did with it** is in `GET /api/v1/proxies`: each has a `state`, and `proxyConfigId` with `proxyConfigVersion`. A proxy that cannot use it, as when a port is taken, keeps the one it has, and `problem` says why.

## Specs

An admin gives an API spec to the control plane from its web address, or uploads it. All calls but the upload need the cookie of a session, as every other call.

The browser app has a page for this, Specs. From a script:

To import one, create the spec with its address, `POST /api/v1/specs` with `{"name":"stripe","from":{"url":"https://example.com/openapi.yaml"}}`, and ask how it went as in step 4 below. The `state` is `fetching` first. `POST /api/v1/specs/{specId}/versions` with the same `from` imports the next version. The address has to be public and begin with `https://`. The control plane connects to it directly, not through an HTTP proxy. When the spec points to other files, those come too, 1,000 at most and 10 MiB together, and are joined into one.

An upload has four steps:

1. Create the spec, `POST /api/v1/specs` with `{"name":"stripe"}`. The reply has version 1 and an `uploadUrl`. `POST /api/v1/specs/{specId}/versions` gives the same for the next version.
2. Upload the file: `curl -T openapi.yaml URL`, or a `PUT` from a browser. The link needs no login, as an upload link of S3, so keep it to yourself. It works for 15 minutes, as often as you like. Use it exactly as it is given: one that starts with `/` belongs to this server, and later it may be a full address.
3. Say that the file is complete: `POST /api/v1/spec-versions/{specVersionId}/check`. It ends the link and replies at once.
4. Ask how it went: `GET /api/v1/spec-versions/{specVersionId}`. The `state` goes from `checking` to `ready`, or to `failed` with a list of what has to change. A version that failed takes another file: start it again as in step 1.

The file is YAML or JSON in OpenAPI 3.0, 3.1 or 3.2, or in AsyncAPI 3 for WebSockets, of 10 MiB at most. It is converted to what the proxies read: OpenAPI 3.2 without comments, descriptions, examples and the like. `changes` says what is different. A version that is ready never changes.

To download one, ask for a link: `POST /api/v1/spec-versions/{specVersionId}/download-link` with `{"file":"original"}` for the file as it came, `{"file":"converted"}` for what the proxies read, or `{"file":"joined"}` for the original as one file when it was imported in several. `curl -fOJ URL` then saves it. A link that starts with `/` belongs to this server, so put its address in front. The link needs no login and works for 15 minutes, so keep it to yourself. The original is a zip archive when the spec was imported in several files, or in one that names itself by its address.

To see what changed since an older version, ask `GET /api/v1/spec-versions/{specVersionId}/differences?from={olderVersionId}`. The reply has every change once, those that may break a program first, with the calls it touches. The page has a button for it, What changed.

The checks run inside the server, one at a time. The check of the largest spec of our catalog, Stripe's, takes 2 seconds and 270 MB of memory. A file that is far larger than those of vendors is refused before its check. That does not stop every file made to do harm, so for now make admins only of users you trust.

## Apis and integrations

An integration is one of your customers with the APIs of vendors it uses, such as a shop on your platform that takes payments with Adyen. An api is one of those APIs: a name, its host names, and one version of a spec. Proxies get the apis with their config, and ask about an integration the first time an app sends its ID: [how](../../docs/connect-a-proxy.md#asking-about-integrations).

The browser app has a page for each. Your platform can register its customers from a program with an [API key](#api-keys) that may do `apis:write` and `integrations:write`:

1. Add the api once: `POST /api/v1/apis` with `{"name":"adyen-live","hosts":["checkout-live.adyenpayments.com"],"specVersionId":"..."}`. To move it to a new version of the spec, send the same with that version to `PUT /api/v1/apis/{apiId}`. It is live at once.
2. Register each customer: `POST /api/v1/integrations` with `{"name":"Local Hobby Inc, Adyen","apiIds":["..."],"tags":{"env":"prod"}}`. The `id` in the reply is the integration ID, which the app sends as the user name of the proxy: `HTTPS_PROXY=http://ID:x@your-proxy:8080`. Keep it with your customer.

`tags` may be left out. With them, only proxies that have all of these tags know the integration.

A name is used once in an organization. When it is taken, the reply is 409 and its `existingId` is the ID of the integration that has it. So when no answer came, send the same again. Two of your customers may have the same name, so put something of your own in it, such as your customer number: else one gets the ID of the other.

`GET /api/v1/integrations` lists them by name, 100 at a time. `search` finds a part of a name or a whole ID, `apiId` those that use one api. The reply has `next` when there are more: give it as `after` for the next ones.

## API keys

A program calls the API with an API key, in place of a login. An admin makes it on the page API keys, for one organization. They choose what it may do, and a last day if it should end. The key is shown once. The program sends it with each call:

```
Authorization: Bearer hotline_api_...
```

What a key may do is a list of capabilities, and none includes another:

| | Read | Write | Delete |
| --- | --- | --- | --- |
| Integrations | `integrations:read` | `integrations:write` | `integrations:delete` |
| Apis | `apis:read` | `apis:write` | `apis:delete` |
| Specs | `specs:read` | `specs:write` | |
| Proxies | `proxies:read` | | |
| Proxy configs | `proxy-configs:read` | `proxy-configs:write` | `proxy-configs:delete` |

Only users can manage users, proxy tokens and API keys. The [API's documentation](https://hotlinehq.github.io/hotline/reference/control-plane-api/) names the capability of each call. A call without it gets a 403 that names the capability. A key that is wrong, deleted or has ended gets a 401.

To swap a key, make a second one, move the program to it, and delete the first. The page shows when each was used last, to within a minute.

## Flags

Every command takes one of the first two flags. The URL and the password are no flags themselves, as every user of the machine could read them there.

| Flag | Default | What it does |
| --- | --- | --- |
| `--database-url-env` | | the environment variable that holds the database's URL |
| `--database-url-file` | | the file that holds the database's URL |
| `--email` | | `create-server-admin`, `password-link`: the user's email address |
| `--login-name` | | `recovery-codes`: the short name of the organization, from its login address |
| `--password-env` | | `create-server-admin`: the environment variable that holds their password |
| `--password-file` | | `create-server-admin`: the file that holds their password |
| `--address` | `127.0.0.1:8090` | `run`: where the browser app and the admin API listen |
| `--opamp-address` | `127.0.0.1:4320` | `run`: where proxies connect, at the path `/v1/opamp` |
| `--opamp-url` | | `run`: the public address proxies reach `--opamp-address` at, such as `wss://hotline.acme.example/v1/opamp`. The browser app puts it in the command that starts a proxy; without it, the app guesses and asks |
| `--google-client-file` | | `run`: the JSON file of a Google client, [to log in with Google](#logging-in-with-google) |
| `--secrets-key-env` | | `run`, `change-secrets-key`: the environment variable that holds [the key for secrets](#a-key-for-the-secrets-of-organizations) |
| `--secrets-key-file` | | `run`, `change-secrets-key`: the file that holds it |
| `--old-secrets-key-env` | | `run`, `change-secrets-key`: the environment variable that holds the key before that one |
| `--old-secrets-key-file` | | `run`, `change-secrets-key`: the file that holds it |
| `--shutdown-timeout` | `25s` | `run`: how long a stop waits for the calls that are under way |

`run` stops on `SIGTERM` or `SIGINT`, at once on a second one, and logs JSON lines to standard error. When `OTEL_EXPORTER_OTLP_ENDPOINT` names an OpenTelemetry collector, such as `http://127.0.0.1:4318`, the log goes there too, over HTTP, and so does [the number of proxies](#an-alarm-when-a-proxy-has-a-problem); [the other variables](https://opentelemetry.io/docs/specs/otel/protocol/exporter/) of OpenTelemetry's exporter work as well, but for the protocol: it is always HTTP. Exit codes: 0 done or stopped as asked, 1 failed, 2 wrong command line.

## An alarm when a proxy has a problem

When there is a collector, `run` sends it one metric every minute, `hotline.control_plane.proxies`: how many connected proxies each organization has in each state. Its attributes are `organization.id` and `state`, one of [the states the app shows](../../docs/connect-a-proxy.md). A state without proxies is sent as 0, so an alarm ends once the proxies are fine again. An organization without connected proxies sends nothing.

An alarm for Prometheus or Grafana, where the names have underscores:

```
max by (organization_id, state) (hotline_control_plane_proxies{state=~"orphaned|failed|refused"}) > 0
```

Several copies of the control plane on one database all send the same numbers, so take their `max`, as here, and never their `sum`. `OTEL_METRIC_EXPORT_INTERVAL` changes how often the numbers go out, in milliseconds. A collector that takes logs only refuses the numbers, and the control plane warns each time: name it with `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` instead, such as `http://127.0.0.1:4318/v1/logs`, and no numbers are sent.

## Changing the database's tables

1. Add the next file to [`internal/postgres/schema`](internal/postgres/schema), such as `00002_links.sql`, starting with `-- +goose Up`. Never change a file that was released. Until the first release there is one file, `00001_accounts.sql`: change that, and make your own database anew.
2. The version before must work with the new tables, and this version with the old ones, as both run during an update. Add a column in one release and need it in the next.
3. A command that runs in no transaction, such as `CREATE INDEX CONCURRENTLY`, gets a file of its own, starting with `-- +goose NO TRANSACTION`. When it fails, PostgreSQL may keep a broken index: drop that by hand before `migrate` runs again.

## The tests

There are two suites. `make test-control-plane` needs no database: everything but the PostgreSQL adapter is tested on the store in memory (`internal/inmemory`). `make test-postgres` has the tests of the adapter, and of the program with a real database. They carry the build tag `postgres` and need a PostgreSQL 19 on port 54318, with the user `postgres` and no password. `make postgres` starts one in Docker, which keeps nothing once it stops:

```
make test-control-plane
make postgres
make test-postgres
docker stop hotline-test-postgres
```

A run of `make test-postgres` makes a database with a random name and migrates it first, and each test gets a copy of it, so runs side by side do not collide. `make cover-control-plane` counts both suites. In CI the workflow starts the PostgreSQL as a service.

## Adding an operation to the admin API

1. Write it in [`internal/adminapi/openapi.yaml`](internal/adminapi/openapi.yaml). Give it an `operationId`, a `summary`, its `security` (`[]` for none, `[{ session: [] }]` for users who are logged in, or `[{ session: [serverAdmin] }]`; for a call inside an organization, `[{ session: [viewer], organization: [] }]` or `[admin]` there), one reply and `default: { $ref: '#/components/responses/Problem' }`.
2. Run `make api-code` at the top of the repository. When the file holds a rule the templates do not know, it stops and the message says which.
   The tests in `internal/adminapi/safety_test.go` are made from the file, so the new operation is tried at once with no session, with too small a role and from another organization. For that a request body needs an `example`, but for a file.
3. Write a failing test in `internal/adminapi`, then the method the generated `Operations` interface asks for. To answer with an error the caller should read, return an `*operation.ProblemError`. Any other error becomes a 500 that tells the caller nothing, and goes to the log.

The templates are in `internal/operation/templates`, and `internal/operation/sampleapi` is a sample file that uses every rule they know, for the tests.
