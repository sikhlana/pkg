#!/usr/bin/env bash
# The versions the mise-tools action installs, and the check that a job runs them. It runs in the calling repository's
# root and reads only its mise.toml and .go-version:
# - versions.sh mise prints version=<mise.toml's min_version>, a step output, so the mise version is written in one
#   place, not in each workflow.
# - versions.sh go prints version=<patch>: the newest Go release matching .go-version, as mise itself resolves it. mise
#   satisfies "1.27" with any 1.27.x it already has, so a cache of its data directory would keep an old patch forever;
#   the cache is keyed on this patch and the job installs exactly it, so the key, the installed Go and the go: tools
#   built with it always agree. A lookup that can't finish after three tries fails the job.
# - versions.sh check-go <patch> fails unless the Go mise runs here is the one installed at that patch. Comparing go
#   version wouldn't do: where mise doesn't read .go-version, its shim runs the next Go on PATH, which can be at the
#   same patch today and another tomorrow.
set -euo pipefail

case "${1:-}" in
mise)
  version=$(sed -n 's/^min_version = "\(.*\)"$/\1/p' mise.toml)

  if [[ -z "${version}" ]]; then
    echo 'no min_version = "<version>" line in mise.toml' >&2
    exit 1
  fi

  echo "version=${version}"
  ;;
go)
  want=$(cat .go-version)

  for attempt in 1 2 3; do
    if patch=$(MISE_FETCH_REMOTE_VERSIONS_TIMEOUT=20 mise latest "go@${want}") && [[ -n "${patch}" ]]; then
      echo "version=${patch}"
      exit 0
    fi

    if ((attempt < 3)); then
      sleep $((attempt * 5))
    fi
  done

  echo "mise couldn't resolve go@${want} after 3 tries" >&2
  exit 1
  ;;
check-go)
  installed=$(mise where "go@$2")
  active=$(mise which go) || active="no Go"

  if [[ "${active}" != "${installed}/"* ]]; then
    echo "::error file=mise.toml::mise runs ${active} here, not the $2 installed for .go-version. Look at mise.toml:" \
      '[settings] needs idiomatic_version_file_enable_tools = ["go"], to read .go-version, and' \
      'idiomatic_version_file_disable_files = ["go:go.mod", "go:go.work"], to read nothing else;' \
      'a go entry under [tools] wins over both' >&2
    exit 1
  fi
  ;;
*)
  echo "usage: versions.sh mise | go | check-go <patch>" >&2
  exit 2
  ;;
esac
