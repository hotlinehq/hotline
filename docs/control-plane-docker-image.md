# The control plane's Docker image

Agreed with Peter on 2026-12-24. Files: `src/hotline-control-plane/Dockerfile`, the Compose example in `deploy/compose/control-plane/`, `.github/workflows/control-plane-image-build.yml`, `control-plane-image-pr.yml`, `control-plane-image-release.yml` and `image-cleanup.yml`, and `check-image-sbom.sh` and `smoke-control-plane-image.sh` in `.github/scripts`.

## What it is

`ghcr.io/hotlinehq/hotline-control-plane`, for `linux/amd64` and `linux/arm64`. It holds one Go program with every command: `run`, `migrate`, `create-server-admin`, `password-link`, `recovery-codes` and `change-secrets-key`. The browser app is static files inside the program. The image needs a PostgreSQL 19 database and nothing else. It runs as a user without rights, on a read-only filesystem, and has no shell and no package manager.

## Try it on your computer

You need Docker with Compose. The example starts PostgreSQL, makes the tables, and starts the control plane. First write a password for the database, of letters and digits only, to a file `.env` next to the example. Compose reads it from there each time. Do this once, as the database keeps its first password:

```
cd deploy/compose/control-plane
echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)" > .env
docker compose up --detach
```

Make the first user, and open http://127.0.0.1:8090:

```
read -rs PASSWORD && export PASSWORD     # 15 to 200 characters, not shown while you type
docker compose run --rm -e PASSWORD control-plane create-server-admin \
  --email eva@acme.example --password-env PASSWORD --database-url-env DATABASE_URL
unset PASSWORD
```

- **To update it**, run `docker compose pull && docker compose up --detach`. It brings the tables up to date before the new version starts.
- **To stop it**, run `docker compose down`. The data stays, until you add `--volumes`.

## Run it for real

- Put a proxy that ends TLS, such as your load balancer, in front of port 8090, as a browser sends the login cookie only over HTTPS or to localhost. Port 4320 is for the Hotline proxies: give its public address with `--opamp-url`, such as `wss://hotline.acme.example/v1/opamp`.
- The image starts `run --address :8090 --opamp-address :4320 --database-url-env DATABASE_URL`. To add a flag, give the whole command again, as the example does. [All flags](../src/hotline-control-plane/README.md#flags).
- Run `migrate` once before each new version starts, as a job of its own.
- `/livez` and `/readyz` on port 8090 are for health checks. The image has no `HEALTHCHECK`, as it has no shell or curl.
- A stop waits up to 25 seconds for the calls under way, so give it 30. Docker's own limit of 10 seconds cuts it short.

## Decisions (Peter, 2026-12-24)

1. **One version number with the proxy, and workflows of its own** (Q46: "one number but separate github workflow"). A git tag `v1.2.3` starts the workflows of both, so users see which versions belong together. Until the first release there is only `edge`, the newest build of main, and `sha-<short commit>`. Ruled out: a number for each, which needs a list of what fits what. Revisit if one of the two needs releases much more often.
2. **One Go program, with no Node.js** (Q47: "the myst be golang no nodj in runtime. web has yo be static"). Node.js only builds the browser app, on GitHub's machine.
3. **A Docker Compose file is the example** (Q47). The release starts the image with that same file, so it cannot go stale unseen. Revisit when users want to run it on Kubernetes: then add an example for that.
4. **As the proxy's image in everything else**: [its base image, static build, SBOM, provenance and signature](proxy-docker-image.md#decisions-peter-2026-11-01).
5. **The SBOM names the libraries of the browser app too.** The SBOM is the list of what is inside. A scanner reads the Go libraries from the program, but React and the others are bundled into our own files, where it finds nothing. So the `package.json` of each, and no code, is in `/usr/share/hotline-control-plane-app`. A scan of the finished image then finds them as well. The build fails when React is missing from the SBOM. Ruled out: a second list made by npm, as BuildKit's scanner does not read it, and users would have two lists to look at.

## See what is inside, and who built it

The SBOM is attached to the image in the registry, one for each platform. This lists each library with its version:

```
docker buildx imagetools inspect ghcr.io/hotlinehq/hotline-control-plane:edge \
  --format '{{ range (index .SBOM "linux/arm64").SPDX.packages }}{{ .name }} {{ .versionInfo }}{{ println }}{{ end }}'
```

With `--format '{{ json (index .SBOM "linux/arm64").SPDX }}'` it prints the whole file, in the standard SPDX format. The proxy's image has one too.

The signature proves that our workflow on GitHub built the image. Check it with:

```
cosign verify ghcr.io/hotlinehq/hotline-control-plane:edge \
  --certificate-identity-regexp '^https://github.com/hotlinehq/hotline/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Building it

`make image-control-plane` builds the app, the program for both platforms, and the image. On GitHub `control-plane-image-build.yml` does the same.

- **A pull request** that changes the control plane builds the image and checks its SBOM, and publishes nothing.
- **main and release tags** also start it with the Compose example, make a first user and log in. Only then is that very file published and signed.

Old builds of main are cleaned up [with those of the proxy](proxy-docker-image.md#cleaning-up-old-images).
