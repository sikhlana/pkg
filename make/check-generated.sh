#!/usr/bin/env bash
# Runs the buf go:generate directives (buf generate, buf build) in every go.work module holding a buf.gen.yaml,
# with the buf, protoc-gen-go and protoc-gen-connect-go mise.toml pins, and fails when that changes or adds a file in
# those modules. Changes already there before it ran don't fail it, but generation changing them further does.
# Portable to macOS's bash 3.2.
set -euo pipefail

root=$(git rev-parse --show-toplevel)
cd "${root}"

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
  exit 0
fi

# Sorted and unique without mapfile.
unique=()
while IFS= read -r owner; do
  unique+=("${owner}")
done < <(printf '%s\n' "${owners[@]}" | sort -u)

# The state of those modules' changes, one "<hash> <path>" line per file that differs from HEAD or is untracked,
# hashing the file's content (or "deleted"), so a further change to an already-changed file shows.
state() {
  {
    git diff HEAD --name-only -- "${unique[@]}"
    git ls-files --others --exclude-standard -- "${unique[@]}"
  } | sort -u | while IFS= read -r file; do
    if [[ -e "${file}" ]]; then
      echo "$(git hash-object -- "${file}") ${file}"
    else
      echo "deleted ${file}"
    fi
  done
}

before=$(state)

for module in "${unique[@]}"; do
  echo "Generating in ${module}"
  (cd "${module}" && GOWORK=off go generate -run 'buf (generate|build)' ./...)
done

after=$(state)

if [[ "${before}" != "${after}" ]]; then
  echo "::error::go generate changed generated protobuf code; regenerate with mise's buf, protoc-gen-go and protoc-gen-connect-go and commit the result."
  changed=()
  while IFS= read -r file; do
    changed+=("${file}")
  done < <(diff <(echo "${before}") <(echo "${after}") | sed -n 's/^[<>] [^ ]* //p' | sort -u)
  printf 'changed: %s\n' "${changed[@]}"
  git diff HEAD -- "${changed[@]}"
  exit 1
fi

echo "Generated protobuf code matches its sources in ${#unique[@]} module(s)."
