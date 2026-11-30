# syntax=docker/dockerfile:1

FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ruboxd ./cmd/ruboxd

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/ruboxd /ruboxd
VOLUME ["/data"]
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/ruboxd"]
CMD ["serve"]
