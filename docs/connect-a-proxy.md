# Connecting a proxy to the control plane

A Hotline proxy can get its config from Hotline's control plane instead of a file. It connects, is listed, and gets the proxy config that fits its tags. How to make one: [proxy configs](../src/hotline-control-plane/README.md#proxy-configs). Until there is one, the proxy is idle and takes no calls. How to run the control plane: [its README](../src/hotline-control-plane/README.md).

## Three steps

The browser app leads through these under "Add a proxy". By hand:

1. An admin of the organization makes a **proxy token**, the secret that proxies connect with. It is shown once.

   ```
   POST /api/v1/proxy-tokens
   X-Org: ID-of-the-organization

   { "name": "prod sidecars", "tags": { "env": "prod" } }
   ```

   With `tags`, only a proxy that has each of them, with the same value, may use the token. It may have more tags.
2. Start the proxy with the token in a file, and with its tags. Many proxies may share one token.

   ```
   hotline-proxy run --opamp-server wss://hotline.acme.example/v1/opamp --opamp-token-file token --opamp-tag env=prod
   ```
3. See it in the list: `GET /api/v1/proxies`, with the same header.

## The address

Proxies connect on a port of their own, `127.0.0.1:4320` unless `--opamp-address` says otherwise, at the path `/v1/opamp`. The control plane speaks no TLS (the encryption of `https`) itself. Put something in front that does, such as a load balancer, and give proxies its `wss://` address. Tell the control plane too, with `--opamp-url wss://hotline.acme.example/v1/opamp`: the browser app then shows it to everybody who adds a proxy. A plain `ws://` address shows the token to everybody on the way, so use it on one machine or inside a network you trust. What stands in front must let WebSocket through, a connection that stays open both ways. If it does not, the proxy asks over plain HTTP every 5 seconds.

## What the list says

| State | Meaning |
| --- | --- |
| `sent` | the proxy was sent its config and has not answered yet |
| `applied` | it runs its proxy config |
| `idle` | it runs the config with no listeners, as no proxy config is for its tags |
| `orphaned` | no proxy config is for its tags any more, and it goes on with the last one it took |
| `failed` | it did not take its config and goes on with the one before; `problem` says why |
| `refused` | its tags are not those its token asks for; `problem` names the tag |

The control plane can also send how many proxies are in each state to a collector, to [raise an alarm](../src/hotline-control-plane/README.md#an-alarm-when-a-proxy-has-a-problem).

A proxy that starts again is a new line. The old one shows `connected: false`, and is forgotten after 7 days, or sooner once the organization has more than 10,000 proxies. A proxy may have up to 20 tags.

A proxy answers health checks on port 8081, on every address of its machine, unless it is started with another `--admin-address`: `/livez` says yes, and `/readyz` says no while it is idle. So a second proxy on the same machine needs an `--admin-address` of its own, or it stops at once, as the port is taken. Upgrade proxies from before 2026-12-30 before the control plane: they read the port from the config, which no longer names it.

## Asking about integrations

A config from the control plane names no integrations. When an app sends an ID that the proxy has not seen, the proxy asks. The call goes on to the vendor at once; its check and its record wait for the answer. Why: [decision 37](decisions/control-plane.md).

Both messages are custom messages of OpAMP, with the capability `io.github.hotlinehq.integrations`, and hold JSON. The proxy sends a `question` with up to 1,000 IDs:

```json
{ "ids": ["019b4c1e-7d0a-7c3e-9a51-0d6c1f2e3a4b", "019b4c1e-7d0a-7f00-8b22-5e4d3c2b1a09"] }
```

The control plane sends an `answer`, and later another by itself when one of these integrations changes:

```json
{
  "known": { "019b4c1e-7d0a-7c3e-9a51-0d6c1f2e3a4b": ["stripe", "adyen"] },
  "unknown": ["019b4c1e-7d0a-7f00-8b22-5e4d3c2b1a09"]
}
```

A known ID has the names of its apis, which the proxy's config describes. An integration of another organization, one that is deleted, and one with a tag that the proxy does not have are all `unknown`.

In the proxy's own metrics, `hotline.integration.waiting` is how many calls wait for an answer, `hotline.integration.unknown` counts calls with an ID the control plane does not know, and `hotline.integration.not_confirmed` those that could not wait for it.

## When the control plane is away

- A proxy that runs keeps its config and its calls, and takes a new config once the control plane is back. So do integrations it knows. The records of calls with an ID it has not seen wait until then; if the proxy stops first, they have the ID and say `not_confirmed` in `hotline.integration.state`.
- A proxy that starts waits for as long as it takes, and takes no calls meanwhile. It answers health checks on its admin port from the start: `/livez` says yes and `/readyz` says no.

## When it does not connect

- **The proxy says it waits for a config, and nothing follows.** The warnings after that line say why, such as an address it cannot reach or a tag the token asks for. With a wrong or deleted token the control plane answers `401` and logs `proxy token refused`.
- **`429`.** There were 100 wrong tokens from this network address within 10 minutes. The log has those 100 and none after them. Proxies with a right token still connect. Behind a load balancer all proxies have its address.
- **A token was deleted.** Its connections close within 10 seconds. The proxies keep running on the config they have, and cannot connect again.

## What we use of OpAMP

OpAMP is OpenTelemetry's protocol for managing programs from one place ([its specification](https://opentelemetry.io/docs/specs/opamp/)). We use a small part:

- the proxy says who it is: `service.version`, and its tags as the attributes OpAMP calls non-identifying, next to the Go it was built with (`process.runtime.name` and `process.runtime.version`), which the control plane keeps and shows, and does not count as tags;
- the control plane sends a config with the files of its specs, and a hash that names it, and sends the next one as soon as it changes;
- the proxy says whether it took that config, and why not;
- a proxy that the control plane does not know is asked to say everything again;
- the proxy asks about integrations, and the control plane answers, in custom messages;
- an error goes to the proxy with words for its log.

The control plane offers no packages, no commands, no connection settings, and no places to send telemetry, and the proxy takes none.
