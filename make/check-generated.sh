#!/usr/bin/env bash
# Regenerates the repository's generated code and fails when that changes or adds a file:
# - cmd/pkg's baked values (internal/baked), from .go-version, mise.toml, go.work and the module READMEs;
# - the buf go:generate directives (buf generate, buf build) in every go.work module holding a buf.gen.yaml, with the
#   buf, protoc-gen-go and protoc-gen-connect-go mise.toml pins.
# Changes already there before it ran don't fail it, but generation changing them further does. Each check runs whatever
# the other found, and every changed file is named. Portable to macOS's bash 3.2.
set -euo pipefail

root=$(git rev-parse --show-toplevel)
cd "${root}"

status=0

# The state of the given paths' changes, one "<hash> <path>" line per file that differs from HEAD or is untracked,
# hashing the file's content (or "deleted"), so a further change to an already-changed file shows.
state() {
  {
    git diff HEAD --name-only -- "$@"
    git ls-files --others --exclude-standard -- "$@"
  } | sort -u | while IFS= read -r file; do
    if [[ -e "${file}" ]]; then
      echo "$(git hash-object -- "${file}") ${file}"
    else
      echo "deleted ${file}"
    fi
  done
}

# Reports, with an annotation each, the files whose state differs between the two snapshots, and their diff.
report() {
  local before=$1 after=$2 message=$3
  local changed=()

  while IFS= read -r file; do
    changed+=("${file}")
  done < <(diff <(echo "${before}") <(echo "${after}") | sed -n 's/^[<>] [^ ]* //p' | sort -u)

  for file in "${changed[@]}"; do
    echo "::error file=${file}::${message}"
  done

  printf 'changed: %s\n' "${changed[@]}"
  git diff HEAD -- "${changed[@]}"
}

# cmd/pkg's baked values.
baked=cmd/pkg/internal/baked
before=$(state "${baked}")

echo "Generating in cmd/pkg"
(cd cmd/pkg && GOWORK=off go generate -run 'internal/gen' .)

after=$(state "${baked}")

if [[ "${before}" != "${after}" ]]; then
  report "${before}" "${after}" \
    "cmd/pkg's baked values don't match .go-version, mise.toml, go.work or the module READMEs; run make gowork, commit the result and bump cmd/pkg's VERSION by a patch."
  status=1
else
  echo "cmd/pkg's baked values match their sources."
fi

# The root has no go.mod, so the workspace is set here whatever the caller's GOWORK.
modules=$(GOWORK="${root}/go.work" go list -m -f '{{.Dir}}')

owners=()
stray=()

while IFS= read -r config; do
  [[ -n "${config}" ]] || continue

  owner=""
  for dir in ${modules}; do
    rel=${dir#"${root}"/}
    case "${config}" in
    "${rel}"/*)
      if [[ ${#rel} -gt ${#owner} ]]; then
        owner=${rel}
      fi
      ;;
    esac
  done

  if [[ -z "${owner}" ]]; then
    stray+=("${config}")
  else
    owners+=("${owner}")
  fi
done < <(git ls-files --cached --others --exclude-standard -- '*buf.gen.yaml' | sort -u)

if [[ ${#stray[@]} -gt 0 ]]; then
  for config in "${stray[@]}"; do
    echo "::error file=${config}::${config} is outside every go.work module"
  done
  exit 1
fi

if [[ ${#owners[@]} -eq 0 ]]; then
  echo "No buf.gen.yaml found."
  exit "${status}"
fi

# Sorted and unique without mapfile.
unique=()
while IFS= read -r owner; do
  unique+=("${owner}")
done < <(printf '%s\n' "${owners[@]}" | sort -u)

before=$(state "${unique[@]}")

for module in "${unique[@]}"; do
  echo "Generating in ${module}"
  (cd "${module}" && GOWORK=off go generate -run 'buf (generate|build)' ./...)
done

after=$(state "${unique[@]}")

if [[ "${before}" != "${after}" ]]; then
  report "${before}" "${after}" \
    "go generate changed generated protobuf code; regenerate with mise's buf, protoc-gen-go and protoc-gen-connect-go and commit the result."
  exit 1
fi

echo "Generated protobuf code matches its sources in ${#unique[@]} module(s)."
exit "${status}"
