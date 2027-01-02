# Code layout

[openspec/config.yaml](../openspec/config.yaml)'s Module layout section says where code goes. This page says why. The full discussion is in the archived [httpserver-spec-constructor](../openspec/changes/archive/2026-10-20-httpserver-spec-constructor/design.md) change, where the rule was written and applied to every module.

## One file per idea

A file named for one idea answers "where is X?" before anyone opens it: the Provider is in `provider.go`, the options in `options.go`, the server in `server.go`. The rule came from `http/httpserver`'s `httpserver.go`, which had grown to hold the server, the Provider and its options once the Provider took options. Splitting by idea, rather than by size, keeps a file's contents predictable as it grows; a small idea isn't worth a file, so it may stay with what uses it.

`<package>.go` is the exception that names the package rather than an idea: it holds the entry point (`kernelrun.Run`, `log.New`, `configloader.Load`) or only the package doc. Six packages already put their entry point there, and renaming those files to fit a doc-only rule would have bought nothing.

## Helpers live with their idea

An idea's `ProvideX`, `WithX` and `AsX` go in `x.go` when it exists, beside the type they wire, so changing an idea touches one file. A small idea's helpers stay in `module.go`, which otherwise holds only the `Module` variable and wiring that spans ideas. The first wording put every `AsX`/`WithX` pair in `module.go`, which split `log`'s format from its helpers and left unpaired helpers such as `WithMiddleware` with no clear home.

## Every sentinel in errors.go

Sentinels are a package's documented failure modes, and a caller matching them wants the list in one place. Keeping each with the idea that returns it was tried first, with shared ones in `module.go`; it needed a judgment on every error, and an error had to move the day a second idea returned it, as httpserver's `ErrNilHandler` did. `errors.go` needs no judgment. Error types that only report failures go there too; one that is the subject of its own file, such as cli's `ExitError` in `exit.go`, stays with it.

## Tests beside their file

`x_test.go` tests `x.go`, so a change and its tests sit next to each other and a test file never outlives the code it tested. `helpers_test.go` and `export_test.go` hold shared plumbing, and a test that drives the package through its entry point to check behaviour spanning several files stays in `<package>_test.go`: forcing it into one idea's file would misdescribe what it tests.

## Stores and backends

A store or backend is named for what operator config calls it, then the module it serves: `store: redis` picks `rediscache`, and `mode: ssh` picks `sshdialer`. The operator's word leads to the package, and every backend of one module reads alike where an app lists them. In a client's group such a package starts with its client's name, which is usually the operator's word too. It isn't always: `driver: sftp` picks `sshfilesystem`, since SFTP is what an operator asks for and sshclient is what it builds on. The other order, for a module nested in the one it serves, was turned down because it would call the socks5 backend `dialersocks5`, apart from the `sshdialer` listed beside it. Keeping both, one for layers over another store and one for backends, would need a judgment on every new module.

It lives with the client it builds on, or else with the module it serves. `rediscache` takes redisclient's `Config` into its own section and changes when the client does, so it sits beside it in `redis/`. `tieredcache` and `socks5dialer` build on no client here, and so have only cache and dialer to sit with. They're modules inside those directories, not packages of cache and dialer, because their tests run the conformance suite of the module they serve, which requires that module; tieredcache would also bring broadcast into cache's dependencies.

No group is made for one backend alone. A group is for a client and what builds on it, or for a family of modules such as `http`, and a directory that holds a single backend says nothing its package name doesn't. A module's directory isn't a group either, even with a module nested in it. If it were, `<group>/<group><name>` would apply there and ask for the other order again.

## Moves are checked, not trusted

Applying the rule moved code in every module at once, so each move was checked mechanically: every non-import line before and after compared as a multiset, `go doc` output compared, and test counts compared. A move that changed a line showed up as a difference, and the only differences allowed were regrouped declarations and build tags. A refactor of this kind should be checked the same way.
