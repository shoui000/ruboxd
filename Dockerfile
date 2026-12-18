# syntax=docker/dockerfile:1

FROM golang:1.27.5 AS build
WORKDIR /src
# No "go mod download": it would fetch the dev tools' modules (staticcheck)
# too. The build fetches only what the binary imports, and the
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
# No shell or curl in distroless: the binary checks /healthz itself.
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 CMD ["/ruboxd", "healthcheck"]
ENTRYPOINT ["/ruboxd"]
CMD ["serve"]
