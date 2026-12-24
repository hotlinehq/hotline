# syntax=docker/dockerfile:1
#
# The hotline-control-plane image: one Go program, which has the browser app
# inside as static files, with no Node.js (Peter, 2026-12-24). The image
# compiles nothing. Make what it copies and then build it, from the root of the
# repo:
#
#   make image-control-plane
#
# Decisions: docs/control-plane-docker-image.md.

# The base of the proxy's image too: Google's distroless static image, with
# the CA bundle, time zone data and the nonroot user, and with no shell and no
# package manager.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
ARG TARGETARCH
COPY --chmod=755 dist/image/linux_${TARGETARCH}/hotline-control-plane /hotline-control-plane
# The package.json of each library that is bundled into the browser app, and no
# code of theirs: scanners find libraries by these files, so the SBOM and a scan
# of the image name React and the others next to those of Go.
COPY --chmod=u=rwX,go=rX dist/image/app-libraries/ /usr/share/hotline-control-plane-app/
USER 65532:65532
EXPOSE 8090 4320
ENTRYPOINT ["/hotline-control-plane"]
CMD ["run", "--address", ":8090", "--opamp-address", ":4320", "--database-url-env", "DATABASE_URL"]
