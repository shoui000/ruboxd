.PHONY: check fmt vet staticcheck sqlc-diff generate test build run

# sqlc lives in its own module (tools/go.mod) so its large dependency tree
# does not touch the versions the ruboxd binary is built with.
SQLC := go tool -modfile=tools/go.mod sqlc

# Everything CI runs. See AGENTS.md.
check: fmt vet staticcheck sqlc-diff test

fmt:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt: arquivos sem formatação:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

staticcheck:
	go tool staticcheck ./...

# Fails if the generated code in internal/db/dbq is out of date.
sqlc-diff:
	$(SQLC) diff

# Regenerates internal/db/dbq from internal/db/queries.
generate:
	$(SQLC) generate

test:
	go test -race ./...

build:
	CGO_ENABLED=0 go build -trimpath -o bin/ruboxd ./cmd/ruboxd

run: build
	RUBOXD_DATA_DIR=./data RUBOXD_SECURE_COOKIES=false ./bin/ruboxd serve
