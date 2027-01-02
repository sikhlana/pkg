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

## Functions on a type are its methods

What a value does is found on the value. `c.Remember` sits beside `c.Put` in the editor, in `go doc` and in the README, and a reader who holds a `*cache.Cache` needs to know no second place to look. cache once had its untyped calls as methods and its typed ones as functions taking the cache, the only shape Go allowed before 1.27, when a method couldn't take type parameters of its own. Functions were only ever the workaround for that limit, so now that it's gone, typed and untyped calls read alike. Unexported functions follow the same rule, so nobody has to ask whether a function is an exception or only hasn't been moved yet.

The constitution lists what stays a function. Most of that list explains itself: a constructor has no value yet, and a function that has to match a signature can't choose its own. These need a reason:

- **A function handed to fx** stays one because fx reads its parameter types. As a method on `*Spec`, a constructor would ask the graph for a `*Spec`, which nothing provides, and the app would fail at startup.
- **fxwiring's `Settings`, `AsSettings` and `FactoriesOf`** stay because released modules call them ([docs/wiring.md](./wiring.md)).
- **An entry point whose struct only carries the call's arguments**, `Run(ctx, Options)`, isn't something the options do. A helper it hands them on to is a method on them, which saves passing them along.
- **No choice** covers two cases. A method can't be declared on one instantiation of a generic type, as crypt's `decode` would need for `Opened[[]byte]`. And a function that needs a pointer to a type whose methods take values, as httpproblem's `definedMembers` does, would mix receivers on that type.
- **A function that isn't about the value** only calls it, as `cli.Main` does the function it's given, or takes it along, as configvalidator's walk does its path while it walks a `reflect.Value`.
- **Test helpers** take `t` first and what they check second, which is how Go tests are written, and no consumer sees them. The files of a `testing/<module>test` package that aren't tests are code consumers run, so the rule holds there.

Two kinds are easy to confuse. A function that turns one value into another shape is about that value, and is its method (`CORSConfig.echoConfig`). One that assembles a value from several parts is a constructor, and stays a function.

## Stores and backends

A store or backend is named for what operator config calls it, then the module it serves: `store: redis` picks `rediscache`, and `backend: ssh` picks `sshdialer`. The operator's word leads to the package, and every backend of one module reads alike where an app lists them. In a client's group such a package starts with its client's name, which is usually the operator's word too. It isn't always: `driver: sftp` picks `sshfilesystem`, since SFTP is what an operator asks for and sshclient is what it builds on. The other order, for a module nested in the one it serves, was turned down because it would call the socks5 backend `dialersocks5`, apart from the `sshdialer` listed beside it. Keeping both, one for layers over another store and one for backends, would need a judgment on every new module.

It lives with the client it builds on, or else with the module it serves. `rediscache` takes redisclient's `Config` into its own section and changes when the client does, so it sits beside it in `redis/`. `tieredcache` and `socks5dialer` build on no client here, and so have only cache and dialer to sit with. They're modules inside those directories, not packages of cache and dialer, because their tests run the conformance suite of the module they serve, which requires that module; tieredcache would also bring broadcast into cache's dependencies.

No group is made for one backend alone. A group is for a client and what builds on it, or for a family of modules such as `http`, and a directory that holds a single backend says nothing its package name doesn't. A module's directory isn't a group either, even with a module nested in it. If it were, `<group>/<group><name>` would apply there and ask for the other order again.

## Moves are checked, not trusted

Applying the rule moved code in every module at once, so each move was checked mechanically: every non-import line before and after compared as a multiset, `go doc` output compared, and test counts compared. A move that changed a line showed up as a difference, and the only differences allowed were regrouped declarations and build tags. A refactor of this kind should be checked the same way.
