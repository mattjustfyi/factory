# Any one program in cmd/: a static Go binary in a distroless image with no
# shell, running as a non-root user (uid 65532). Pick the program with the
# PROGRAM build argument (webapp, machine-sim, hub, ...).
#
# Multi-platform: Go cross-compiles on the build machine's own platform for
# each target, so an arm64 build on an amd64 runner needs no emulation.
#
#   docker build -f build/go-service.Dockerfile --build-arg PROGRAM=webapp -t factory-webapp:dev .

FROM --platform=$BUILDPLATFORM golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
WORKDIR /src

# Module file first, so the download layer is cached until it changes.
COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ cmd/
COPY internal/ internal/
# The schema and example queries, which the web app embeds.
COPY graph/ graph/

ARG PROGRAM TARGETOS TARGETARCH
RUN test -n "$PROGRAM" && test -d "cmd/$PROGRAM" || { echo "set --build-arg PROGRAM=<a directory in cmd/>" >&2; exit 1; }
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/service "./cmd/$PROGRAM"

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/service /service
# Numeric, so Kubernetes' runAsNonRoot can check it isn't root (65532 is
# distroless's nonroot user).
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/service"]
