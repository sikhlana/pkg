# Tasks

One pull request: the new module `fx/fxwiring` at 0.1.0. It waits for the constitution rewrite of the "Config vs
developer-time wiring" block to merge, and the proposal is committed on a fresh branch from `origin/main` after it. No
other module changes here.

## 1. Scaffolding

- [x] 1.1 Create `fx/fxwiring/` with a `go.mod` for `go.saifmahmud.name/pkg/fx/fxwiring` (go directive from
  `.go-version`, requiring go.uber.org/fx at the version the repo's modules use, and testify), a `VERSION` of 0.1.0
  and a `Makefile` including `make/module.mk`, and run `make gowork`. Done when `go build ./...` passes and `go.work`
  lists the module.

## 2. Names and tags

- [x] 2.1 `fxwiring.go`, `errors.go`: the package doc, `Wiring`, `For` (module names of lowercase segments joined by
  `/`, panicking otherwise with "fxwiring: For:"), the kind check the methods share, `Wiring.Module`,
  `Wiring.CheckName`, `ErrInvalidName`, `Wiring.NameTag` and `Wiring.InstanceGroupTag` (design Decisions 1 to 4).
  Test "Names are checked" and "Tags follow the repo's format", plus `For("telemetry/trace")` succeeding and
  `For("Telemetry")` panicking. Done when the tests run and pass.

## 3. Named instances

- [x] 3.1 `instance.go`: `Wiring.Instance` with the options `SpecAnnotations`, `ParamTags`, `ResultTags`, `As` and
  `Kind`.
  - Build the adapter from `reflect.StructOf` and `reflect.MakeFunc` (Decision 5): an embedded `fx.In`, the spec
    under the instance's private tag, each extra under its tag, build's Params nested, and the name closed over. Use
    `fx.Annotate` only for results.
  - Provide the spec `fx.Private` in the instance's own `fx.Module`, and supply the wired-name marker that makes a
    repeat fail.

  Test under `fxtest`:
  - "An instance is built from its own spec", including a build taking a `ParamTags` extra and a Params struct, and
    one without Params;
  - "A name is wired once", including two instances provided only through `As`;
  - an invalid name failing startup through `fx.Error`;
  - a build of the wrong shape failing startup, naming the module and instance;
  - a `SpecAnnotations` entry that repeats a tag fxwiring sets failing with fx's error.

  Done when the tests run and pass.

## 4. Singletons

- [x] 4.1 `singleton.go`: `Wiring.Singleton`, `Wiring.Settings` and `Wiring.AsSettings`. Build's last parameter, or its
  last before an optional trailing Params, is the Settings, taken through the adapter under the settings tag marked
  optional; earlier parameters come from the graph (Decision 6). Test "A singleton's settings are optional" under
  `fxtest` for the shapes `(Settings)`, `(Config, Settings)` and `(Config, Settings, Params)`: supplied settings arrive,
  absent ones arrive as the zero value, and a second supply fails startup. Also test `AsSettings` on a constructor, and
  a build whose would-be Settings parameter isn't a struct named `Settings`, such as `New(cfg Config, p Params)`,
  failing startup, naming the module. Done when the tests run and pass.

## 5. Declared sets and choices

- [x] 5.1 `declared.go`: `Wiring.Declare` and `Wiring.CheckNames`, with instances declared under kind `instance` by
  `Instance`, and `ErrUndeclared` (Decision 8). Test "Operator names must be declared" under `fxtest`, including the
  joined errors and declared names in sorted order, the check failing in a graph that never starts, and `Declare` with
  an invalid kind panicking. Done when the tests run and pass.
- [x] 5.2 `choose.go`: `Wiring.Choose`, `ErrChoiceRequired` and `ErrNothingDeclared` (Decision 9). Test "A choice
  resolves among declared names" table-driven, including nothing declared with a name chosen. Done when the tests run
  and pass.

## 6. Proof on real wiring

- [x] 6.1 In `.scratch/`, port `redisclient.ProvideClient` onto `Wiring.Instance`, with its Config standing in as the
  spec, and `password.Module` onto `Wiring.Singleton`, with `New(cfg, s)` and `WithSettings`, against this working
  tree (Decision 10). Run each module's full suite, redisclient's with Docker, editing only the call sites the new
  signatures force. Record in design.md every edit, any API change the ports forced, and the lines each module lost.
  Done when both full suites pass on the ports and the record is written. Nothing from the ports is committed.

## 7. Docs and constitution

- [x] 7.1 `fx/fxwiring/README.md`:
  - an overview;
  - a Configuration section saying the module has no Config of its own;
  - Exported Members for every exported symbol;
  - Usage: Standalone with `For`, `CheckName` and `Choose`, which work without fx, and With fx showing one
    provider-shaped and one singleton-shaped module, each with its re-exports.

  Add the `fx/fxwiring` row to the root README's Modules table, in alphabetical order (between faults and
  grpc/grpcserver). Done when every exported symbol has a row and the tables have even columns.
- [x] 7.2 `openspec/config.yaml`, fx integration: rewrite the Params rule and the instance-names line in place, and add
  the fxwiring line after it, exactly as design.md Decision 11 words them. Done when `openspec validate add-fxwiring
  --strict` passes and the three entries match Decision 11 verbatim.

## 8. Verification

- [x] 8.1 Verification on `fx/fxwiring`: `make -C fx/fxwiring fix`, `make -C fx/fxwiring lint`,
  `make -C fx/fxwiring test` (race), `make -C fx/fxwiring vulncheck`. Done when all four pass.
- [x] 8.2 `make sweep` across every module. If it fails, fix and repeat 8.1 and 8.2 until it passes.

## 9. Review fixes, round 1

- [x] 9.1 `singleton.go`: `Wiring.Settings` fails startup through `fx.Error`, and `Wiring.AsSettings` panics with
  "fxwiring: AsSettings:", on a value, or a constructor's first result, that isn't a struct named `Settings`, each
  naming the module. Test pointers, another struct and nil, as values and as constructors.
- [x] 9.2 `instance.go`: `SpecAnnotations`, `ParamTags`, `ResultTags` and `As` append rather than assign. Test passing
  `SpecAnnotations` twice, with both taking effect.
- [x] 9.3 `instance.go`: the wired-name marker leaves the kind out, so one name wired under two kinds fails startup.
  Add that case to the repeated-name test.
- [x] 9.4 `instance.go`, `singleton.go`: a nil build fails startup with the shape error instead of crashing. Test both.
- [x] 9.5 `errors.go`: `ErrInvalidBuild`, wrapped first by both shape errors, with a README row and design.md
  Decision 3 listing it as a fifth sentinel. Tests match it with `errors.Is`.
- [x] 9.6 Link the fx symbols the godoc names (`[fx.ParamTags]` and so on).
- [x] 9.7 Record the fixes in design.md, then repeat 8.1 and 8.2.

## 10. Review fixes, round 2

- [x] 10.1 `singleton.go`: replace `Wiring.Settings` and `Wiring.AsSettings` with the generic functions
  `fxwiring.Settings[S](w, s)` and `fxwiring.AsSettings[S](w, v)`, bound to the module's exact Settings type: both panic
  if `S` isn't a struct named `Settings`, and `AsSettings` panics unless `v` is an `S` or a constructor returning
  exactly `S` first. Test another package's `Settings`, a pointer, and a correct value and constructor. Update design.md
  Decision 6, the README rows and re-export examples, and the password port.
- [x] 10.2 `instance.go`, `declared.go`: a spec or names that isn't a func, nil included, fails startup with
  `ErrInvalidBuild`, naming the module (and the instance for a spec). Test nil and a non-func for each.
- [x] 10.3 `instance.go`, `singleton.go`: a variadic build fails the shape check with `ErrInvalidBuild`. Test both.
- [x] 10.4 `specs/fxwiring/spec.md`: a two-kinds scenario under "A name is wired once", a Settings-of-another-type
  scenario under "A singleton's settings are optional", and the requirement "A build of the wrong shape fails
  startup", each description under 500 characters; `openspec validate add-fxwiring --strict` passes.
- [x] 10.5 Record the fixes in design.md, then repeat 8.1 and 8.2.

## 11. Review fixes, round 3

- [x] 11.1 `instance.go`, `singleton.go`, `declared.go`: a build must return one value, optionally followed by an
  error, and names `[]string`, optionally followed by an error; anything else fails startup with the shape errors
  wrapping `ErrInvalidBuild`. Test no result, only an error, two values and the config's map.
- [x] 11.2 `instance.go`: a spec must return exactly build's spec parameter, optionally followed by an error, or
  startup fails with `ErrInvalidBuild`, naming the module, the instance and both types. Test a pointer and the other
  wrong result shapes.
- [x] 11.3 Drop `ErrInvalidBuild`'s "needn't re-export" note from errors.go, the README and design.md Decision 3, and
  re-export it in the README's provider example and the redisclient port.
- [x] 11.4 Record the fixes in design.md and the spec's wrong-shape requirement, then repeat 8.1 and 8.2.

## 12. Review fixes, round 4

- [x] 12.1 `AsSettings` godoc and its README row: a Settings value goes in `fx.Supply` (or `WithSettings`), a
  constructor in `fx.Provide`, and a constructor passed to `fx.Supply` supplies the func itself, leaving the build's
  Settings at zero. Record it in design.md Decision 6 as a known limit.
- [x] 12.2 `TestUndeclaredNameCheckRunsBeforeStart`: assert the error comes from `fx.New` itself and drop the vacuous
  `started` check, so a check moved into a start hook fails it.
- [x] 12.3 Record the fixes in design.md, then repeat 8.1 and 8.2 and `openspec validate add-fxwiring --strict`.

## Workflow follow-up

- Before archiving, record in design.md what actually happened, and roll Decisions 1, 3, 5, 7 and 8 into a new
  `docs/wiring.md` (design Docs rollup).
- The last family change to adopt fxwiring removes the constitution's "until then it keeps its own wiring" sentence
  (design Decision 11, item 3).
