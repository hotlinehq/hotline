#!/usr/bin/env bash
# smoke-control-plane-image.sh starts the control plane's image with the
# Compose example that users start from, makes the first user and logs in. The
# image is the one that Docker has here under the name in compose.yaml: nothing
# is downloaded under that name.
#   usage: smoke-control-plane-image.sh
set -euo pipefail
cd "$(git rev-parse --show-toplevel)/deploy/compose/control-plane"

# A project of its own, so the volume deleted at the end is never the one of
# somebody who uses the example.
compose() { docker compose --project-name hotline-control-plane-smoke "$@"; }
image=$(POSTGRES_PASSWORD=x compose config --images | grep hotline-control-plane | sort -u)
docker image inspect "$image" > /dev/null

POSTGRES_PASSWORD=$(openssl rand -hex 24)
PASSWORD=$(openssl rand -hex 24)
export POSTGRES_PASSWORD PASSWORD
end() {
  code=$?
  [ $code = 0 ] || compose logs
  compose down --volumes
  exit $code
}
trap end EXIT

compose up --detach --pull missing
url=http://127.0.0.1:8090
curl --silent --show-error --fail --retry 30 --retry-delay 1 --retry-all-errors "$url/readyz"
compose run --rm -e PASSWORD control-plane create-server-admin \
  --email eva@acme.example --password-env PASSWORD --database-url-env DATABASE_URL

# The browser app is inside, and the user who was just made can log in.
curl --silent --show-error --fail --location "$url/" | grep -i '<title>.*hotline'
printf '{"email":"eva@acme.example","password":"%s"}' "$PASSWORD" |
  curl --silent --show-error --fail --output /dev/null --json @- "$url/api/v1/session"
# Proxies reach their port too: without a token they are refused.
[ "$(curl --silent --output /dev/null --write-out '%{http_code}' http://127.0.0.1:4320/v1/opamp)" = 401 ]

test "$(docker image inspect "$image" --format '{{.Config.User}}')" = 65532:65532
if docker run --rm --entrypoint /bin/sh "$image" -c true 2> /dev/null; then
  echo "the image has a shell"
  exit 1
fi
echo "the image works"
