# make/module.mk: the per-module targets, included by every module's two-line Makefile and run from its
# directory. Every tool comes from mise.toml (run `mise install` once); CI runs the same targets.
#
# GOWORK is off by default, so a module builds as a consumer builds it, as CI runs it. Test against an
# unreleased sibling with `make test GOWORK=$(git rev-parse --show-toplevel)/go.work`. An exported GOWORK wins
# over the default too: unset it (`unset GOWORK`) to run as CI does.
# fix and lint tidy go.mod and go.sum only with GOWORK off: go mod tidy ignores go.work and resolves siblings at their
# published versions, so in workspace mode it fails on an unreleased sibling. CI runs with GOWORK off and checks it.
# GOTOOLCHAIN=local keeps Go on the version mise installed from .go-version: a go.mod needing newer fails.

GOWORK ?= off
export GOWORK
export GOTOOLCHAIN := local

.PHONY: fix lint test test-short generate vulncheck

# go mod tidy runs first, so the tools can load a package whose import go.mod doesn't require yet, and again last,
# since modernize's and golangci-lint's fixes can remove a module's last import of a dependency.
fix:
ifeq ($(GOWORK),off)
	go mod tidy
endif
	modernize -fix ./...
	golangci-lint run --fix ./...
ifeq ($(GOWORK),off)
	go mod tidy
else
	@echo "go mod tidy skipped: GOWORK=$(GOWORK), and tidy ignores go.work"
endif

# Absolute paths, so CI's problem matcher (.github/matchers) annotates the right file whatever the module.
# go mod tidy -diff prints what tidy would change and fails without writing; make fix applies it.
# The README check runs the checkout's cmd/pkg, built against its own go.mod, so it reads a README the way pkg docs
# does; it accepts a tool's README as it is.
lint:
	golangci-lint run --path-mode=abs ./...
ifeq ($(GOWORK),off)
	go mod tidy -diff
else
	@echo "go mod tidy -diff skipped: GOWORK=$(GOWORK), and tidy ignores go.work"
endif
	go run -C $(REPO_ROOT)/cmd/pkg . readme lint $(CURDIR)

test:
	go test -race -count=1 ./...

test-short:
	go test -count=1 -short ./...

generate:
	go generate ./...

vulncheck:
	govulncheck ./...
