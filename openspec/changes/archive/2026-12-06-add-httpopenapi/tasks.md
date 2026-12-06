# Tasks

Two pull requests in dependency order (design Migration Plan). httpvalidation takes a minor bump for its new export. httpopenapi and its protobuf subpackage are one new module, starting at 0.1.0 with no bump task. No mocked interface changes, so the only go generate step is protobuf test messages, generated with buf from committed testdata, as `http/httpvalidation/protobuf` and `proto/protoschema` do.

## 1. httpvalidation: export the binding lookup (first pull request)

- [x] 1.1 Branch `add-httpopenapi-binding` off `origin/main` after `git fetch` (`~/.ai/tools/branch_from_origin.py add-httpopenapi-binding`), carrying this change's artifacts over. Done when `git log origin/main..` shows only the artifacts commit.
- [x] 1.2 In `http/httpvalidation`, export the binding lookup as `Binding(f reflect.StructField) (name, in string, ok bool)`, with the location values as exported constants, and have the struct validator use it. Done when the existing httpvalidation tests pass unchanged and `go doc` shows the new exports with godoc.
- [x] 1.3 Add tests for the three scenarios in specs/httpvalidation/spec.md (query field, first tag wins, no binding tag). Done when `go test -run Binding -v ./...` shows them running and passing.
- [x] 1.4 Add `Binding` and the location constants to `http/httpvalidation/README.md`'s Exported Members. No backticks in table cells.
- [x] 1.5 Bump `http/httpvalidation/VERSION` from 0.3.0 to 0.4.0 (minor: new exports).
- [x] 1.6 Verify `http/httpvalidation`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`.
- [x] 1.7 Run `go test -short ./...` across every module in `go.work`. If it fails, fix it and repeat 1.6 and 1.7.
- [x] 1.8 Review fixes (round 1): narrow `Binding`'s godoc and README row to top-level fields that aren't untagged embedded structs; use `httpvalidation.InBody` in the protobuf validator; `require.Len` before indexing in `TestBindingAgreesWithEntries`; record the `nonamedreturns` signature and Decision 6's `param` refinement in design.md. Then repeat 1.6 and 1.7.

## 2. httpopenapi core (second pull request)

- [x] 2.1 Wait for `http/httpvalidation/v0.4.0` to be published, then branch `add-httpopenapi` off `origin/main` after `git fetch`. Done when `GOPROXY=direct go list -m -versions go.saifmahmud.name/pkg/http/httpvalidation` lists v0.4.0.
- [x] 2.2 Create `http/httpopenapi/` with:
  - a `go.mod` for `go.saifmahmud.name/pkg/http/httpopenapi`, with the go directive from `.go-version`;
  - requirements on httprouter, httpnegotiation, httpproblem, httpvalidation v0.4.0, `github.com/getkin/kin-openapi`, Echo v5 and fx, plus testify for tests;
  - a `VERSION` containing `0.1.0`;
  - `use ./http/httpopenapi` in the root `go.work`.

  Done when `go build ./...` passes and `go.mod` has no replace directive.
- [x] 2.3 `config.go` and `spec.go`: `Config` with `ServerURLs` (`mapstructure:"server_urls"`, `validate:"dive,url"`), and `Spec` with `Config`, `Path`, `Middleware`, `Title`, `Version` and `Description`, plus `DefaultPath` and `DefaultVersion` with unexported resolvers (design Decision 7). Test the scenarios of "The operator configures server URLs" through configvalidator.
- [x] 2.4 `document.go` and `server.go`:
  - `Document`, with `New(Params)` and `Params` (Spec, codecs, schema sources, optional `*slog.Logger`);
  - `ProvideServer`, wrapping `httprouter.ProvideServer` with a private `*Document` built from `docConfig`'s `Spec`, `nil` meaning a zero `Spec`, and the document appended as a handler (Decisions 1, 7 and 11).

  Tests, under `fxtest` with servers on `127.0.0.1:0`:
  - each scenario of "A documented server serves its document on its own router" and "The developer configures the document per server";
  - a handler taking `*Document` on a plain httprouter server failing startup;
  - a pin test that `ProvideServer` serves the same routes as `httprouter.ProvideServer` for the same config and handlers, apart from the document route;
  - a standalone test building a router by hand with `New`, as the README shows.
- [x] 2.5 `group.go` and `route.go`: the recording `Group` (`On`, the OpenAPI-method registration methods, `Add` panicking on other methods or a `*` path, `Use`, `Group`) and the route options (`Accepts`, `Responds`, `RespondsEmpty`, `Summary`, `Description`, `OperationID`, `Tags`), recording by the returned `RouteInfo` (Decision 2). Test the scenarios of:
  - "A handler records its routes through the server's document";
  - "Recording a route OpenAPI can't represent fails startup";
  - "Operations carry their descriptive options", including duplicate explicit ids.
- [x] 2.6 `schema.go` and `tags.go`: struct schemas through `openapi3gen` with the three hooks (Decision 4).
  - Field selection: `UseAllExportedFields`, plus an encoding/json field-name generator.
  - Type names: full proto names for described types, `<package>.<Type>` otherwise, with the clash check.
  - The customiser: per-type proto replacement and the not-plugged-in check, and per-field validate and description application in the struct call, with `dive` and `keys` handling.
  - Pointer fields by one rule in both directions; numeric exclusive bounds; body exclusion of binding fields; inlining of an accepted struct that has binding fields.
  - A nil schema treated as undescribable, and the tokeniser (Decision 5).

  Tests:
  - the scenarios of "Struct schemas carry json names and descriptions" (including the pointer scenarios, with routes registered in both orders), "Validate tags with a schema counterpart become keywords" (a table test row per table cell, plus `[]string` with `max=10` and no `dive`, whose items get no `maxLength`), "Request and response types are described by schema" (including a type used as both request and response), and "The document is built once, and a type it can't describe fails startup";
  - a grammar table test: `0x2C`, `|` alternatives, `dive`, `keys`/`endkeys`, quoted `oneof`, `datetime` layouts, parameterless time bounds, unknown rules;
  - a spike test that `openapi3gen`, configured as in Decision 4 with a stub `Describer` that describes the type, walks a generated proto message with a oneof and a recursive field without error, using a well-known type such as `structpb.Value` as a test-only import. If it fails, stop and report: the fallback in Decision 4 adds a dependency.
- [x] 2.7 `parameters.go`: path parameters from the template (`:name` to `{name}`), and struct `param`, `query` and `header` fields through `httpvalidation.Binding` whatever the method, flattening embedded untagged structs, with `form` fields left out (Decision 6). Test the scenarios of "Paths use OpenAPI templates" and "An accepted struct's binding fields become parameters", with an embedded `httppagination.OffsetQuery`-shaped struct declared in the test.
- [x] 2.8 `problem.go` and `media.go`: the hand-written `Problem` and `ValidationProblem` components and the default and 422 responses (Decision 8), and media types from the codec group with `T` normalised to its pointer form and decode-only codecs skipped for responses (Decision 9). Tests:
  - the scenarios of "Errors are documented as problem details" and "Operations accepting a type document the validation problem", including encoding a real `httpproblem.Details` with every member and an extension and validating it against `Problem`;
  - the struct-body scenario of "Body media types come from the app's codecs", with httpnegotiation's core codecs. The proto media-type scenario is tested in the subpackage (3.3).
- [x] 2.9 `handler.go`: `GET` and `HEAD` routes on the document path, the build on first request with `sync.Once`, the route-list merge keeping representable routes, bare routes, derived operation ids, and serving through `http.ServeContent` with the `ETag`. A failed build is logged once and answered with a 500 problem for the rest of the process (Decisions 3, 8 and 11). Test:
  - the scenarios of "Every route OpenAPI can represent is listed", including a `httprouter.Mount`;
  - the conditional-request scenario, and a `HEAD` request getting the headers without a body;
  - a full document checked against kin-openapi's validator.
- [x] 2.10 The proto-message reflection check that fails startup without the protobuf subpackage, for a route type and for a nested field (Decision 10). Test the "Not plugged in" scenario with a test type that has a `ProtoReflect` method, so the core's tests don't need generated messages.
- [x] 2.11 Write `http/httpopenapi/README.md` in the constitution's order: the overview; Configuration (`server_urls`); Exported Members; Usage, Standalone (`New` with a router built by hand); Usage, With fx (`ProvideServer` with a `Spec` constructor, a handler recording routes). It also says:
  - plain routes are listed bare, and match-any routes and other methods are left out;
  - query and header tags are documented whatever `c.Bind` binds, so a handler binding them itself is expected;
  - `form` fields aren't described;
  - security isn't documented yet;
  - which validate tags map.

  No backticks in table cells.
- [x] 2.12 Add the `http/httpopenapi` row to the root `README.md` Modules table, in alphabetical order.

## 3. httpopenapi/protobuf subpackage (second pull request)

- [x] 3.1 `http/httpopenapi/protobuf`: the `fx.Module("httpopenapi/protobuf")` joining `SchemaGroup` with a source on protoschema (Decision 10):
  - every enum value listed, with `RefPrefix` `#/components/schemas/`;
  - `ForDocument` returning a `Describer` with a fresh protoschema `Builder`;
  - the `AsDescriptors`/`WithDescriptors` pair for the optional `*protoregistry.Files`, under `name:"httpopenapi/protobuf:descriptors"`;
  - the `allOf` wrapping of a described `$ref`.

  Add the requirement on `proto/protoschema` v0.1.0.
- [x] 3.2 Add `testdata/` with buf config pinning protovalidate and a `//go:generate` that runs `buf generate` into a `_test.go` file and `buf build --as-file-descriptor-set` into `testdata/descriptors.binpb`. Run `go generate ./...` and check a second run is byte-identical. Done when both generated files are committed.
- [x] 3.3 Test the scenarios of "Proto messages are described when the protobuf subpackage is plugged in" (proto response, slice of messages, struct with a proto field, comments as descriptions, described reference), two documented servers keeping separate proto components, and the proto scenario of "Body media types come from the app's codecs" with httpnegotiation's protobuf codecs, given both as a pointer and as a value type. Done when `go test -race -run . -v ./...` shows them running and passing.
- [x] 3.4 Add the subpackage's exports and its plugging-in to `http/httpopenapi/README.md`, including the descriptor-set package layout, linking `proto/protoschema/README.md`'s Descriptions section rather than repeating it.
- [x] 3.5 Verify `http/httpopenapi` (core and subpackage): `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`.

## 4. Repo-wide check

- [x] 4.1 Run `go test -short ./...` across every module in `go.work`. If it fails, fix it and repeat 3.5 and 4.1.
- [x] 4.2 Review fixes (part 2, round 1): template Echo's other path forms and normalise empty or slashless paths; make `query` and `header` tags parameters beside `json`; exclude binding fields only at the accepted root and generate it through the shared generator, fixing nested and recursive types; cache `Describe` per type; an `fx.In` struct for the document's handler constructor; export `ErrInvalidName`. Each with a test, recorded in design.md. Then repeat 3.5 and 4.1.
- [x] 4.3 Review fixes (part 2, round 2): nested proto messages need JSON methods, failing startup with `ErrNestedProtoWithoutJSON` otherwise; nil slices and maps allow null, and a nullable enum lists null; paths differing only in parameter names fail assembly with `ErrConflictingPaths`; derived ids drop every brace and map `:` to `_`; `Spec.Path` trims a trailing slash; duplicate tags listed once. Each with a test, the spec, design.md and README updated. Then repeat 3.5 and 4.1.
- [x] 4.4 Review fixes (part 2, round 3): admit the zero value of a string or number field whose rules follow omitempty, omitnil or omitzero; describe a number or boolean with the json string option as a string; leave []byte length rules unmapped; `representable` as a switch. Each with a test, the spec, design.md and README updated. Then repeat 3.5 and 4.1.
- [x] 4.5 Review fixes (part 2, round 4): describe types with their own MarshalJSON or MarshalText by what encoding/json writes; generic instances as components with readable names; `ErrComponentClash` naming both routes, and the README's note on function-local type names. Each with a test, design.md and README updated. Then repeat 3.5 and 4.1.
- [x] 4.6 Review fixes (part 2, round 5): qualify component names, and generic type arguments, by package name; admit the zero value only when omitempty, omitnil or omitzero precedes every rule; noun-phrase messages for `ErrNestedProtoWithoutJSON`, `ErrNotPluggedIn` and the `ErrComponentClash` detail, with the advice in godoc and the README. Each with a test, design.md and README updated. Then repeat 3.5 and 4.1.
- [x] 4.7 Review fixes (part 2, round 6): inline types that encode themselves through an internal name, so recursive ones don't break unnamed structs; `omitnil` counts only on nilable fields; major-version elements in component names and type arguments, gopkg.in's cut at the last dot; describers asked about structs only; drop the `schema` pass-through. Each with a test, the spec, design.md and README updated. Then repeat 3.5 and 4.1.
- [x] 4.8 Fixes after round 7: replace every described type, proto or not, with its Describer's schema and take it as a whole request body; apply encoding/json's dominance rule to fields bound or encoded under one name. Each with a test, design.md and README updated. Then repeat 3.5 and 4.1.

## Workflow follow-up

- At archive, move design Decisions 1, 2, 3, 7 and 10 into a new `docs/openapi.md`, linked from httpopenapi's README, as design.md's "Docs rollup at archive" says.
