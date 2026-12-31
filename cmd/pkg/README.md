# cmd/pkg

Writes [create-go-project](../../skills/create-go-project/SKILL.md) scaffolds, prints this repository's module recipes at the version a project uses, and checks module READMEs against their outline.

## Running

Run the newest release straight from the module proxy, with only Go installed:

```bash
go run go.saifmahmud.name/pkg/cmd/pkg@latest --help
```

Or install it, and reinstall to pick up a newer release:

```bash
go install go.saifmahmud.name/pkg/cmd/pkg@latest
```

The create-go-project skill always runs `@latest`, so an installed copy of the skill scaffolds with the newest templates and recipes; an old `go install`ed `pkg` keeps the templates of its release. `pkg version` prints the release that's running. Inside this repository, `go run ./cmd/pkg` runs the checkout's own.

## Commands

### new

```bash
pkg new --type http-service|cli-tool [--layout standalone|unit] --name <name> --module <module path> [--dir <dir>] [--description <text>] [--json]
```

Writes a create-go-project scaffold from the templates in the running release: an HTTP service or a command-line tool, as its own repository (`standalone`, the default) or as a unit in a monorepo (`unit`). The name is lowercase letters, digits and `-`, starting with a letter and ending with a letter or digit, and becomes the environment prefix uppercased with `-` as `_`; the module path is checked as the go command checks it. Every input is checked before anything is written.

A standalone scaffold goes in `--dir`, the current directory by default. A unit needs a git repository: it goes in `--dir`, `services/<name>` under the repository root by default, and gets only its own files, since the repository's root holds `.go-version`, `mise.toml`, `.golangci.yml`, `make/` and CI already; its Makefile includes the root's shared make files by the relative path back to the root.

`pkg new` creates the target directory when it's missing and writes only the paths its manifest names inside it. A file that exists is never replaced: it's skipped and reported, so the agent merges the scaffold's lines into it, and running `pkg new` again changes nothing. `--description` replaces the templates' TODO description text.

The report, as text or with `--json` as one JSON document, lists the files written and skipped, the binary's name (the module path's last element, which `go build .` names it after), the lines a unit adds to the repository's root `.gitignore`, `.gitattributes`, `go.work` and `.golangci.yml`, and the steps that finish the scaffold, in order: install the tools, fetch, generate, fix, lint, build and test, scan, smoke-test, check tidiness and report. The fetch resolves this repository's modules at their newest release; the Go version and the golangci-lint, modernize, mockgen and govulncheck versions are the ones this repository pinned when the running release was made. Later releases only add to the flags and the JSON report's fields, so a copy of the skill written against an earlier release keeps working.

### docs

```bash
pkg docs [<module> [<topic>]] [--section configuration|exported-members|test-helpers]
pkg docs layout
```

Prints a module's recipes at the version the current project uses. A module is named by its package name (`httphealth`) or its module path. Inside a project, a module or a workspace, it reads the README the project resolves: the local directory a workspace or replacement names, or the version `go.mod` requires; outside a project, or in one that doesn't use the module, the newest release. It goes by `go.mod` even when the project has a `vendor` directory. A failure the go command reports in resolving or downloading it fails the command, with the go command's reason, rather than falling back. It reads modules through the go command, so the host's `GOPROXY`, `GOPRIVATE`, `GONOSUMDB`, `GOFLAGS` (any `-mod` aside) and checksum database apply, and it downloads from a temporary directory, so the project's `go.sum` never changes.

It prints the README's Usage section, then, for a module whose wiring has a set place in a scaffold, where it goes, such as the function that lists readiness checks. A topic prints only the heading under Usage, at any depth, whose text matches it, ignoring case and treating spaces and hyphens alike, down to the next heading at its level or above; an unknown topic lists the headings there. `--section` prints the Configuration, Exported Members or Test Helpers section instead. Everything is printed as the README has it, and a README from before the outline, with no Usage section, is printed whole.

With no module, it lists every library module of this repository as of the running release, with its module path and overview, without the network. `pkg docs layout` prints the layout of a `pkg new` scaffold: its shape, its tree, and the recipes for a domain module, a handler, a server, a command, request ids, a command-line tool's operator config and a new lint ban.

### readme lint

```bash
pkg readme lint <dir>...
```

Reports each way a module's README departs from the outline for its directory's place, one line per problem as `<absolute path>:<line>:<column>: <message>`, and exits 1 when there's any. A directory under `tools/` has no outline and passes as it is; one under `cmd/` takes the command outline; any other holding a `go.mod` takes the library outline, which [openspec/config.yaml](../../openspec/config.yaml) describes; any other directory is reported. Every module's `make lint` runs it on the module's directory, and the root's `make check-readmes` on every module in `go.work`.

### readme new

```bash
pkg readme new <dir>
```

Writes the skeleton of the outline for the directory's place to its `README.md`, titled with the directory's path from the repository root, with a Test Helpers section when `testing/<package>test` holds a module. It never replaces a README that's there. Replace each TODO, then `pkg readme lint` checks the result.
