# make/module.mk: the per-module targets, included by every module's two-line Makefile and run from its
# directory. Every tool comes from mise.toml (run `mise install` once); CI runs the same targets.
#
# GOWORK is off by default, so a module builds as a consumer builds it, as CI runs it. Test against an
# unreleased sibling with `make test GOWORK=$(git rev-parse --show-toplevel)/go.work`. An exported GOWORK wins
# over the default too: unset it (`unset GOWORK`) to run as CI does.
# GOTOOLCHAIN=local keeps Go on the version mise installed from .go-version: a go.mod needing newer fails.

GOWORK ?= off
export GOWORK
export GOTOOLCHAIN := local

.PHONY: fix lint test test-short generate vulncheck

fix:
	modernize -fix ./...
	golangci-lint run --fix ./...

# Absolute paths, so CI's problem matcher (.github/matchers) annotates the right file whatever the module.
lint:
	golangci-lint run --path-mode=abs ./...

test:
	go test -race -count=1 ./...

test-short:
	go test -count=1 -short ./...

generate:
	go generate ./...

vulncheck:
	govulncheck ./...
