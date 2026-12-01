# syntax=docker/dockerfile:1

FROM golang:1.27 AS build
WORKDIR /src
# No "go mod download": it would fetch the dev tools' modules (sqlc,
# staticcheck) too. The build fetches only what the binary imports, and the
# cache mounts keep those modules between builds.
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ruboxd ./cmd/ruboxd
# distroless has no shell: create /data here so the named volume starts owned by nonroot.
RUN mkdir -p /out/data

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/ruboxd /ruboxd
COPY --from=build --chown=65532:65532 /out/data /data
VOLUME ["/data"]
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/ruboxd"]
CMD ["serve"]
