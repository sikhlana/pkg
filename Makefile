# Repo-wide targets. Per-module targets live in make/module.mk, included by each module's Makefile:
# make -C <module> fix lint test. Every tool comes from mise.toml: run `mise install` once.

# Every multi-command recipe starts with set -euo pipefail itself: macOS's GNU Make 3.81 ignores .SHELLFLAGS.
SHELL := bash

REPO_ROOT := $(shell git rev-parse --show-toplevel)
WORKSPACE := $(REPO_ROOT)/go.work

export GOTOOLCHAIN := local

.PHONY: sweep gowork check-generated check-readmes check-scaffold lint-ci tools-to-scan scan-tools ci-mise-version ci-go-patch

# make test-short in every go.work module, in workspace mode: the early warning for a sibling that a change
# breaks before it upgrades.
sweep:
	@set -euo pipefail; \
	modules=$$(GOWORK=$(WORKSPACE) go list -m -f '{{.Dir}}'); \
	if [[ -z "$$modules" ]]; then echo "go list found no modules in $(WORKSPACE)" >&2; exit 1; fi; \
	total=0; failed=(); \
	for dir in $$modules; do \
		total=$$((total + 1)); \
		mod=$${dir#$(REPO_ROOT)/}; \
		if out=$$($(MAKE) -s --no-print-directory -C "$$dir" test-short GOWORK=$(WORKSPACE) 2>&1); then \
			echo "OK   $$mod"; \
		else \
			echo "FAIL $$mod"; echo "$$out" | sed 's/^/    /'; failed+=("$$mod"); \
		fi; \
	done; \
	echo "$$total module(s) swept, $${#failed[@]} failed"; \
	if (( $${#failed[@]} > 0 )); then printf 'failed: %s\n' "$${failed[@]}"; exit 1; fi

# Write go.work from .go-version and every go.mod directory outside tools/, the discovery release check's go.work
# invariant uses, then regenerate cmd/pkg's baked values from it. Run it after adding or removing a module. The release
# tool owns go.work: release gowork. cmd/pkg's generator owns its baked values; make check-generated checks them.
gowork:
	@GOWORK=off go run -C $(REPO_ROOT)/tools/release . gowork
	@cd $(REPO_ROOT)/cmd/pkg && GOWORK=off go generate -run 'internal/gen' .

check-generated:
	@$(REPO_ROOT)/make/check-generated.sh

# Every scaffold pkg new writes, from the checkout's cmd/pkg, through its own generate, lint, build and test targets
# against this checkout's module sources. Needs the network for the fetch, and Go, golangci-lint and modernize from
# mise.toml. The script says how it works.
check-scaffold:
	@$(REPO_ROOT)/make/check-scaffold.sh

# The README check every module's lint runs, over every go.work module at once, with the checkout's cmd/pkg: CI runs it
# on every pull request, so an outline change in cmd/pkg reaches the READMEs of modules the pull request doesn't touch.
check-readmes:
	@set -euo pipefail; \
	dirs=$$(GOWORK=$(WORKSPACE) go list -m -f '{{.Dir}}'); \
	if [[ -z "$$dirs" ]]; then echo "go list found no modules in $(WORKSPACE)" >&2; exit 1; fi; \
	count=$$(printf '%s\n' "$$dirs" | wc -l | tr -d ' '); \
	status=0; \
	GOWORK=off go run -C $(REPO_ROOT)/cmd/pkg . readme lint $$dirs || status=$$?; \
	echo "$$count README(s) checked"; \
	exit $$status

# zizmor audits the workflows, local actions and Dependabot config for security holes. Offline, so a GitHub token in the
# environment doesn't change what it reports; its low findings are style.
lint-ci:
	actionlint
	zizmor --offline --no-progress --min-severity=medium .github
	set -euo pipefail; git ls-files -z --cached --others --exclude-standard -- '*.sh' | xargs -0 -r shellcheck

# name=path for every tool mise.toml pins whose binary is Go-built (so govulncheck can scan it), named as the release
# tool's plan names them. The release tool owns the listing: release tools.
tools-to-scan:
	@GOWORK=off go run -C $(REPO_ROOT)/tools/release . tools

# Scan the binaries of the tools named in TOOLS (space-separated binary names, as release plan prints them). Every
# name must be in tools-to-scan's list: the plan names only go: tools, so a missing one means the two have drifted. A
# linked vulnerable symbol fails the target.
TOOLS ?=
scan-tools:
	@set -euo pipefail; \
	list=$$($(MAKE) -s --no-print-directory tools-to-scan); \
	scanned=0; status=0; \
	for name in $(TOOLS); do \
		path=$$(printf '%s\n' "$$list" | sed -n "s|^$$name=||p"); \
		if [[ -z "$$path" ]]; then \
			echo "$$name isn't a Go-built tool mise.toml pins (make tools-to-scan)" >&2; status=1; continue; \
		fi; \
		echo "Scanning $$name ($$path)"; \
		scanned=$$((scanned + 1)); \
		govulncheck -mode=binary "$$path" || status=1; \
	done; \
	echo "$$scanned tool(s) scanned"; \
	exit $$status

# CI's tool setup, in every job (GitHub Actions step outputs):
# - ci-mise-version: mise.toml's min_version, so the mise version is written in one place, not in each workflow.
# - ci-go-patch: the newest Go release matching .go-version, as mise itself resolves it. mise satisfies "1.27" with any
#   1.27.x it already has, so a cache of its data directory would keep an old patch forever; the cache is keyed on this
#   patch and the job installs exactly it, so the key, the installed Go and the go: tools built with it always agree.
#   A lookup that can't finish after three tries fails the job.
ci-mise-version:
	@set -euo pipefail; \
	version=$$(sed -n 's/^min_version = "\(.*\)"$$/\1/p' mise.toml); \
	if [[ -z "$$version" ]]; then echo 'no min_version = "<version>" line in mise.toml' >&2; exit 1; fi; \
	echo "version=$$version"

ci-go-patch:
	@set -euo pipefail; \
	want=$$(cat .go-version); \
	for attempt in 1 2 3; do \
		if patch=$$(MISE_FETCH_REMOTE_VERSIONS_TIMEOUT=20 mise latest "go@$$want") && [[ -n "$$patch" ]]; then \
			echo "version=$$patch"; exit 0; \
		fi; \
		if (( attempt < 3 )); then sleep $$((attempt * 5)); fi; \
	done; \
	echo "mise couldn't resolve go@$$want after 3 tries" >&2; exit 1
