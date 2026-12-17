# apprise-go-api: one static Go binary on Chainguard's static base. No shell,
# no package manager, no libc, no Python: the image is the binary, CA
# certificates, tzdata and the licence, run as nonroot (65532).
#
# CI passes BUILD_IMAGE / RUNTIME_IMAGE; the defaults are for local builds.
ARG BUILD_IMAGE=cgr.dev/chainguard/go:latest
ARG RUNTIME_IMAGE=cgr.dev/chainguard/static:latest

FROM ${BUILD_IMAGE} AS build
WORKDIR /src
# Never download a different toolchain mid-build: a go.mod asking for a newer
# Go than the build image has should fail, not fetch one unverified.
ENV GOTOOLCHAIN=local CGO_ENABLED=0 GOFLAGS=-mod=readonly
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
ARG VERSION=dev
# -trimpath and an empty buildid make the build reproducible; -s -w drop the
# symbol table but keep the module build info scanners read (go version -m).
RUN go build -trimpath -buildvcs=false \
      -ldflags="-s -w -buildid= -X main.version=${VERSION}" \
      -o /out/apprise-go-api ./cmd/apprise-go-api

FROM ${RUNTIME_IMAGE}
# BSD 2-Clause: the copyright notice goes with the binary.
COPY LICENSE NOTICE.md /usr/share/doc/apprise-go-api/
COPY --from=build /out/apprise-go-api /apprise-go-api
USER 65532:65532
EXPOSE 8000
ENTRYPOINT ["/apprise-go-api"]
