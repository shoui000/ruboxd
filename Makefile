.PHONY: check fmt vet staticcheck sqlc-diff test build run

# Everything CI runs. See AGENTS.md.
check: fmt vet staticcheck sqlc-diff test

fmt:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt: arquivos sem formatação:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

staticcheck:
	go tool staticcheck ./...

# Runs once sqlc is configured (internal/db). Until then there is nothing to diff.
sqlc-diff:
	@if [ -f sqlc.yaml ]; then go tool sqlc diff; else echo "sqlc: ainda sem sqlc.yaml, pulando"; fi

test:
	go test -race ./...

build:
	CGO_ENABLED=0 go build -trimpath -o bin/ruboxd ./cmd/ruboxd

run: build
	RUBOXD_DATA_DIR=./data RUBOXD_SECURE_COOKIES=false ./bin/ruboxd serve
