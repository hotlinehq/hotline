# The shop on a local copy of AWS (Floci)

Runs the whole shop story, through Hotline, without an AWS account. [Floci](https://floci.io) is a free local copy of AWS (MIT licence, a Docker image, no sign-up). Terraform makes the shop's resources in it, the same ones [the README](../README.md) lists for real AWS.

```
./run.sh        # start Floci, make the resources, run the story through Hotline, stop everything
```

It needs Docker, Go, and Terraform (or OpenTofu), and the right to change `/etc/hosts` and use port 80 (it uses `sudo` when it is not root). It takes about 45 seconds, 25 of them Terraform's own waiting for queues and the stream.

## How the calls reach Floci

The shop sends each call to Hotline as plain `http` to AWS's real host name, such as `sqs.eu-west-1.amazonaws.com`. [up.sh](up.sh) makes those names point to this machine (lines in `/etc/hosts`, taken out again by [down.sh](down.sh)) and publishes Floci's port 4566 as port 80. [hotline-proxy.yaml](hotline-proxy.yaml) is the proxy's test config with `tlsOrigination: false` (plain http to the vendor) and `allowInternalIPs: true` (this machine is allowed) on every api. The account number comes from the access key, as Floci takes a key of 12 digits as the account.

## The fake Gemini Live and the fake Anthropic

The assistant talks to Gemini Live over `wss://generativelanguage.googleapis.com`. [up.sh](up.sh) points that name to this machine too, and starts [aimock](https://github.com/CopilotKit/aimock) (a scripted fake of AI vendors, pinned by digest) with the script in [aimock/shop-assistant.json](aimock/shop-assistant.json), behind a small TLS front (nginx, set up in [front.conf](front.conf)) on port 443. It makes a test certificate authority and the front's certificate in `out/tls`: Hotline opens the assistant's `CONNECT` with that certificate authority, and trusts the front through `SSL_CERT_FILE` (the system's roots plus the test certificate authority, which works on Linux). The script knows the order A-1001 only, so `run.sh` uses that order. The key is a made up one, and `run.sh` fails if it appears in `out/calls` or `proxy.log`.

Support talks to Anthropic over `https://api.anthropic.com` the same way: up.sh points that name to this machine as well, the front's certificate names both hosts, and aimock plays Anthropic's streamed Messages api on the same port, with the script in [aimock/shop-support.json](aimock/shop-support.json). Each script names the tool its app offers (`orderStatus` or `lookUpOrder`), so aimock never answers one app with the other's script. The Anthropic key is made up too, and `run.sh` fails if it appears in `out/calls` or `proxy.log`, or if any of support's stream records was cut or has a broken event.

## What a run leaves in `out/`

- `calls/calls.jsonl`: every call in full, one JSON line each, with all headers and the bodies (see [proxy-file-export.md](../../../docs/proxy-file-export.md)). Read a body with `jq -r '.attributes."hotline.http.request.body" | @base64d' out/calls/calls.jsonl`. Nothing is hidden, so keep it to test data.
- `run-shop.log` and `proxy.log`.

## Grafana Cloud

When `GRAFANA_OTLP_ENDPOINT` and `GRAFANA_OTLP_AUTHORIZATION` are set, the proxy also sends its usual records, counts and traces there (never the bodies: only the file gets those). The endpoint is the OTLP address from the Grafana Cloud portal. The authorization is `Basic ` and the base64 of `<instance id>:<token>`, a token with the write scopes for metrics, logs and traces. In the workflow they are built from the repository secrets `GRAFANA_OTLP_USERNAME` and `K6_PROMETHEUS_RW_PASSWORD` and the variable `GRAFANA_OTLP_ENDPOINT`, as the lint workflow does, never from files.

The story ends with a call, on purpose, to SQS on a port where nothing listens, so a probe shows there: Hotline checks the vendor's host and port (DNS, the TCP connect, TLS) and says which side of the connection the problem is on. In Grafana's Explore, the probe's record is `{service_name="hotline-proxy"} | event_name="hotline.probe"` in Loki, with `hotline_probe_side` and `hotline_probe_verdict` (on Floci `vendor_side` and `refused_by_vendor`); its trace is `{ name = "probe" }` in Tempo. The failed call's own record has `error_type` `connection_refused`.

## The workflow

[.github/workflows/aws-shop-floci.yml](../../../.github/workflows/aws-shop-floci.yml) runs `run.sh` and keeps `out/calls/`, `run-shop.log` and `proxy.log` as the artifact `aws-shop-floci-calls`. It starts only by hand (Actions, then Run workflow).

## Differences from real AWS that Hotline shows

- Floci's SNS and STS responses are not `text/xml`, so Hotline reports `content_type` on their response. Real AWS does not.
- Floci's CreateTable response carries zeros that the DynamoDB spec says are at least 1.
- Floci refuses SESv2's tag lookup used by Terraform's newer SES resource, so the sender is made with the older one.
