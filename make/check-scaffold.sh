#!/usr/bin/env bash
# Writes every variant and layout pkg new offers, with the checkout's cmd/pkg, and runs each scaffold's own generate,
# lint, build and test targets against this checkout's module sources, so a module change that breaks a template fails
# its own pull request. Each combination:
# 1. fetches, with network: requires every released module of this repository at the version the module proxy reports
#    as latest, adds the mockgen and govulncheck tool directives at the versions pkg new reports, writes a go.work using
#    the scaffold and every module in the repository's go.work, and downloads the build list;
# 2. builds, offline, the repository packages the scaffold depends on, tests included; any that fail, as the first tier
#    of a breaking change leaves a sibling, skip the combination with a warning naming their modules, under their build
#    output. A skip never fails the check, even when nothing passes: a break in a module every variant uses would
#    otherwise block the tier that fixes it;
# 3. runs the scaffold's generate, lint, build and test targets offline.
# A unit goes into a scratch git repository made from the standalone service's root files, with the root additions
# pkg new reports applied. Every combination runs; a line each and the count are printed, and any failure fails the
# check at the end. Portable to macOS's bash 3.2.
set -euo pipefail

root=$(git rev-parse --show-toplevel)
cd "${root}"

# The repository's pinned tools through mise's environment for the repository (their install directories first on
# PATH, and the GOROOT they were built against), not mise's shims: inside a scaffold a shim reads the scaffold's own
# mise.toml, which mise refuses until someone trusts it.
eval "$(mise env -s bash)"
export GOTOOLCHAIN=local
unset GOFLAGS GOWORK || true

work=$(mktemp -d)
trap 'rm -rf "${work}"' EXIT

pkg="${work}/pkg"
(cd cmd/pkg && GOWORK=off go build -o "${pkg}" .)

# Reads a pkg new JSON report on standard input and prints, tab-separated, "addition <file> <line>" for each root
# addition line and "tool <package> <version>" for each tool the fetch step pins.
cat >"${work}/report.go" <<'EOF'
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

func main() {
	var r struct {
		RootAdditions []struct {
			File  string   `json:"file"`
			Lines []string `json:"lines"`
		} `json:"root_additions"`
		Steps []struct {
			Name     string   `json:"name"`
			Commands []string `json:"commands"`
		} `json:"steps"`
	}

	if err := json.NewDecoder(os.Stdin).Decode(&r); err != nil {
		fmt.Fprintln(os.Stderr, "reading the report:", err)
		os.Exit(1)
	}

	for _, a := range r.RootAdditions {
		for _, line := range a.Lines {
			fmt.Printf("addition\t%s\t%s\n", a.File, line)
		}
	}

	for _, s := range r.Steps {
		for _, c := range s.Commands {
			if tool, ok := strings.CutPrefix(c, "go get -tool "); ok && s.Name == "fetch" {
				pkg, version, _ := strings.Cut(tool, "@")
				fmt.Printf("tool\t%s\t%s\n", pkg, version)
			}
		}
	}
}
EOF
(cd "${work}" && GOWORK=off go build -o "${work}/report" report.go)

# Every module of the repository, as path and directory, and the version the proxy reports as latest for each that has
# a release. CI's shallow checkout has no tags, so the proxy is asked, not git.
modules=$(GOWORK="${root}/go.work" go list -m -f '{{.Path}} {{.Dir}}')
module_paths=$(cut -d' ' -f1 <<<"${modules}")
requires=()
unreleased=()

while read -r path _; do
  if version=$(cd "${work}" && GOWORK=off go list -m -f '{{.Version}}' "${path}@latest" 2>/dev/null) &&
    [[ -n "${version}" ]]; then
    requires+=("-require=${path}@${version}")
  else
    unreleased+=("${path}")
  fi
done <<<"${modules}"

echo "${#requires[@]} released module(s) required at their latest version; never released: ${unreleased[*]:-none}"

passed=0
skipped=0
failed=()

# run_step runs a step's command in a scaffold, printing its output only when it fails. Arguments: combination, step,
# directory, then the command.
run_step() {
  local combo=$1 step=$2 dir=$3
  shift 3

  local out
  if out=$(cd "${dir}" && "$@" 2>&1); then
    return 0
  fi

  echo "FAIL ${combo}: ${step}"
  printf '%s\n' "${out}" | sed 's/^/    /'
  failed+=("${combo} (${step})")

  return 1
}

# check runs one combination. Arguments: combination, the scaffold's directory, the directory its go.work goes in, the
# go.work use entry for the scaffold, and its report.
check() {
  local combo=$1 scaffold=$2 workspace=$3 use=$4 report=$5
  local gowork="${workspace}/go.work"
  local edits=("${requires[@]}")

  local kind tool version module
  while IFS=$'\t' read -r kind tool version; do
    [[ "${kind}" == tool ]] || continue

    case "${tool}" in
    go.uber.org/mock/mockgen) module=go.uber.org/mock ;;
    golang.org/x/vuln/cmd/govulncheck) module=golang.org/x/vuln ;;
    *)
      echo "FAIL ${combo}: fetch"
      echo "    the report pins a tool this check doesn't know: ${tool}"
      failed+=("${combo} (fetch)")
      return 0
      ;;
    esac

    edits+=("-require=${module}@${version}" "-tool=${tool}")
  done < <("${work}/report" <"${report}")

  {
    echo "go $(cat "${root}/.go-version")"
    echo
    echo "use ("
    echo "	${use}"
    while read -r _ dir; do echo "	${dir}"; done <<<"${modules}"
    echo ")"
  } >"${gowork}"

  run_step "${combo}" fetch "${scaffold}" env GOWORK=off go mod edit "${edits[@]}" || return 0
  run_step "${combo}" fetch "${scaffold}" env GOWORK="${gowork}" go mod download || return 0

  # The repository packages the scaffold depends on, tests included, grouped by module; each module's are built on
  # their own, so a failure names its module.
  local deps
  deps=$(cd "${scaffold}" && GOWORK="${gowork}" GOPROXY=off go list -e -deps -test \
    -f '{{if .Module}}{{.Module.Path}} {{.ImportPath}}{{end}}' ./... | grep -v '[][]' | sort -u)

  # Each broken module's build output is kept, so a skip shows why, as a failure does.
  local broken=() evidence="" mod pkgs out
  while read -r mod; do
    grep -qxF "${mod}" <<<"${module_paths}" || continue

    pkgs=$(awk -v m="${mod}" '$1 == m { print $2 }' <<<"${deps}")
    # Word splitting is the point: one argument per package.
    # shellcheck disable=SC2086
    if ! out=$(cd "${scaffold}" && GOWORK="${gowork}" GOPROXY=off go build ${pkgs} 2>&1); then
      broken+=("${mod}")
      evidence+="${mod}:"$'\n'"$(printf '%s\n' "${out}" | sed 's/^/  /')"$'\n'
    fi
  done < <(cut -d' ' -f1 <<<"${deps}" | sort -u)

  if [[ ${#broken[@]} -gt 0 ]]; then
    echo "SKIP ${combo}: not buildable from this checkout's sources: ${broken[*]}"
    printf '%s' "${evidence}" | sed 's/^/    /'
    echo "::warning::scaffold check skipped ${combo}: not buildable from this checkout's sources: ${broken[*]}"
    skipped=$((skipped + 1))
    return 0
  fi

  local target
  for target in generate lint build test; do
    run_step "${combo}" "${target}" "${scaffold}" env GOWORK="${gowork}" GOPROXY=off make "${target}" || return 0
  done

  echo "PASS ${combo}"
  passed=$((passed + 1))
}

# write_standalone writes a standalone scaffold and its report. Arguments: variant, directory.
write_standalone() {
  "${pkg}" new --type "$1" --name "demo-$1" --module "example.com/scaffold/demo-$1" --dir "$2" --json \
    >"${work}/$1-standalone.json"
}

# write_unit writes a unit into a scratch repository made from the standalone service's root files, applies the root
# additions its report lists, and prints the go.work use entry. Arguments: variant, repository directory.
write_unit() {
  local variant=$1 repo=$2 standalone="${work}/http-service-standalone"

  mkdir -p "${repo}"
  git -C "${repo}" init -q

  local file
  for file in .go-version mise.toml .golangci.yml .editorconfig .gitignore .gitattributes AGENTS.md make .github; do
    cp -R "${standalone}/${file}" "${repo}/${file}"
  done

  (cd "${repo}" && "${pkg}" new --type "${variant}" --layout unit --name "demo-${variant}" \
    --module "example.com/mono/demo-${variant}" --json >"${work}/${variant}-unit.json")

  local kind line use=""
  while IFS=$'\t' read -r kind file line; do
    [[ "${kind}" == addition ]] || continue

    case "${file}" in
    .gitignore | .gitattributes) echo "${line}" >>"${repo}/${file}" ;;
    .golangci.yml)
      # A local-prefixes entry, first in the list.
      awk -v entry="${line}" '{ print } /^      local-prefixes:$/ { print "        - " entry }' \
        "${repo}/.golangci.yml" >"${repo}/.golangci.yml.new"
      mv "${repo}/.golangci.yml.new" "${repo}/.golangci.yml"
      ;;
    go.work) use=${line} ;;
    esac
  done < <("${work}/report" <"${work}/${variant}-unit.json")

  echo "${use}"
}

for variant in http-service cli-tool; do
  write_standalone "${variant}" "${work}/${variant}-standalone"
done

for variant in http-service cli-tool; do
  check "${variant} standalone" "${work}/${variant}-standalone" "${work}/${variant}-standalone" . \
    "${work}/${variant}-standalone.json"
done

for variant in http-service cli-tool; do
  repo="${work}/mono-${variant}"
  use=$(write_unit "${variant}" "${repo}")
  check "${variant} unit" "${repo}/services/demo-${variant}" "${repo}" "${use}" "${work}/${variant}-unit.json"
done

total=$((passed + skipped + ${#failed[@]}))
echo "${total} combination(s) checked: ${passed} passed, ${skipped} skipped, ${#failed[@]} failed"

if [[ ${#failed[@]} -gt 0 ]]; then
  printf 'failed: %s\n' "${failed[@]}"
  exit 1
fi
