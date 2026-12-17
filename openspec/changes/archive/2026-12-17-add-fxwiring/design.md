# Design

## Context

See proposal.md for why. What shapes the approach:

- A named instance is wired today as `redisclient.ProvideClient` and `httpserver.ProvideServer` do it:
  - an `fx.Module` scope per call;
  - the caller's constructor provided `fx.Private` under a fixed tag, safe because the scope is per instance;
  - a closure capturing the name, which builds the instance and tags its result, with every input positional under
    `fx.ParamTags`;
  - a name supplied into a module-wide group, where a module needs the full list.
- A singleton module is `fx.Module("<module>", fx.Provide(New))`, taking its Config from the graph. Some, such as log
  and httpvalidation, have no Config at all.
- fx v1.24.0 refuses `fx.ParamTags` on a function that also takes an `fx.In` struct ("fx.In structs cannot be annotated
  with fx.ParamTags or fx.From", `annotated.go`), which is why today's instance wiring takes every input positionally.
  dig resolves an `fx.In` struct nested in another, field by field.
- fx v1.24.0 accepts `fx.Private` in `fx.Supply` as well as `fx.Provide`.
- Struct tags are literals, so a module's `Params` can't use a tag fxwiring computes. Group tags are exported constants
  in struct tags, so a method can't produce them.
- configloader lowercases map keys and reads `.` as nesting. queue already limits queue names to lowercase letters,
  digits, `-` and `_` for that reason.
- The rules this serves come from the constitution rewrite that lands first:
  - code declares the names that exist, and operator config may name only those;
  - `mode` resolves among declared backends;
  - developer settings are one struct: a `Spec` for named instances, `Settings` for singletons.

## Goals / Non-Goals

**Goals:**

- One implementation of the name check, the tag formats, the instance and singleton composition, and the
  declared-set check, used by every module that wires into fx.
- Consumers keep the API they have: each module's exported helpers stay, now built on fxwiring.

**Non-Goals:**

- Runners (kernelrun), config loading (configloader) and validation (configvalidator).
- Adopting it in any module here. Each family's config rework adopts it.
- Detecting repeated names in a module's own groups, such as registered stores. Adopters keep their `ErrDuplicate*`
  sentinels for those.
- configloader's app-name check, whose rule differs. It keeps its own `ErrInvalidName`.

## Decisions

### 1. One module-scoped value per module

A module holds `var wiring = fxwiring.For("redisclient")`, and every function hangs off it as a method, so the module
name is written once and every tag and error carries it.

- **Module names:** lowercase letters and digits, in segments joined by `/`, as package paths below a module root are
  (`telemetry/trace`).
- **Panics:** `For` panics on an invalid module name, starting "fxwiring: For:". The methods taking a kind panic the
  same way on an invalid one. Module names and kinds are constants, and a bad one is a programming error, as with
  `regexp.MustCompile`.
- **The methods:** `Module`, `Instance`, `Singleton`, `Declare`, `CheckNames`, `Choose`, `CheckName`, `NameTag` and
  `InstanceGroupTag`. They're plain, not generic: Go methods can't take type parameters, and fx resolves constructors
  by reflection anyway.
- **The settings helpers:** `Settings[S]` and `AsSettings[S]` are generic package functions taking the `Wiring`, since
  they must be bound to the module's own Settings type (Decision 6), and a method can't take a type parameter.
- **`wiring.Module(opts...)`:** `fx.Module(module, opts...)`, for modules whose Module isn't a singleton, so the name
  isn't written twice.

Rejected: passing the module name to every call, which repeats it at every call site and invites a typo per call.

### 2. One name rule, matched exactly

Every name fxwiring checks, instance or declared, is non-empty and holds only lowercase ASCII letters, digits, `-` and
`_`. Names are matched exactly. Saif chose this on 2026-12-17 over keeping today's instance characters (both cases and
`.`), because a name with a capital or a dot can never be reached from a config map. It narrows instance names when
each module adopts fxwiring, and the constitution's instance-name line changes with it (Decision 11).

### 3. One set of sentinels, re-exported

There are five sentinels: `ErrInvalidName`, `ErrUndeclared`, `ErrChoiceRequired`, `ErrNothingDeclared` and
`ErrInvalidBuild`. A module re-exports every one its errors can carry under its own name
(`var ErrInvalidName = fxwiring.ErrInvalidName`), so callers match through the module they use, as the constitution's
every-failure-is-a-sentinel rule asks. `ErrInvalidBuild` is one of them wherever a consumer writes the spec
constructor, since a constructor returning another type than build's spec produces it. One value means `errors.Is` also
matches another module's error of the same kind. It's the same failure, so that's accepted. Errors name the module and
the name.

`wiring.CheckName` is the same check, for a module that validates a name it's given at runtime, so its error names the
module too.

### 4. Tags

`wiring.NameTag(purpose, name)` and `wiring.InstanceGroupTag(purpose, name)` build the documented formats.

- **Module-wide groups:** their tags stay exported literal constants in each module (`queue.BackendGroup`), since
  struct tags need constants.
- **Private tags:** tags private to an instance, with their action segment (`::provided`), are fxwiring's own and not
  exported.
- **Re-exports:** a module keeps its exported helpers, such as `NameTag(name)` and `MiddlewareGroup(name)`, as one-line
  calls fixing the purpose. Consumers never import fxwiring, and those one-liners give them a typed, documented helper.

### 5. Named instances: `wiring.Instance(name, spec, build, opts...)`, through an adapter fxwiring builds

```go
func ProvideClient(name string, spec any, anns ...fx.Annotation) fx.Option {
	return wiring.Instance(name, spec, newClient,
		fxwiring.SpecAnnotations(anns...),
		fxwiring.ResultTags(NameTag(name)))
}

func newClient(name string, s Spec, p ClientParams) (redis.UniversalClient, error) { /* ... */ }
```

- **build's signature:** the name, then the spec, then any extras the module tags (`fxwiring.ParamTags`, such as
  httpserver's `MiddlewareGroup(name)`), then optionally one Params struct, returning the result and optionally an
  error.
- **The adapter:** because fx won't put `fx.ParamTags` beside an `fx.In` struct, fxwiring builds the provided function
  itself:
  - a struct type from `reflect.StructOf`, embedding `fx.In`, with a field for the spec under the instance's private
    tag, one field per extra under its tag, and build's Params as a nested, untagged field;
  - a `reflect.MakeFunc` function taking that struct, calling build with the name closed over.

  `fx.Annotate` is used only for `ResultTags` and `As`. The reflection runs once, at wiring, not per call.
- **Mistakes:** build with the wrong shape (nil, variadic, no name or spec first, Params not last, or not returning one
  value optionally followed by an error), or a spec that doesn't return exactly build's spec parameter, optionally
  followed by an error, fails startup with an error matching `ErrInvalidBuild`, naming the module, the instance and the
  types. A variadic build is refused because the adapter passes one value per parameter. The spec's type is checked
  because fx would otherwise report it missing under the private tag, naming neither the instance nor the mismatch,
  and consumers write the spec constructor, so returning `*Config` where build takes `Config` is an easy mistake.
- **Scope:** one `fx.Module(module)` per instance, with the spec constructor provided `fx.Private` under the private
  tag, so only that instance's build sees it.
- **Annotations:** `SpecAnnotations` are applied after fxwiring's own, keeping the existing rule that an annotation
  repeating what the helper sets fails startup with fx's error.
- **Declaration and repeats:** the name joins the module's declared set of kind `instance` (or the kind `fxwiring.Kind`
  gives). It's also supplied, not privately, as a marker under `name:"<module>:instance::wired:<name>"`, so wiring the
  name twice fails startup through fx's duplicate error, whatever the kinds and whatever the result is tagged or
  converted to.
- **Options:** each `SpecAnnotations`, `ParamTags` and `ResultTags` adds to what earlier ones gave, and each `As` adds
  its own `fx.As`, so passing an option twice keeps both.

### 6. Singletons: `wiring.Singleton(build, opts...)` with `Settings`

```go
var Module = wiring.Singleton(New)

func New(cfg Config, s Settings) (*Hasher, error) { /* ... */ }

func WithSettings(s Settings) fx.Option { return fxwiring.Settings(wiring, s) }
func AsSettings(v any) any              { return fxwiring.AsSettings[Settings](wiring, v) }
```

- **build's signature:** the Settings parameter is build's last, or its last before an optional trailing Params struct.
  Parameters before it come from the graph untagged, such as a module's Config, so `New(s Settings)` and
  `New(cfg Config, s Settings, p Params)` both work.
- **The adapter:** fxwiring builds the same kind of adapter as for instances, with the Settings field under the module's
  settings tag marked optional, so the zero `Settings` arrives when none was supplied.
- **The Settings check:** the parameter taken as Settings must be a struct type named `Settings`, the constitution's
  name for it. Anything else fails startup, naming the module, so a build with a Config and no Settings, such as
  `New(cfg Config, p Params)`, can't have its Config silently taken as optional Settings and arrive as the zero value.
- **Supplying:** `fxwiring.Settings[S]` supplies a value under that tag; `fxwiring.AsSettings[S]` annotates a value or a
  constructor. A second supply fails startup with fx's duplicate error. Both are bound to the module's exact Settings
  type `S`, since dig keys a value by its type and tag, so Settings of any other type, another package's or a pointer,
  would never reach build and it would get the zero value:
  - `Settings` takes an `S`, which the module's `WithSettings(s Settings)` passes on, so a wrong type doesn't compile.
  - `AsSettings` takes `any` and panics, "fxwiring: AsSettings:", naming the module, unless the value is an `S` or a
    constructor whose first result is exactly `S`.
  - Both panic, naming the module, if `S` isn't a struct named `Settings`: only a module's own re-export can get that
    wrong, so it needs no sentinel.
- **Known limit:** a Settings value goes in `fx.Supply` (or `WithSettings`) and a constructor in `fx.Provide`. A
  constructor passed to `fx.Supply` supplies the func itself under the tag, and build's Settings stay zero with no
  error: fx can't tell an unused value under a tag from one never given, and no signature change closes it without
  breaking the repo's AsX convention, whose value-or-constructor helper goes in either. The godoc and the README state
  the pairing as a rule.
- **Result:** `wiring.Module(...)` holding build and any further `fx.Option`s the module passes.

### 7. A narrow exception to the Params rule

Constructors wired through fxwiring take the inputs whose tags only exist at wiring time positionally, before an
optional Params struct: an instance's name, spec and tagged extras, or a singleton's settings and the graph inputs
before them. The constitution's existing exception stays beside it for constructors fxwiring doesn't wire whose tags
depend on an instance name, such as `httpserver.ProvideRunner`'s and `httphealth.ProvideCheck`'s, which keep positional
parameters under `fx.ParamTags`.

Rejected: Params fields with hand-written tags plus a test per module pinning that they match fxwiring's. That's one
more thing to keep in step in every module.

### 8. Declared sets: `wiring.Declare` and `wiring.CheckNames`

```go
func (w Wiring) Declare(kind, name string) fx.Option
func (w Wiring) CheckNames(kind, section string, names any) fx.Option // names: a constructor returning []string
```

- **Declaring:** `Declare` supplies the name into the module's group for the kind (`group:"<module>:<kind>::declared"`).
  Repeats count once.
- **Checking:** `CheckNames` registers an `fx.Invoke` taking that group and the operator's names, so the check runs
  while the graph is built, before any start hook, in every command that lists the module. A names that isn't a
  constructor returning `[]string`, optionally followed by an error, such as one returning the config's map itself,
  fails startup with `ErrInvalidBuild`, naming the module.
- **Errors:** one per undeclared name, joined, each matching `ErrUndeclared`, naming the key `<section>.<name>` and the
  declared names, as in "queues.renders names no declared queue; declared: emails, orders". Both the undeclared keys
  and the declared names come in sorted order, since dig shuffles groups.

### 9. Choices: `wiring.Choose`

```go
func (w Wiring) Choose(kind, key, chosen string, declared []string) (string, error)
```

- **Shape:** a method a module calls in the constructor that picks its backend. The module already holds its
  registered backends there, so no tag is needed. `key` is the config key as written, such as `mode`.
- **Order of checks:**
  1. `ErrNothingDeclared` when nothing is declared, whatever was chosen, since that's a wiring problem.
  2. The chosen name when declared.
  3. The only declared name when none was chosen.
  4. `ErrChoiceRequired` when none was chosen among several.
  5. `ErrUndeclared` when the chosen name isn't declared.
- **Errors:** each names the module, the key and the declared names, sorted.

### 10. Proven on two modules before it ships

Before review, the implementation ports `redisclient.ProvideClient` (the provider shape, with its Config standing in as
the spec) and `password.Module` (the singleton shape, `New(cfg, s)`), in a scratch copy against the working
tree.

- **Tests:** their full suites run, redisclient's with Docker for its testcontainers tests.
- **Allowed edits:** only those the new signatures force at call sites, such as password's `New(Params{...})` calls,
  each recorded.
- **Not committed:** each module adopts fxwiring in its family's change.

**Record (task 6.1, 2026-12-17).** Both ports pass their full suites under `-race`: redisclient's 86 tests, with the
four Docker-backed ones (TestRedis, TestRedisPassword, TestRedisTLS, TestRedisClusterBehindOneEndpoint), and
password's 89. Each copy ran against its own go.work holding only it and `fx/fxwiring`.

- **redisclient edits:**
  - `client.go`: `ProvideClient` is `wiring.Instance(name, constructor, newClient, SpecAnnotations(anns...),
    ResultTags(NameTag(name)))`; the closure became `newClient(name string, cfg Config, p clientParams)`, with an
    unexported `clientParams` holding the Provider, Lifecycle, optional loggerInstall and optional MeterProvider;
    `NameTag` calls `wiring.NameTag("client", name)`; `builtConfig` is gone.
  - `module.go`: `checkName` is gone; `var wiring = fxwiring.For("redisclient")` is added.
  - `errors.go`: `ErrInvalidName = fxwiring.ErrInvalidName`.
  - No test changed.
- **password edits:**
  - `password.go`: `Params` is gone; `New(cfg Config, _ Settings) *Hasher`.
  - `module.go`: `Module = wiring.Singleton(New)`, plus `Settings struct{}` (no settings yet), `WithSettings` and
    `AsSettings`.
  - Forced call site: `helpers_test.go`'s `New(Params{Config: cfg})` became `New(cfg, Settings{})`. The README's two
    `New(Params{...})` examples would change the same way; they weren't touched.
- **API changes the ports forced:** none in fxwiring. In the modules:
  - password: `Params` removed and `New`'s signature changed, which breaks callers, with `Settings`, `WithSettings` and
    `AsSettings` added.
  - redisclient: no signature changes. `ErrInvalidName` still matches through `errors.Is`, but its text changes from
    "invalid client name" to fxwiring's, and names with capitals or dots are refused. No redisclient test used one.
- **Lines lost** (non-test Go): redisclient 202 to 182 across `client.go`, `module.go` and `errors.go` (-20). password
  167 to 178 across `module.go` and `password.go` (+11), from the Settings helpers it didn't have.
- **Seen on the way:**
  - A go.mod requirement of the unpublished `fx/fxwiring` fails even in workspace mode, because go reads its go.mod at
    the tag, so the ports drop the requirement and resolve it through go.work alone. Adopters wait for fxwiring's
    release, as the published-siblings rule already says.
  - fx's own missing-dependency and duplicate errors name the adapter as `reflect.makeFuncStub`, since fx can't see the
    build behind it. The instance's result type and tag, and fx's stack, which points at the `ProvideX` call, still
    identify it.

### 11. Constitution wording

Task 7.2 writes exactly this into `openspec/config.yaml`, in fx integration, so this proposal's review is where the
wording is settled.

1. It replaces the Params rule, keeping its opening:

   ```text
     - Every constructor registered with fx.Provide takes a single Params
       struct embedding fx.In, even for one dependency. Name it Params, or
       by purpose (PublisherParams) when a module has several. The
       fx.Lifecycle field is named Lifecycle. Optional dependencies use
       `optional:"true"`. Two exceptions take inputs whose tags are only
       known at wiring time positionally. A constructor wired through
       fx/fxwiring takes them before an optional Params: an instance's
       name, spec and tagged extras, or a singleton's settings and the
       graph inputs before them. One fxwiring doesn't wire whose tags
       depend on an instance name (a runner) takes positional parameters
       annotated with fx.ParamTags.
   ```

2. It replaces the instance-names line:

   ```text
     - Instance names (a named server) and every name a module declares
       are non-empty and limited to lowercase letters, digits, "-" and
       "_", so operator config can reach them as map keys and they read
       cleanly in tags, runner names and logs. Modules check them through
       fx/fxwiring, and an invalid one fails startup through fx.Error with
       the module's re-export of fxwiring's ErrInvalidName.
   ```

3. It adds a line after it:

   ```text
     - Modules wire names, tags, instances, settings and declared sets
       through fx/fxwiring, which consumers never import. A module
       re-exports every fxwiring sentinel its errors can carry, and keeps
       the helpers consumers call (NameTag, WithSettings) as its own. A
       module moves to fxwiring, and to the name rule above, in its
       family's config change; until then it keeps its own wiring.
   ```

   The last family change to adopt fxwiring removes that final sentence.

## Risks / Trade-offs

- [Every fx module will depend on fxwiring, so a breaking change cascades] → The API stays small, depends on fx alone,
  and is proven on two modules before release (Decision 10). It's 0.x, so a break costs a minor release per adopter.
- [The adapter is reflection over fx's and dig's struct conventions] → It's the mechanism fx's own annotations use
  (`reflect.StructOf` with an embedded `fx.In`). Its tests cover every build shape, and a wrong shape fails startup
  naming the module and instance.
- [One sentinel matches across modules] → Accepted (Decision 3): the same failure, with every error naming its module.
- [The positional exception loosens the Params rule] → Limited to inputs whose tags only exist at wiring time, in a
  fixed order (Decision 7).
- [Instance names narrow to lowercase] → Each family change that adopts fxwiring says so in its upgrade notes. A
  rejected name fails startup, naming it.
- [Wiring mistakes surface at startup, not compile time] → Inherent to fx. fxwiring's errors name the module and the
  instance, and each adopter's tests run its module under `fxtest`.

## Migration Plan

Nothing migrates in this change. The constitution rewrite lands first, and this change's proposal is committed on a
fresh branch from `origin/main` after it. Each family change then adopts fxwiring and moves its config by the new
rules, and the constitution says modules not yet moved keep their own wiring (Decision 11, item 3). The last family
change to adopt fxwiring removes that sentence.

## What happened

- Shipped in one pull request, after the constitution rewrite merged as #152. The proposal review took 3 rounds and
  27 findings; the implementation review took 4 rounds, the last with nits only. Every fix is listed under Review
  fixes.
- Deviations from the plan:
  - The settings helpers became the generic package functions `fxwiring.Settings[S]` and `fxwiring.AsSettings[S]`,
    bound to the module's exact Settings type, rather than methods.
  - A fifth sentinel, `ErrInvalidBuild`, covers builds, specs and names constructors of the wrong shape, and adopters
    re-export it like the other four.
  - The spec gained the requirement "A build of the wrong shape fails startup" and the scenarios the review fixes
    imply.
- The proof ports passed their full suites after every round: redisclient lost 20 lines of wiring, and password gained
  11 for Settings helpers it didn't have.
- Open follow-ups:
  - Each family change adopts fxwiring.
  - The last of them removes the "until then" sentences from the constitution: this change's fxwiring line and #152's
    config line.
  - fx's own errors still name the adapter as `reflect.makeFuncStub`, a known cost recorded in `docs/wiring.md`.

## Review fixes

Round 1 (2026-12-17), each with a test that failed before the fix:

1. Settings of the wrong type were dropped silently: a constructor returning `*Settings` under `AsSettings` left the
   singleton on its zero Settings. `Settings` now fails startup and `AsSettings` panics on any type but a struct named
   `Settings` (Decision 6), tested with pointers, another struct and nil, as values and as constructors.
2. The option setters assigned, so an option passed twice dropped the first. They append now (Decision 5), tested by
   passing `SpecAnnotations`, `ParamTags` and `As` twice each.
3. The wired-name marker carried the kind, so one name wired under two kinds was accepted. The marker leaves the kind
   out (Decision 5), and the repeated-name test covers two kinds.
4. A nil build crashed in reflection. It gets the shape error, for `Instance` and `Singleton`.
5. A wrong build shape was a plain error. It wraps the new `ErrInvalidBuild` (Decision 3), in errors.go and the
   README.
6. Godoc named fx symbols without links. They're linked now.

Round 2 (2026-12-17):

1. Round 1's Settings check only asked for a struct named `Settings`, so another package's `Settings` still passed and
   the build got the zero value. Deviation from Decision 1's plain methods: `Wiring.Settings` and `Wiring.AsSettings`
   became the generic package functions `fxwiring.Settings[S]` and `fxwiring.AsSettings[S]`, bound to the module's
   exact Settings type (Decision 6). Round 1's runtime error from `Settings` is gone, since a wrong type no longer
   compiles. Tested with another package's `Settings` (a fixture under `testdata/`), pointers, a correct value and
   correct constructors. The password port's `WithSettings` and `AsSettings` moved to the new calls.
2. A nil spec or names constructor crashed inside fx. A spec or names that isn't a func now fails startup with
   `ErrInvalidBuild` (Decisions 3, 5 and 8), each tested with nil and a non-func.
3. A variadic build passed `Instance`'s shape check and panicked when called. A variadic build now fails the shape
   check for `Instance` and `Singleton`. Only `Instance`'s test failed first: a variadic last parameter is a slice, so
   `Singleton`'s Settings check already refused it.
4. The spec gained the scenarios round 1's fixes implied: one name under two kinds, Settings of another type, and the
   requirement "A build of the wrong shape fails startup".

Round 3 (2026-12-17), each with a test that failed before the fix:

1. The shape checks looked only at inputs, so a build returning nothing, only an error or two values, and names
   returning anything but `[]string`, such as the config's map, failed with fx's own error naming
   `reflect.makeFuncStub`. Builds must now return one value, optionally followed by an error, and names `[]string`,
   optionally followed by an error, or startup fails with `ErrInvalidBuild` (Decisions 5 and 8).
2. A spec constructor returning another type than build's spec parameter, such as `*Spec` for `Spec`, failed with fx's
   missing-type error under the private tag. `Instance` now compares the two and fails with `ErrInvalidBuild`, naming
   the module, the instance and both types (Decision 5). Round 2's nil and non-func spec errors now say the same.
3. Since a consumer's spec constructor can produce `ErrInvalidBuild`, its "needn't re-export" note is gone from the
   godoc, the README and Decision 3. The README's provider example and the redisclient port re-export it.

The spec's requirement "A build of the wrong shape fails startup" now names the results and the spec's type, with a
scenario for a spec returning a pointer.

Round 4 (2026-12-17), the last:

1. `AsSettings` given a constructor but passed to `fx.Supply` supplies the func itself, leaving build's Settings at
   zero. No code change closes it, so the godoc and the README now state the pairing as a rule, and Decision 6 records
   it as a known limit.
2. `TestUndeclaredNameCheckRunsBeforeStart` asserted a start hook never ran in an app that's never started, which
   can't fail. It now asserts only that `fx.New` itself returns `ErrUndeclared`. Moving the check into a start hook
   made it fail, and it passed again once the check moved back.

Not acted on: `ParamTags` passing a malformed tag through, since module authors write tags as constants and their
tests catch a wrong injection; and errors naming `reflect.makeFuncStub`, already recorded in the proof record.

## Docs rollup at archive

Decisions 1, 3, 5, 7 and 8 went into a new `docs/wiring.md` at archive (one module-scoped value, one set of sentinels,
the reflection-built adapter, the positional exception, declare-then-check), with Decisions 2, 6 and 9 beside them (the
name rule, Settings bound to the module's type with its known limit, and how a mode resolves). The root README links
it.
