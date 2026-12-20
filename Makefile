.PHONY: check fmt tidy vet staticcheck sqlc-diff generate test vuln build run

# sqlc and govulncheck live in their own module (tools/go.mod) so their
# dependency trees do not touch the versions the ruboxd binary is built with.
SQLC := go tool -modfile=tools/go.mod sqlc
GOVULNCHECK := go tool -modfile=tools/go.mod govulncheck

# Everything the "make check" CI job runs. See AGENTS.md.
check: fmt tidy vet staticcheck sqlc-diff test

fmt:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt: arquivos sem formatação:"; echo "$$out"; exit 1; fi

# Fails if go.mod/go.sum are not tidy (e.g. a direct import marked
# "// indirect"). Run `go mod tidy` to fix.
tidy:
	go mod tidy -diff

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

# Fails if the code calls a known vulnerability in the standard library of
# the installed Go or in a dependency. Needs network (it downloads the Go
# vulnerability database), so it is not part of "check"; CI runs it in its
# own workflow (.github/workflows/govulncheck.yml).
vuln:
	$(GOVULNCHECK) ./...

build:
	CGO_ENABLED=0 go build -trimpath -o bin/ruboxd ./cmd/ruboxd

run: build
	RUBOXD_DATA_DIR=./data RUBOXD_SECURE_COOKIES=false ./bin/ruboxd serve
