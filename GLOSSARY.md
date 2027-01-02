# Glossary

Hotline is a proxy that sits between a company's apps and the outside APIs they pay for. It forwards every call unchanged, and on the side it checks the call against the vendor's spec, times it and writes down how it went, so the company can later show what the vendor really delivered.

## Who and what is involved

**Vendor**:
A company outside whose API the apps call over HTTP, such as Stripe or AWS.
_Avoid_: upstream, provider, third party

**App**:
A program of the customer's that calls a vendor through the proxy, usually without any change to its code.
_Avoid_: client, service, caller

**Operator**:
The person who writes the config and the vendor specs, and runs the proxy.
_Avoid_: admin, user

**Api**:
One vendor API as the config knows it: a name under `apis`, the vendor host names it covers, and the spec that describes it. Written once and shared by every integration that uses it. An organization keeps its apis on the control plane too, with the same meaning; there it points to one exact version of a spec.
_Avoid_: vendor api (in prose it is fine; in the config the word is `api`), endpoint, service

**Integration**:
One app's entry in the config: its integration ID, the apis it may call, and its own settings. On the control plane it is one customer of the organization with the apis it uses, such as a shop that takes payments with Adyen, a name for users, and tags that say which proxies know it.
_Avoid_: tenant, client, app (the app is the program; the integration is its entry)

**Integration ID**:
The name an app sends in the user name part of `Proxy-Authorization: Basic`, which tells the proxy which integration a call belongs to. In a config file you choose it; the control plane makes it, a UUID of version 7.
_Avoid_: app ID, client ID, fingerprint key

**not-passed**:
The reserved integration whose settings and ledger chain are for calls whose integration ID is missing or unknown, and whose settings are also for hosts outside the integration's apis. Its calls get a minimal record and no spec checks.
_Avoid_: unknown, default integration, anonymous

**Integration state**:
What a record says, in `hotline.integration.state`, of a call that is not known to be of an integration: `not_passed` (the app sent no ID), `not_known` (nobody knows the ID) or `not_confirmed`. A call of a known integration has none.
_Avoid_: confirmed flag

**not confirmed**:
Said of a call whose integration ID the control plane could not confirm in time, because the proxy stopped first or too many calls waited. Its record has the ID that the app sent, the state `not_confirmed`, and no spec checks. In the ledger such calls share one chain, `not-confirmed`.
_Avoid_: unknown, pending, unresolved

## Calls and how apps reach the proxy

**Call**:
One request from an app to a vendor and the vendor's response, as it passes through the proxy.
_Avoid_: request (that is only the app's half; the vendor's half is the response), transaction, exchange (the name of the spec package's type)

**Response**:
The vendor's answer to a call, the same word HTTP, Go, OpenTelemetry and OpenAPI use.
_Avoid_: reply, answer

**Ingress**:
A way an app reaches the proxy. There are six: forward proxy, vendor URL in path, Host header, CONNECT, transparent, and capture.
_Avoid_: door, entry point, mode

**Key exchange**:
How the two ends of a TLS connection agree on a secret key. The proxy takes the ones mixed with ML-KEM (built to stay safe against a quantum computer), and plain P-384 only as a fallback with apps and vendors. In code it is a `curve`, as Go (`tls.CurveID`) and the standard attribute `tls.curve` name it.
_Avoid_: group

**Forward proxy ingress**:
The app puts the full vendor address in the request line, as with a classic HTTP proxy.
_Avoid_: HTTP proxy mode, plain proxy

**Vendor URL in path ingress**:
The app puts the whole vendor address after the proxy's own address, such as `/https://api.stripe.com/v1/...`.
_Avoid_: path ingress, URL rewrite

**Host header ingress**:
The app calls the proxy with a plain path and names the vendor in the `Host` header, or in `:authority` over HTTP/2.
_Avoid_: virtual host ingress

**CONNECT ingress**:
The app asks the proxy for a tunnel with `CONNECT`, as `HTTPS_PROXY` makes it do, and the proxy reads the calls inside by interception.
_Avoid_: tunnel ingress, HTTPS proxy

**Transparent ingress**:
Connections that a firewall or network rule sends to the proxy without the app knowing, which carry no `CONNECT`. Handled on a listener with the `transparent` part.
_Avoid_: intercept ingress, `listen.intercept` and the Go type `Intercept` (the old names), transparent redirect (the older plain-HTTP form of it)

**Capture ingress**:
Connections that the macOS helper, Hotline Capture, picks out of chosen Mac apps and hands to the proxy as a `CONNECT` over a socket file, with the capture headers. Handled on a listener with the `capture` part.
_Avoid_: Mac ingress, `listen.capture` (the old name)

**SOCKS5 ingress**:
The app greets the proxy in SOCKS5, as `HTTPS_PROXY=socks5h://...` makes a Go app do, names a host and port, and then sends its own bytes there. Handled on a listener with the `socks5` part.
_Avoid_: SOCKS ingress (it says no version), SOCKS proxy (alone)

**Hotline Capture**:
The small macOS app and system extension, built in its own repository, that does the picking out for the capture ingress.
_Avoid_: capture app, capture helper, the extension (alone)

**Capture headers**:
The `Hotline-Capture`, `Hotline-Capture-Pid` and `Hotline-Capture-Program` headers on a captured `CONNECT`: the version of the contract, and which program on the Mac made the connection. Believed only on a capture listener.
_Avoid_: capture metadata

**Interception**:
The proxy posing as the vendor inside a `CONNECT` tunnel or a redirected connection: it shows the app a certificate for the vendor's name, signed on the spot, so it can read each call, and opens its own TLS connection to the real vendor.
_Avoid_: man in the middle, decryption, intercept (as the name of an ingress)

**Passthrough**:
A host, or a whole connection, that the proxy relays untouched, without interception and without reading it, such as a host whose app pins its certificate. The record says `hotline.intercept.mode=passthrough`.
_Avoid_: bypass, skip, blind tunnel

**TLS origination**:
The proxy starting the encryption to the vendor itself, so an app may send plain `http` and the vendor still gets `https`. On by default.
_Avoid_: TLS upgrade, HTTPS rewrite

**Address guard**:
The check that refuses calls to loopback and private addresses unless an api sets `allowInternalIPs`.
_Avoid_: internal guard, SSRF filter, firewall

**Panic catcher**:
What runs the proxy's own work on what an app or a vendor sent, such as a spec check, so a panic (Go stopping on a bug) fails only that work and the proxy goes on. It logs and counts each panic it catches. Code: `internal/panics`.
_Avoid_: guard, recover wrapper

**WebSocket session**:
What follows a call that the vendor answered with `101 Switching Protocols`: messages both ways on the same connection. It gets a session record of its own when it ends.
_Avoid_: socket, stream

## Config and running the proxy

**Config**:
The one file, `hotline-proxy.yaml`, that says what the proxy listens on, which apis and integrations exist, and where records go.
_Avoid_: settings file, definitions

**Listener**:
A named port or socket file (a file on disk that programs on the same machine connect to) the proxy opens for apps, under `listeners`. Its parts (`tls`, `connect`, `transparent`, `capture`) say what it takes; with no part it is a forward proxy port.
_Avoid_: port (a listener may be a socket file), `listen` (the old section), endpoint, Unix socket

**Admin port**:
The proxy's own port for health checks (`/livez`, `/readyz`), set in the `admin` section. Never the profile pages: only `--profile-address` serves them, at an address of their own. Never a listener, so apps cannot reach it by accident.
_Avoid_: management port, metrics port

**Cert**:
A named certificate and key pair under `certs`, each read from a file, a variable or a secret store; or **issued**, when a secret store makes a certificate for each site or key that needs one. Where it is used, `mode` says whether it is shown as it is (`serve`) or used as a certificate authority (`sign`): a certificate whose key signs a new certificate for each vendor name, which the apps must trust.
_Avoid_: issuer, in both its meanings: our signing pair (the old `issuers` section) and the authority that signed a vendor's certificate. Say "certificate authority", with "our" or "the vendor's" in front. Also avoid: CA cert, keypair

**Secret store**:
A service outside the proxy, named under `secretStores`, that the proxy itself logs in to for secret values and certificates. OpenBao is the first kind.
_Avoid_: issuer, vault (ours is the place for the hourly key), provider, backend

**Fallback**:
The entry of `certs` that signs in place of an issued one while its secret store is down. It never signs what the store refuses.
_Avoid_: backup, secondary

**Config reload**:
Reading the config, specs, overlays, keys and certs again while running, every few seconds, at once on a `HUP` signal, or when the control plane sends a new config, without dropping calls. Only the parts that changed are started again: a listener whose port and kind stay keeps its port.
_Avoid_: hot reload, refresh, restart

**Idle**:
A proxy whose config has no listeners, written `listeners: {}`: it runs and takes no calls until a config with listeners comes. It is alive but not ready in its health checks.
_Avoid_: standby, paused, disabled, inactive

**Proxy config**:
On the control plane, what proxies listen on, where they send their records and which certificates they have, in versions. It goes to every proxy that has all its tags. The config file a proxy gets is made of it and of the apis that its integrations use.
_Avoid_: global config, settings profile, template

**Orphaned**:
A proxy that runs a config from the control plane while no proxy config is for its tags any more. It keeps what it has, and gets no changes.
_Avoid_: idle (that one never had a proxy config, or was told to take no calls), stale, detached

**Control plane**:
A server that hands each proxy its config, in place of a config file, and hears back whether the proxy applied it and whether it is healthy. The proxy reaches it with the `--opamp-` flags. It never sends secrets: a secret in its config is only a name, `{ env: NAME }`, `{ file: path }` or a place in a secret store, that the proxy looks up itself.
_Avoid_: management server, config server, fleet manager

**Browser app**:
The control plane's pages, for its users. The control plane's program serves it, and it uses the admin API like any other program. Its login is a small page of its own.
_Avoid_: UI, frontend, console, dashboard

**Admin API**:
The control plane's HTTP API, for the people who run proxies and for their programs. Its OpenAPI file is written first and its Go code is made from it.
_Avoid_: management API, REST API (say what it is for, not its style)

**Organization**:
A company or a team on the control plane, with its own users, proxies, specs and configs. Nothing of one organization is shown to another. A call of the admin API names it in the header `X-Org`.
_Avoid_: tenant, account, workspace, org (but for that header)

**User**:
Someone with an account on the control plane: one email address, and one account for all their organizations.
_Avoid_: person, account. A user of a database or of a machine is called that in full.

**Server admin**:
The first user, made with `hotline-control-plane create-server-admin`, who creates the organizations. They see inside an organization only when they are a member of it. They can make themselves its first admin, only while it has no members.
_Avoid_: superuser, root, owner

**Login with Google**:
A user says who they are with their Google account in place of a password. Whoever runs the control plane sets it up with a client file: the JSON file from Google that lets the control plane ask.
_Avoid_: social login, single sign-on

**Login service**:
An organization's own service that says who its users are, such as the one of their company. It speaks OpenID Connect. Once an admin switched it on, the organization opens only with a login through it, or with a recovery code. Login with Google is something else: it is for the whole control plane.
_Avoid_: identity provider, IdP, single sign-on

**Short name**:
What an organization is called in the address where its users log in, `/login/NAME`, once it has a login service. An admin picks it, and no two organizations have the same.
_Avoid_: slug, tenant, alias

**Recovery code**:
What lets an admin into an organization once while its login service is broken, together with their email. There are ten, shown once when the login service is switched on. Whoever runs the control plane makes new ones with `hotline-control-plane recovery-codes`.
_Avoid_: backup code, password link

**Session**:
The time a user is logged in to the control plane, in one browser. The browser holds its token in a cookie: a text that says who the user is, signed by the control plane, which gives the browser a new one every 10 minutes.
_Avoid_: login (that is what starts one)

**Session key**:
What the control plane signs the tokens of sessions with, for 12 hours. All its copies share it through the database.
_Avoid_: signing key alone (the proxy's records have one too)

**Secrets key**:
What the control plane encrypts the secrets with that an organization gives it. Whoever runs the control plane makes it and gives it at start. It is never in the database.
_Avoid_: master key, encryption key alone

**Caller**:
Who makes a call to the admin API, as the token of their session says: the user, and whether they are the server admin.

**Member**:
A user in an organization, with a role there: an admin changes everything in it, a viewer changes nothing.
_Avoid_: collaborator, seat

**Invitation**:
What lets one person join an organization, with a role, once and within 24 hours. The admin who makes it gets a token to pass on by hand, as the control plane sends no email.
_Avoid_: invite (as a noun), signup link

**Password link**:
A one-time token with which a user sets a new password within 24 hours. An organization's admin makes it, or whoever runs the control plane does, with `hotline-control-plane password-link`.
_Avoid_: reset token, recovery code (that is for an organization with its own login service)

**Schema**:
The tables of the control plane's database. It is made, and changed for a new version, by `hotline-control-plane migrate`, one numbered file after another. An API's or a config's JSON schema is always called that in full.
_Avoid_: migration (say "schema file" for one step)

**Operation**:
One method on one path of the admin API, such as `GET /livez`, the word OpenAPI uses.
_Avoid_: endpoint, handler

**Problem**:
An error reply of the admin API, written as RFC 9457 says: a title, a status, a sentence, and the places of the request that break a rule.
_Avoid_: error response, fault

**OpAMP**:
The OpenTelemetry project's open protocol for a control plane to manage programs like collectors and proxies: it sends config files and gets status back. The proxy speaks it over WebSocket, and falls back to plain HTTP asked every 5 seconds.
_Avoid_: agent protocol

**API key**:
What a program calls the admin API with, in place of a login. An admin makes it for one organization, says what it may do with capabilities, and may give it an end. The program sends it as `Authorization: Bearer KEY`. It is not a proxy token, which lets proxies connect, and not the ID of an integration, which apps give to a proxy.
_Avoid_: access token, service account, personal access token

**Capability**:
One thing that an API key lets a program do, such as `integrations:write` or `proxy-configs:read`. None includes another. In the code, a key's capabilities belong to an access policy, which the key points to; for now each key has one of its own and users do not see it.
_Avoid_: scope, permission, right (a user has a role, not capabilities)

**Proxy token**:
What lets proxies connect to the control plane, as one organization's. An admin makes it and gives it to the proxies with `--opamp-token-env` or `--opamp-token-file`; many proxies may use the same one. It may name tags its proxies must have. It is not an API key, which is for programs that call the admin API.
_Avoid_: agent token, registration token, enrollment key

**Tags**:
Name and value pairs a proxy tells the control plane about itself, given with `--opamp-tag name=value`, such as `env=prod` or `region=eu`. The control plane picks which config a proxy gets by its tags, much as a build runner is picked by its labels. A proxy config, a proxy token and an integration name the tags a proxy has to have; none means any proxy. An environment, such as production, is a tag and nothing more.
_Avoid_: labels (those are the `records.transform` labels on records), selectors

**Disk queue**:
The part of an OTLP exporter's queue kept as files in `queueFolder`, at most `queueDisk` bytes. Every OTLP exporter has one. It is used when the memory queue is full, and stays in use until it is empty. An item leaves it only after the collector accepts it.
_Avoid_: spool, spill file, buffer, segment

**Own telemetry**:
Numbers about the proxy itself (calls in flight, queue lengths, drops), sent only when the `telemetry` section names a collector.
_Avoid_: proxy metrics, internal metrics, self-monitoring, "the `telemetry` destination" (say "the `telemetry` section": it is not an exporter)

**Observability source**:
The backend an organization's proxies send records, traces and metrics to, which the control plane asks questions of, such as how many calls a second each proxy made. One per organization. Each kind of backend is reached through an adapter. It has a push address, where the proxies' OTLP exporter sends all three, and three parts, metrics, logs and traces, each an address where the control plane reads that kind back.
_Avoid_: data source, telemetry backend

**Query**:
One question asked of the organization's observability source, sent to `POST /api/v1/queries`, such as the calls a second of a page of proxies. In the code it is an `observability.Question`.
_Avoid_: raw query, PromQL (no backend's own query language passes through)

## Checking calls against the vendor's spec

**Spec**:
Our copy of a vendor's OpenAPI description, which the proxy reads to find a call's route, check it and know what to hide.
_Avoid_: schema (that is one part of a spec), contract, definition

**Spec version**:
One file of a spec in the control plane, uploaded or imported from a web address, as it came (a zip archive when the spec is split over several files) and, when that was not just what the proxies read, as it was converted, with an id and a number that counts from 1. Once it is checked and ready it never changes; a changed spec is the next version. Code: `specs.Version`.
_Avoid_: revision, and the version a vendor writes inside the file

**Base path**:
The path part of a spec's server address, such as `/v1` in `https://api.x.com/v1`, put in front of every route. The host part is never used, as the config names the hosts.
_Avoid_: server path, prefix, root

**Mark**:
A field of our own in a spec, whose name starts with `x-hotline-`, for what plain OpenAPI cannot say. Marks live only in specs and overlays, never in the config.
_Avoid_: annotation, extension, tag

**Overlay**:
A small file that changes a spec as it is loaded, so one api can add its own details (a queue, a message schema) to a shared vendor spec.
_Avoid_: patch, override

**Route**:
The operation in the spec that a call matches, shown in the record as its URL template, such as `/v1/customers/{customer}`.
_Avoid_: endpoint, path (the path is the call's real address)

**Action**:
For vendors that send every call to the same path, such as AWS's older APIs, the name of what the call does, read from a header or body field and used to pick the route.
_Avoid_: operation, command

**Spec check**:
Checking one side of a call, the request or the response, against the spec. It runs beside the call on a worker and never holds it up. The `checks` list on an api says which parts are checked: path, query, headers, cookies, body, status, response headers, response body, and a WebSocket's messages.
_Avoid_: validation (used for the config, by `hotline-proxy validate`), verification (used for the ledger), schema check

**Webhook address**:
An address a vendor gives an app to post messages to, such as a Slack incoming webhook, `https://hooks.slack.com/services/T000/B000/XXXX`. The address is itself the secret (see decision 39 in `docs/decisions/spec-checks.md`).
_Avoid_: hook URL, webhook (alone, it also means the vendor calling the app)

**Body copy**:
The copy of a request or response body that the proxy keeps, up to a size limit, for spec checks, while the body itself streams on untouched.
_Avoid_: buffer, captured body

**Message schema**:
One kind of WebSocket message, written as in AsyncAPI 3 in the spec's `components/x-async-api/messages`, and listed by an operation under the `x-async-api` mark on the operation that answers `101`. Its payload is a schema in `components/schemas`, whose `x-hotline-match` fields name a message.
_Avoid_: AsyncAPI document (not used), channel, message type

**Message operation**:
One exchange of a WebSocket as the spec's `x-async-api` lists it, such as `toolCall`: the messages one side sends and, in its `reply`, those the other side sends back. Each message schema belongs to exactly one. Not the route's OpenAPI operation, which is the call that opens the WebSocket.
_Avoid_: exchange, pair

**Message role**:
What a message is within its operation, found from the spec: `request` (its operation has a reply), `reply` (it is in a reply), `answer` (it has a correlation id but no operation's reply holds it) or `push` (tied to no request).
_Avoid_: message type, kind

**Correlation id**:
The one field of a WebSocket message, named by its `correlationId`, that a request and its replies share, such as Kraken's `req_id`. Recorded as `messaging.message.conversation_id`. The proxy only writes it down; it pairs nothing.
_Avoid_: pair id, id tuple

**Spec check line**:
Where spec checks wait when every worker is busy. Its memory is capped by `specChecks.queueMemory`; past the cap the oldest waiting checks are skipped, never the call.
_Avoid_: backlog, check queue

**Branch note**:
What a spec's discriminator says, handed to the schema check as plain JSON under `x-hotline-branch`: the field that tells the branches of a oneOf or anyOf apart, and which branch each of its values means. It only chooses which problems are reported when the choice fails, never whether a call passes.
_Avoid_: discriminator (the OpenAPI word, used only in spec)

**Form part**:
One part of a `multipart/form-data` request body, such as an upload's audio file or its `model`: a text part or a file part. The proxy reads the parts one at a time as the body passes. In Go, `spec.FormPart`.
_Avoid_: part, used alone (a part of a call is its path, query, headers or body)

**File part**:
A form part whose property the spec calls a file, with `format: binary` or a `contentMediaType`. It is counted and its type checked, never read or kept; the record lists it in `hotline.request.files`.
_Avoid_: attachment, upload (the whole call is the upload)

**Text part**:
A form part that is not a file part. Each property's text parts are checked against its schema, as a form is (`TextPart`), unless the property is sent as JSON.
_Avoid_: field (in prose fine; a field is a place in a JSON body)

**JSON part**:
A text part of a property the spec says is sent as JSON: its encoding lists a JSON type, or it is an object or a list of objects with none. It is read as JSON and checked against the property's schema (`JSONPart`), such as `session` when OpenAI starts a voice call.

## What the proxy writes down

**Record**:
The one entry the proxy writes per call, with everything known about it, sent as an OpenTelemetry log record named `hotline.request`. The proxy judges nothing; a record only says what happened.
_Avoid_: request record, call record (in prose; fine as an attribute name), log line, event, verdict

**Full record**:
The record of a call whose integration ID is known and whose host is in that integration's apis: with route, checks and redacted details.
_Avoid_: rich record, detailed record

**Minimal record**:
The record of every other call: not-passed calls, hosts outside the integration, and calls the proxy refused. It has body sizes but no checks and no route.
_Avoid_: short record, partial record, empty record

**Session record**:
The record of a WebSocket session, written when it ends: bytes each way, how long it was open, and, when its messages are read, how it ended and its pings and pongs. It is not counted as a call.
_Avoid_: second record

**Message**:
One WebSocket message after the `101`, which may come in several frames (a frame is one piece of a message, with a short header). Pings, pongs and close messages are control frames, not messages.
_Avoid_: frame (that is a piece of a message), event, packet

**Message record**:
The record of one message of a WebSocket session, `hotline.websocket.message`, with its index, direction, name, sizes, ids and spec check. It is not counted as a call.
_Avoid_: message event, frame record

**Streamed response**:
A response sent as a series of stream items while the vendor works, such as Server-Sent Events, JSON Lines or a JSON sequence, whose spec gives its media type an `itemSchema`. The call ends when its headers reach the app; what follows is the stream.
_Avoid_: streamed reply, chunked response

**Stream item**:
One piece of a streamed response, checked on its own against the `itemSchema`: for Server-Sent Events, one event with data, ended by a blank line; for JSON Lines, one line that is not empty; for a JSON sequence, one record, started by the record separator (byte 0x1E).
_Avoid_: item on its own (too general), chunk (that is how the bytes happened to arrive), message (that is a WebSocket's)

**Stream record**:
The record of a streamed response, `hotline.stream`, written when it ends: its stream items, how many broke the spec, its bytes and their hash, how long it was open, and whether it ended whole or was cut. It is not counted as a call.
_Avoid_: second record

**Stream item record**:
The record of one stream item of a streamed response, `hotline.stream.item`, with its index, size and spec check. It is not counted as a call.
_Avoid_: event record, chunk record

**Probe**:
A check of a vendor's host and port after calls to it fail to connect: DNS, the path trace (when the port gives no answer), the TCP connect and TLS, to say which side of the connection the problem is on. One record (`hotline.probe`) and one trace each, shared by every integration calling that host and port, and backing off while the failures go on.
_Avoid_: diagnosis, health check (that is `/livez` and `/readyz`), connection check (a check is a spec check)

**Path trace**:
The part of a probe that sends packets which may cross only 1 router, then 2, and so on, over TCP and UDP, to see how far the packets get towards the vendor, as `traceroute` does. Each packet is a `hop` span.
_Avoid_: traceroute (the tool), path probe (the whole probe is the probe)

**Trace**:
A call's steps as OpenTelemetry spans (DNS, connect, TLS, first byte and the rest), each with its start and end. The timings live here.
_Avoid_: timings record, span list

**Level**:
The severity on each record (INFO, WARN, ERROR), so a log tool can show which calls went wrong.
_Avoid_: log level (that is the proxy's own log, set with `--log-level`), severity (in prose)

**Redaction**:
Hiding a value from a record by writing `REDACTED` in its place. Path and query values are hidden unless the spec marks them safe; login headers are always hidden.
_Avoid_: masking, scrubbing, anonymising

**Body field**:
One value from inside a body (or a call header) that the spec marks with `x-hotline-record`, copied into the record because it is safe and helps find a call, such as an order number. The record holds it under `hotline.recorded.` and the name the mark gives, such as `hotline.recorded.rpc.method`.
_Avoid_: extracted field, tag

**Full content**:
With `content: full` on an integration, file exporters get every header and the bodies of its calls, with the values the spec marks secret, and logins, still redacted. Never sent over OTLP.
_Avoid_: debug mode, raw dump, full record (that is a different thing)

**Exporter**:
One place that records and traces are sent to, listed under `exporters`: `otlp`, `file` or `console`. Each has its own queue, so a slow one never holds up the calls or the others.
_Avoid_: sink (the group of all exporters is `export.Exporters`), destination (in prose and in code names, such as `fileDestination`), output, backend, collector (that is the server an `otlp` exporter sends to)

## Evidence ledger

**Evidence ledger**:
The proxy's way of making records provable: each record carries a hash (a short value that changes when any byte of the record changes), and every few seconds the hashes of each integration's records go into a signed batch that points to the batch before.
_Avoid_: signatures (the old signed records, replaced), audit log; for the hash: digest, checksum, fingerprint (Hotline's later Witness service uses that word for a batch)

**Record id**:
A record's `log.record.uid`, OpenTelemetry's id for one log record: a UUID version 7 made once, before the record's hash, so it is the same in every copy and a reader can drop a record sent twice. Every record has one, batch records and batch certificate records too.
_Avoid_: uid in prose, record hash (that is the hash), batch id, "the record's ID" for the integration ID

**Batch**:
One integration's record hashes from one time window, put in a tree whose top the ledger signs with the vault's key, and which holds the top of the batch before, so a missing batch shows.
_Avoid_: block, bundle, chunk

**Batch record**:
The record that closes a batch, `hotline.ledger.batch`: the batch, signed once by the ledger, the same for every exporter. It is not a record in the sense of one entry per call.
_Avoid_: drop record (a separate record it once replaced), batch log

**Batch certificate**:
The certificate of the hourly key that signs the batch records, naming the service and the key's hour, and marked "not an authority". Signed by the key itself, so it vouches for nothing outside the folder, or by the authority `ledger.signing.cert` names, on the proxy's machine or in a secret store. Kept, with the authorities above it, in a **batch certificate record**, `hotline.batch_certificate`, one for each hourly key, which each batch record points to by its fingerprint, `tls.server.hash.sha256`.
_Avoid_: cert, key certificate

**Authority**:
A key whose job is to vouch for other keys by signing their certificates. A batch certificate record's `tls.server.certificate_chain` holds, after the batch certificate, the ones above it, the one that signed it first, up to a **root authority**: the top one, which the person checking chooses to trust.
_Avoid_: CA (spell it out), issuer, chain

**Signer**:
What the vault hands the ledger for one batch: it signs all of the batch's digests in one go, and gives the certificate and the authorities that the batch certificate record keeps. It prints as `redacted`.
_Avoid_: key (the signer may sign with a key held elsewhere), signing key

**Copy**:
One exporter's records and batch records, as a file exporter's folder holds them. `verify` checks one copy, and says whose it is.
_Avoid_: backup, replica, duplicate

**Vault**:
The proxy's in-memory place for the key batches are signed with. It makes a new key at start and every hour, never writes it anywhere, and hands the ledger a signer for it once for each batch.
_Avoid_: keyring, key store, key keeper

**Chain**:
The line of batches of one integration, each pointing to the one before.
_Avoid_: log, sequence

**Verify**:
`hotline-proxy verify`: checking a folder of records against their hashes, chains and signatures, with no secret, config or network.
_Avoid_: validate (that checks a config), audit, check (that is a spec check)

## Building and testing

**Slice**:
A small piece of the proxy built end to end, tests first.
_Avoid_: milestone, phase, sprint

**System under test**:
The whole proxy program as tests drive it, through its ingresses, with fake vendors and a fake collector at its edges.
_Avoid_: unit, component under test

**Fake vendor**:
A small server in the tests that plays a vendor, so tests never call a real one.
_Avoid_: mock, stub
