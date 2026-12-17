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
- **The methods:** `Module`, `Instance`, `Singleton`, `Settings`, `AsSettings`, `Declare`, `CheckNames`, `Choose`,
  `CheckName`, `NameTag` and `InstanceGroupTag`. They're plain, not generic: Go methods can't take type parameters, and
  fx resolves constructors by reflection anyway.
- **`wiring.Module(opts...)`:** `fx.Module(module, opts...)`, for modules whose Module isn't a singleton, so the name
  isn't written twice.

Rejected: passing the module name to every call, which repeats it at every call site and invites a typo per call.

### 2. One name rule, matched exactly

Every name fxwiring checks, instance or declared, is non-empty and holds only lowercase ASCII letters, digits, `-` and
`_`. Names are matched exactly. Saif chose this on 2026-12-17 over keeping today's instance characters (both cases and
`.`), because a name with a capital or a dot can never be reached from a config map. It narrows instance names when
each module adopts fxwiring, and the constitution's instance-name line changes with it (Decision 11).

### 3. One set of sentinels, re-exported

There are four sentinels: `ErrInvalidName`, `ErrUndeclared`, `ErrChoiceRequired` and `ErrNothingDeclared`. A module
re-exports every one its errors can carry under its own name (`var ErrInvalidName = fxwiring.ErrInvalidName`), so
callers match through the module they use, as the constitution's every-failure-is-a-sentinel rule asks. One value
means `errors.Is` also matches another module's error of the same kind. It's the same failure, so that's accepted.
Errors name the module and the name.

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
- **Mistakes:** build with the wrong shape (no name or spec first, Params not last) fails startup with an error naming
  the module and the instance.
- **Scope:** one `fx.Module(module)` per instance, with the spec constructor provided `fx.Private` under the private
  tag, so only that instance's build sees it.
- **Annotations:** `SpecAnnotations` are applied after fxwiring's own, keeping the existing rule that an annotation
  repeating what the helper sets fails startup with fx's error.
- **Declaration and repeats:** the name joins the module's declared set of kind `instance` (or the kind `fxwiring.Kind`
  gives). It's also supplied, not privately, as a marker under `name:"<module>:<kind>::wired:<name>"`, so wiring the
  name twice fails startup through fx's duplicate error, whatever the result is tagged or converted to.

### 6. Singletons: `wiring.Singleton(build, opts...)` with `Settings`

```go
var Module = wiring.Singleton(New)

func New(cfg Config, s Settings) (*Hasher, error) { /* ... */ }

func WithSettings(s Settings) fx.Option { return wiring.Settings(s) }
func AsSettings(v any) any              { return wiring.AsSettings(v) }
```

- **build's signature:** the Settings parameter is build's last, or its last before an optional trailing Params struct.
  Parameters before it come from the graph untagged, such as a module's Config, so `New(s Settings)` and
  `New(cfg Config, s Settings, p Params)` both work.
- **The adapter:** fxwiring builds the same kind of adapter as for instances, with the Settings field under the module's
  settings tag marked optional, so the zero `Settings` arrives when none was supplied.
- **The Settings check:** the parameter taken as Settings must be a struct type named `Settings`, the constitution's
  name for it. Anything else fails startup, naming the module, so a build with a Config and no Settings, such as
  `New(cfg Config, p Params)`, can't have its Config silently taken as optional Settings and arrive as the zero value.
- **Supplying:** `wiring.Settings` supplies a value under that tag; `wiring.AsSettings` annotates a value or a
  constructor. A second supply fails startup with fx's duplicate error.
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
  while the graph is built, before any start hook, in every command that lists the module.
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

## Docs rollup at archive

Decisions 1, 3, 5, 7 and 8 (one module-scoped value, one set of sentinels, the reflection-built adapter, the positional
exception, declare-then-check) are durable rationale for a new `docs/wiring.md`.
