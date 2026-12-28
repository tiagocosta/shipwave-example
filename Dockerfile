# syntax=docker/dockerfile:1

# The image of the app, which only serves: the migrations have their own image
# (Dockerfile.migrate). Build both with make docker-build (VERSION=v1.2.0),
# which vendors the dependencies first when go.mod replaces a module with a
# local folder, out of the reach of the build.

ARG GO_VERSION=1.26

FROM golang:${GO_VERSION} AS build
WORKDIR /src
COPY . .
# The version of the build, in the first log of the app (main.version)
ARG VERSION=dev
# A static binary (no cgo), without the paths of this machine; the caches
# speed up the next builds
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/app ./cmd

# distroless: no shell nor package manager, only the CA certificates, the time
# zones and a user that is not root
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/app /app
USER nonroot:nonroot
# HTTP_SERVER_PORT; GRPC_SERVER_PORT is published too when it is set
EXPOSE 4000
# The configuration comes from the environment: the image has no .env.
# Arguments run a command of the app instead of the servers, when it has them
# (docker run --rm <image> roles list john@example.com, with --with-auth)
ENTRYPOINT ["/app"]
