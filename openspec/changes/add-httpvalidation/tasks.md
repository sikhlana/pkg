# Tasks

Two tiers (design Migration Plan). Groups 1 to 6 are pull request 1, `http/httpvalidation` alone. Groups 7 and 8 are pull request 2 and wait for `http/httpvalidation/v0.1.0` to publish. httpvalidation is new, so it starts at 0.1.0 with no bump task. No mocked interface is involved, so there's no go generate task. The branch `add-httpvalidation` already exists, taken from `origin/main` at de1b24b.

## 1. Scaffold httpvalidation

- [x] 1.1 Create `http/httpvalidation/` with:
  - a `go.mod` for `github.com/sikhlana/pkg/http/httpvalidation`, with the go directive from `.go-version`, requiring go-playground/validator at configvalidator's version, and fx and testify at the versions httprouter uses;
  - a `VERSION` containing `0.1.0`;
  - a `README.md` with the constitution's sections, filled in by later groups as their exports land (Configuration says it has none);
  - the package laid out per the constitution: `httpvalidation.go` (package doc), `validator.go`, `set.go`, `struct.go`, `rule.go`, `error.go`, `errors.go`.

  Register `./http/httpvalidation` in the root `go.work` and add its row to the root README's Modules table, alphabetically. Done when `go build ./...` passes in the module.

## 2. The failure shape

- [x] 2.1 `error.go`, per design Decision 4: `Error` with `Fields []FieldError`, pointer receivers, `StatusCode` 422, `Code` `validation_failed`, `Extensions` returning `errors`, and an `Error()` string listing the failing fields; `FieldError` with `field`, `in`, `rule`, `param` and `message`, leaving out empty `field`, `param` and `message`. Done when the package builds.
- [x] 2.2 Tests in `error_test.go`, writing an `Error` through `httpproblem.NewWriter` (a test-only requirement on http/httpproblem v0.1.0) and `httptest.NewRecorder`, for the spec's "A failure renders as a 422 problem" scenario and the empty members left out. Done when `go test -run TestError -v ./...` passes.
- [x] 2.3 Add the Error and FieldError rows to the README. Done when every export from this group has a row.

## 3. The struct validator, the set and rules

- [x] 3.1 `validator.go`, `struct.go`, `set.go`, `rule.go` and `errors.go`, per design Decisions 1, 2, 3 and 5:
  - `Validator` (`Validate(ctx, v) error`), `ValidatorGroup` and `ProvideValidator` (with `fx.As(new(Validator))`);
  - `Rule`, sealed, with `FieldRule` (no run on nil, go-playground's default) and `StructRule`, `RuleGroup` and `ProvideRule` (with `fx.As(new(Rule))`), `ErrDuplicateRule` carrying the tag or type (struct rules compared on `reflect.Type`, a pointer as its element type), and `ErrInvalidRule` carrying the tag or type for an empty, reserved or separator-bearing tag or a nil function, checked before go-playground can panic;
  - `StructValidator` from `NewStructValidator(rules ...Rule)`, failing with `ErrInvalidRule` or `ErrDuplicateRule`, built with required structs enabled, passing non-structs and untagged structs, naming fields by binding tag and full path (map keys unquoted, as go-playground writes them), dropping the validated type's name and untagged embedded structs, taking `in` from the outermost field that isn't an untagged embedded struct, and leaving `field` out of a struct-level report without a field name;
  - `Set` from `NewSet(rules, validators...)`, running the struct validator first and then the validators in order, the first failure winning, a nil validator or nil pointer behind one left out, and a validator's own error returned as it is.

  Done when the package builds.
- [x] 3.2 Tests in `struct_test.go`, `set_test.go` and `rule_test.go` for the spec's "Structs validate against their tags", "Validators run in a fixed order", "A validator's own fault isn't the client's", "Entries name the rule, its parameter and its message", "Struct fields are named by their binding tag", "Nested fields are named by their full path" (including the embedded struct), "Rules on the whole value name no field", "Custom rules plug in once for the whole app" and "Rules see the request's context when given one" scenarios, including the map entry, the reserved tag, the duplicate struct rule through a pointer, the nil pointer field and the optional pointer field, plus `ErrInvalidRule` for an empty tag, a tag containing `,`, `|` or another reserved character, and a nil function for each kind of rule, a duplicate struct rule given as `T{}` and `&T{}`, and `ProvideValidator` and `ProvideRule` under `fxtest.New` delivering to `fx.In` structs with the literal group tags. Done when `go test -run 'TestStruct|TestSet|TestRule|TestProvide' -v ./...` passes.
- [x] 3.3 Add the rows for this group's exports to the README, with Standalone usage (a net/http handler validating a decoded body through a `Set` and writing the failure through httpproblem, as an `Example` test) and With fx usage (a custom rule provided once beside httprouter, noting httprouter collects the groups from 0.6.0, and that rules reading the context need `c.ValidateCtx`). Note that a custom rule may override a built-in tag other than a reserved one, which fails with ErrInvalidRule, that a field rule doesn't run on a nil pointer field, which fails with its tag (add omitnil or omitempty for an optional one), and that an unknown tag panics at validation time. Done when every export has a row, the Example passes, and the README's tables pass the constitution's table rules.

## 4. The protobuf subpackage

- [x] 4.1 Require `buf.build/go/protovalidate` at its latest release and `google.golang.org/protobuf` at httpnegotiation's version. Write `protobuf/` per design Decision 6: `Validator` from `NewValidator()`, passing non-messages, naming fields by the descriptor walk (JSON names, oneofs by proto name, subscripts in go-playground's form with map keys unquoted, no `field` without a path), `in` `body`, `rule`, `message`, `param` from a scalar `RuleValue`, and a constraint fault returned as it is; `Module` (fx name `httpvalidation/protobuf`) plugging it into `ValidatorGroup`; its sentinels in `protobuf/errors.go` if any. Done when `go build ./...` passes and `go list -deps .` in the module root lists no cel-go package.
- [x] 4.2 Tests in `protobuf/`, using messages from protovalidate's generated test or well-known types where they cover the case, or a test `.proto` compiled with the generated code committed, for the spec's "Proto messages validate against their constraints when plugged in", "Proto fields are named by their JSON names" (including the map entry, unquoted) and "Proto entries carry the constraint's message and value" scenarios, plus `Module` under `fxtest.New` delivering the validator to the group. Done when `go test -v ./protobuf/...` passes.
- [x] 4.3 Add the protobuf rows to the README and a With fx line listing `protobuf.Module`, noting proto fields carry proto3 JSON names. Done when every protobuf export has a row and the tables pass the table rules.

## 5. Docs

- [x] 5.1 Add the "httpvalidation: explicit validation, one failure shape" section to `docs/http.md` from design Decisions 1 to 6, and link it from the page's opening paragraph. Done when the section exists and the page's links resolve.

## 6. Verify httpvalidation

- [x] 6.1 In `http/httpvalidation`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`, with and without `GOWORK=off`. Done when every step passes with no new warnings.
- [x] 6.2 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 6.1 and 6.2 until it passes. Done when every module passes.
- [x] 6.3 Review fix (code review at e68d489, design "Review fixes (code review, 2026-12-04, at e68d489)"): in `protobuf/protobuf.go`, leave `param` out for a bool constraint value unless the rule is `bool.const`; add `required`, `string.email` and `enum.defined_only` fields to the test proto, regenerate, and add their cases to `TestProtobufParams`, failing before the fix; update the spec, design Decision 6, the README and the Validate godoc; then repeat 6.1 and 6.2. Done when the new cases pass, bool.const keeps param `true`, and 6.1 and 6.2 pass.

## 7. httprouter

Waits for `http/httpvalidation/v0.1.0` to publish (design Migration Plan).

- [ ] 7.1 Bump `http/httprouter/VERSION` from 0.5.0 to 0.6.0 (minor: new exports, a new requirement and `c.Validate` changing from a 500 to validation), and require the published `http/httpvalidation` v0.1.0. Done when `go build ./...` passes in the module.
- [ ] 7.2 `validation.go`, per design Decisions 1 and 7: `Validators` and `Rules` fields on `ProviderParams` with the literal group tags; each build calling `NewSet`, failing with `building validator: ...` wrapping `ErrDuplicateRule` or `ErrInvalidRule`; an adapter set as the router's `echo.Validator`, implementing `Validate` with `context.Background()` and `ValidateCtx` with the given context. Done when the package builds.
- [ ] 7.3 Tests in `validation_test.go`, end to end through `ProvideServer`, for the spec's "Handlers validate through the app's validators" (including a rule on two servers and a duplicate rule failing startup) and "Routers without fx take validators and rules" scenarios. Done when `go test -run 'TestValidat|TestStandalone' -v ./...` passes, and the full `go test ./...` passes.
- [ ] 7.4 Update the httprouter README: the ProviderParams.Validators and ProviderParams.Rules rows, a Validation paragraph in Usage (explicit `c.Validate`, `c.ValidateCtx` for context-aware rules, the 422 problem, httpvalidation's link), and the change from 0.6.0 that `c.Validate` validates instead of failing as a 500. Done when every new export has a row and the tables pass the table rules.

## 8. Verify httprouter

- [ ] 8.1 In `http/httprouter`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`. Done when every step passes with no new warnings.
- [ ] 8.2 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 8.1 and 8.2 until it passes. Done when every module passes.

## Workflow follow-up

- Archive the change on pull request 2's branch once every task is ticked, recording deviations and review fixes in design.md, rolling the rationale into `docs/http.md`, and re-pointing its link to `openspec/changes/archive/<date>-add-httpvalidation/design.md`, so code, synced specs and archive merge together.
