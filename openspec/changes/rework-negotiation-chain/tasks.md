# Tasks

The work ships as two pull requests (design Migration Plan):

- **Pull request 1 (groups 1 to 6):** `http/httpnegotiation` and `http/httpvalidation`.
- **Pull request 2 (groups 7 to 9):** `http/httprouter` and `http/httprestclient`. It waits for both tier-1 versions to publish.

No mocked interface changes, so there's no go generate task. The generate directive in `httpvalidation/protobuf` compiles test protos, which don't change. Branch from fresh `origin/main` with `~/.ai/tools/branch_from_origin.py`.

## 1. httpnegotiation: the chain

- [x] 1.1 Bump `http/httpnegotiation/VERSION` from 0.1.0 to 0.2.0: minor, a breaking `Codec` change before 1.0. Done when the file reads `0.2.0`.
- [x] 1.2 `codec.go` and `negotiator.go`, per design Decisions 1 to 5:
  - `Codec` with `MediaTypes`, `ContentType`, `CanDecode`, `CanEncode`, `Decode` and `Encode`, replacing `Supports`;
  - the optional `Order() int` and `Ordered(n, c)`, which unwraps rather than nests;
  - nil filtering, through `Ordered` too;
  - chains per exact and `type/*` claim, merged by order without caching client input;
  - `ErrDuplicateMediaType` for equal orders on overlapping claims, naming the media type and both codecs with `%T`;
  - ties on claims that don't overlap broken by `ContentType`, or by the first claimed type for a decode-only codec;
  - `Claims` and `Bind` walking the chain, a declined chain failing with `ErrUnsupportedMediaType`;
  - candidate offers built once in chain order: each writing codec under its `ContentType` (parameters parsed) and every other exact type it claims, never a range claim or a decode-only codec, the response always carrying the codec's `ContentType`;
  - per request, candidates filtered by `CanEncode(v)` first, then deduplicated by media type keeping chain order, into a stack-sized array; the 406 `available` member built from the same filtered list;
  - `ErrNoCodec` from `Respond` with no codecs or no negotiator on the context.

  Remove the JSON special cases in `NewNegotiator`, `codec` and `negotiate`. Done when the package builds.
- [x] 1.3 `json.go` and `text.go`, per design Decisions 2 and 7:
  - `JSON` with `ContentType` `application/json; charset=utf-8`, order 100, decoding and encoding any value;
  - `Text` claiming `text/*`, decode-only (empty `ContentType`), order 100, accepting only a target with a `body`-tagged `string`, `[]byte` or `io.ReadCloser` field.

  Done when the package builds.
- [x] 1.4 Tests in `negotiator_test.go`, `json_test.go`, `text_test.go` and `respond_test.go` for the spec's scenarios:
  - "Codecs claiming a media type form a chain" (with a test codec standing in for protojson);
  - "Codecs take their place from their order" (including `Ordered` of an `Ordered`);
  - "Equal orders on an overlapping claim fail startup" (same type and wildcard);
  - "Codecs claim exact types or type ranges";
  - "Decode-only codecs are never offered";
  - "An open Accept goes to the first able codec" (with a test binary codec);
  - "Responding with no codecs is the server's fault";
  - "Request bodies decode by their Content-Type";
  - "Text bodies fill the body field";
  - "Responses encode by the Accept header" (including the charset, and "A plain struct beside protojson" with a test codec standing in for protojson at order 20);
  - an alias offer: a test codec claiming two exact types and writing the first answers an Accept naming the second, with its written type as Content-Type;
  - "Codecs plug in once for the whole app" (the nil cases).

  A test checks that a declining codec leaves the body unread. Done when `go test -run 'TestNegotiat|TestJSON|TestText|TestRespond|TestOrder' -v ./...` passes.

## 2. httpnegotiation: problems and the core Module

- [x] 2.1 `errors.go`, per design Decision 6: the exported `*Error` carrying the sentinel, the media type, the `supported` or `available` list and the cause, with:
  - `StatusCode`, `Code` (`malformed_body`, `unsupported_media_type`, `not_acceptable`), `Extensions` and `Unwrap() []error`;
  - no `Detailer`;
  - `ErrNoCodec` as a plain sentinel.

  `Bind` and `Respond` return it. Done when the package builds.
- [x] 2.2 Tests in `errors_test.go`, rendering each failure through `httpproblem.NewWriter` and `httptest.NewRecorder` (a test-only requirement on http/httpproblem), for the spec's scenarios:
  - "A body the target can't take is unsupported" (`supported` holding `application/json`);
  - "A malformed body is a client error" (no decoder message in the body; `errors.Is` reaching the decoder's error);
  - "Nothing acceptable is a 406" (`available`, and nothing written);
  - `ErrNoCodec` rendering as a generic 500.

  Done when `go test -run TestErr -v ./...` passes.
- [x] 2.3 `module.go`, per design Decision 7: `Module` (`fx.Module("httpnegotiation", ...)`) providing `JSON` and `Text` through `ProvideCodec`. Tests in `module_test.go` under `fxtest.New` for "Codecs plug in once for the whole app": the core module delivering both, and an app without it having none. Done when `go test -run TestModule -v ./...` passes.

## 3. httpnegotiation/protobuf: binary order and protojson

- [x] 3.1 `protobuf/protobuf.go`: the binary `Codec` on the new interface, at order 10, taking proto messages only and merging on decode. Done when the package builds.
- [x] 3.2 `protobuf/json.go`, per design Decision 8: `JSONCodec` claiming `application/json`, writing `application/json; charset=utf-8`, at order 20, with:
  - `CanDecode` for a proto message that isn't a `json.Unmarshaler`;
  - `CanEncode` for one that isn't a `json.Marshaler`;
  - decoding with `DiscardUnknown: true` into a fresh message, then `proto.Merge` into the target;
  - encoding with `protojson.Marshal`.

  `protobuf/module.go`: `Module` providing both codecs. Done when the package builds.
- [x] 3.3 Tests in `protobuf/`, using a generated test message without JSON methods and a test message implementing `json.Marshaler` and `json.Unmarshaler`, comparing JSON semantically, never byte for byte (protojson's whitespace is unstable). Cover the spec's scenarios:
  - "The protojson codec" (the mapping, the message with its own methods, unknown fields, merging);
  - "The protobuf codec" (including "The written type": `Accept: application/protobuf` and `Accept: application/vnd.google.protobuf` both answered as `application/x-protobuf`, as `TestProtobufRespond` asserts today);
  - "A plain struct beside protojson" end to end with the core module;
  - "An open Accept goes to the first able codec" end to end with the core module (a proto message and a plain struct to `*/*`, the client's listing order at equal q);
  - "Codecs claiming a media type form a chain" end to end with the core module.

  Done when `go test -v ./protobuf/...` passes.

## 4. httpnegotiation: docs

- [x] 4.1 Update `http/httpnegotiation/README.md`:
  - every changed and new export (Codec's methods, Ordered, Module, JSON, Text, Error and its methods, ErrNoCodec, protobuf.JSONCodec);
  - the shipped orders;
  - With fx listing `httpnegotiation.Module`, and Standalone building `NewNegotiator(httpnegotiation.JSON{}, httpnegotiation.Text{})`;
  - the open-Accept rule;
  - the proto gap (design Decision 11): a proto app lists `protobuf.Module`; without it, JSON is plain `encoding/json`'s field-by-field encoding, silently.

  Done when every export has a row and the tables pass the constitution's table rules.

## 5. httpvalidation: support and merging

- [x] 5.1 Bump `http/httpvalidation/VERSION` from 0.1.0 to 0.2.0: minor, a breaking `Validator` and `NewSet` change before 1.0. Done when the file reads `0.2.0`.
- [x] 5.2 `validator.go`, `set.go`, `struct.go` and `module.go`, per design Decision 10:
  - `Validator.Supports`;
  - `NewSet(validators ...Validator) *Set` running every validator that supports the value, a fault winning, entries merged and stably sorted by field path (fieldless first) then rule;
  - `StructValidator.Supports` scanning reachable types for `validate` tags or struct-rule types, with a visited set, cached per `reflect.Type` in a `sync.Map` on the instance;
  - `Module` (`fx.Module("httpvalidation", ...)`) providing the struct validator from `RuleGroup` through a Params-taking constructor.

  `protobuf/protobuf.go`: `Validator.Supports` as a `proto.Message` assertion. Done when the module builds.
- [x] 5.3 Tests in `set_test.go`, `struct_test.go`, `module_test.go` and `protobuf/` for the spec's scenarios:
  - "Every validator that supports a value runs" (two validators owning a proto message with a struct rule; nothing listed);
  - "Failures merge in field order" (repeated across shuffled validator orders);
  - "The struct validator owns tagged structs" (a proto message skipping it; a nested tagged struct; a recursive type);
  - "Structs validate against their tags";
  - "A validator's own fault isn't the client's" (the fault beside a failure);
  - "Proto messages validate against their constraints when plugged in".

  Also cover `Module` under `fxtest.New` delivering the struct validator with a provided rule. Done when `go test -run 'TestSet|TestStruct|TestModule|TestProvide' -v ./...` and `go test -v ./protobuf/...` pass.
- [x] 5.4 Update `http/httpvalidation/README.md`:
  - the changed exports (Validator.Supports, NewSet, StructValidator.Supports, Module, protobuf.Validator.Supports);
  - With fx listing `httpvalidation.Module` first;
  - Standalone passing the struct validator to `NewSet`;
  - the merge rule;
  - the proto gap: without `protobuf.Module`, constraints go unchecked, silently.

  Done when every export has a row and the tables pass the table rules.

## 6. Docs and verification, tier 1

- [x] 6.1 Update `docs/http.md`'s httpnegotiation and httpvalidation sections from design Decisions 1, 2, 5, 9, 10 and 11, replacing the text that says protojson isn't needed and JSON is built in. Add a pointer from `docs/middleware.md`'s "Equal orders don't fail startup" to the codec exception. Done when the sections match the design and the pages' links resolve.
- [x] 6.2 In `http/httpnegotiation` and `http/httpvalidation`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`. Done when every step passes with no new warnings in both modules.
- [x] 6.3 Run `go test -short ./...` across every module in `go.work`. httprouter and httprestclient don't compile against the tier-1 changes yet through `go.work`, so this step is where they first fail. Fix only what tier 1 owns, then repeat 6.2 and 6.3. Done when every module except httprouter and httprestclient passes, with their failures listed as the compile breaks group 7 and group 8 own.
- [x] 6.4 Review fixes at 95bf93c (design "Review fixes"): `StructValidator.Supports` counts interface-typed fields as reaching, except `protobuf_oneof` ones (`TestStructInterfaceField`, `TestStructProtoOneofSkipped`); `NewNegotiator` fails with `ErrInvalidMediaType` for a claim that doesn't parse as type/subtype (including one without a `/`, which `mime.ParseMediaType` accepts), carries parameters or has `*` as its type (`TestNegotiatorInvalidClaim`). Specs, design and both READMEs updated. Done when 6.2's chain passes in both modules and 6.3's sweep fails only in httprouter and httprestclient.

## 7. httprouter

Waits for `http/httpnegotiation/v0.2.0` and `http/httpvalidation/v0.2.0` to publish.

- [ ] 7.1 Bump `http/httprouter/VERSION` from 0.6.0 to 0.7.0: minor, `ProviderParams.Rules` removed and raised requirements. Require the published httpnegotiation v0.2.0 and httpvalidation v0.2.0. Done when `go build ./...` passes in the module.
- [ ] 7.2 The binder, responder and validation wiring, per design Decisions 4, 5 and 10:
  - claimed bodies go through the chain, with a declined chain a 415;
  - only unclaimed media types reach Echo's binder;
  - Respond's failures render through httpproblem with their codes;
  - `ProviderParams.Rules` is dropped and `Validators` passed to `NewSet`.

  Done when the package builds.
- [ ] 7.3 Update httprouter's tests, listing `httpnegotiation.Module` and `httpvalidation.Module` where they need JSON or struct validation, for the spec's scenarios:
  - "Request bodies bind through the app's codecs" (including JSON without the core module through Echo);
  - "Text bodies without a body field are unsupported" (`text/plain`, `text/xml`, `application/xml`);
  - "Responses negotiate through the router's codecs" (including no codecs as a 500);
  - "Routers without fx take codecs";
  - "Handlers validate through the app's validators" (including validation without the core module);
  - "Routers without fx take validators and rules".

  Done when the full `go test ./...` passes.
- [ ] 7.4 Update `http/httprouter/README.md`:
  - the removed ProviderParams.Rules row;
  - With fx listing `httpnegotiation.Module` and `httpvalidation.Module`;
  - the 0.7.0 change: text/xml without a body field is a 415, and JSON and validation need the core modules.

  Done when the tables pass the table rules.

## 8. httprestclient

Waits for `http/httpnegotiation/v0.2.0` to publish.

- [ ] 8.1 Bump `http/httprestclient/VERSION` from 0.2.0 to 0.3.0: minor, a raised requirement and changed Accept behaviour. Require the published httpnegotiation v0.2.0. Done when `go build ./...` passes in the module.
- [ ] 8.2 `provider.go` and `negotiation.go`, per design Decision 9:
  - one chain-walking encoder and decoder per exact claimed media type;
  - the `application/json` chain also registered under resty's `json` key, only when a codec claims `application/json`, so without the core module JSON stays resty's own;
  - Accept from the first claimed type of each codec with a `ContentType` that can decode the result, in order, deduplicated, with q falling by 0.1;
  - Content-Type from the first codec that can encode the body, leaving `string`, `[]byte` and `io.Reader` bodies alone, as resty's own body switch does.

  Done when the package builds.
- [ ] 8.3 Update httprestclient's tests for the spec's scenarios:
  - "REST clients encode and decode through the app's codecs" (including JSON into a plain proto message, and a response with `Content-Type: application/json; charset=utf-8` going through protojson);
  - "Accept follows the request's result" (including the plain struct now sending `Accept: application/json`);
  - "Content-Type follows the request's body" (including "A byte-slice body" keeping resty's detected `image/png`, and "A string body" sent as `text/plain; charset=utf-8`);
  - without the core module, a JSON response decoded by resty's own JSON, with nothing registered under the `json` key;
  - "REST clients without fx take codecs".

  Done when the full `go test ./...` passes.
- [ ] 8.4 Update `http/httprestclient/README.md`'s Negotiation section:
  - Accept and Content-Type derived from codec order;
  - JSON going through the app's codecs, `json`-keyed types included;
  - With fx listing `httpnegotiation.Module`;
  - raw `string`, `[]byte` and `io.Reader` bodies keeping resty's detected Content-Type;
  - one line that `SetJSONEscapeHTML(false)` makes resty encode JSON request bodies itself, bypassing protojson.

  Done when the tables pass the table rules.

## 9. Verification, tier 2

- [ ] 9.1 In `http/httprouter` and `http/httprestclient`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`. Done when every step passes with no new warnings in both modules.
- [ ] 9.2 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 9.1 and 9.2 until it passes. Done when every module passes.

## Workflow follow-up

- Archive the change on pull request 2's branch once every task is ticked. Record deviations and review fixes in design.md, and roll the rationale named in design's "Rollup into docs at archive" into `docs/http.md`, so code, synced specs and archive merge together.
