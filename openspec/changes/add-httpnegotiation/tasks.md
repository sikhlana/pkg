# Tasks

Two tiers (design Decision 9). Groups 1 to 6 are pull request 1, `http/httpnegotiation` alone; groups 7 to 9 are pull request 2 and wait for `http/httpnegotiation/v0.1.0` to publish. httpnegotiation is new, so it starts at 0.1.0 with no bump task. No mocked interface is involved, so there's no go generate task.

## 1. Scaffold httpnegotiation

- [x] 1.1 Run `git fetch`, then branch `add-httpnegotiation` off `origin/main` (`~/.ai/tools/branch_from_origin.py add-httpnegotiation`). Done when `git log -1` shows `origin/main`'s head.
- [x] 1.2 Create `http/httpnegotiation/` with:
  - a `go.mod` for `github.com/sikhlana/pkg/http/httpnegotiation`, with the go directive from `.go-version`;
  - a `VERSION` containing `0.1.0`;
  - a `README.md` with the constitution's sections, filled in by later groups as their exports land;
  - the core package laid out per the constitution: `httpnegotiation.go` (package doc), `codec.go`, `json.go`, `text.go`, `negotiator.go`, `respond.go`, `errors.go`, `module.go`; and `protobuf/` (`protobuf.go`, `module.go`).

  Register `./http/httpnegotiation` in the root `go.work` and add its row to the root README's Modules table, alphabetically. Require `github.com/elnormous/contenttype` v1.0.4, `google.golang.org/protobuf` at its latest release, and fx and testify at the versions httprouter uses. Done when `go build ./...` passes in the module.

## 2. Codecs and errors

- [x] 2.1 `codec.go`, `json.go` and `errors.go`, per design Decisions 2, 3 and 6: the `Codec` interface (media types, the first written; decode from an `io.Reader`; encode to an `io.Writer`; `Supports`), the built-in JSON codec on `encoding/json`, and `ErrMalformedBody` (400), `ErrUnsupportedMediaType` (415), `ErrNotAcceptable` (406) and `ErrDuplicateMediaType`, the first three carrying a `StatusCode() int`. Done when the package builds.
- [x] 2.2 Tests in `json_test.go` and `errors_test.go`: a JSON round trip, a type implementing `json.Marshaler` and `json.Unmarshaler` going through its methods, and each status sentinel reporting its status through `errors.AsType` on an `interface{ StatusCode() int }` after being wrapped with a cause. Done when `go test -run 'TestJSON|TestErr' -v ./...` passes.
- [x] 2.3 Add the Codec, JSON codec and sentinel rows to the README. Done when every export from this group has a row.

## 3. Binding

- [x] 3.1 `text.go` and the binding half of `negotiator.go`, per design Decisions 3 and 4: a negotiator built from codecs, the built-in ones first, failing with `ErrDuplicateMediaType` naming the media type when two claim it and leaving out a nil codec; binding a request's body by its `Content-Type` through `mime.ParseMediaType`, reporting whether anything claimed it; the text binder filling the `body`-tagged `string`, `[]byte` or `io.ReadCloser` field of any `text/*` no codec claims exactly, and reporting the body unclaimed, unread, for a target without one; no body decoding nothing. Done when the package builds.
- [x] 3.2 Tests in `negotiator_test.go` and `text_test.go` for the spec's "Request bodies decode by their Content-Type", "A body the target can't take is unsupported", "A malformed body is a client error", "Text bodies fill the body field" (including `text/xml` into a struct without a `body` field reported unclaimed with the body unread) and "A media type is claimed once" scenarios, the protobuf one through a test codec that supports only one type. Done when `go test -run 'TestBind|TestText|TestNewNegotiator' -v ./...` passes.
- [x] 3.3 Add the negotiator's binding rows and the text binder's `body` tag contract to the README. Done when every export from this group has a row.

## 4. Responding

- [x] 4.1 The response half of `negotiator.go`, and `respond.go`, per design Decisions 5 and 7: offering the media types of the codecs supporting the value, JSON first and the rest sorted, matched to `Accept` through contenttype; `ErrNoAcceptableTypeFound` becoming `ErrNotAcceptable`; encoding into a buffer, then writing the chosen codec's first media type, the status and the body; `Exchange`, `Respond`, `NewContext` and `FromContext`, with `Respond` falling back to the built-in codecs. Done when the package builds.
- [x] 4.2 Tests in `negotiator_test.go` and `respond_test.go`, through `httptest.NewRecorder` and a test codec, for the spec's "Responses encode by the Accept header", "JSON is the default response" (with the test codec registered before and after JSON), "Only encoders able to encode the value are offered", "Nothing acceptable is a 406", "An encoding failure writes nothing" and "Responding outside a router uses the built-in codecs" scenarios. Done when `go test -run 'TestRespond|TestNegotiate' -v ./...` passes.
- [x] 4.3 Add the Exchange, Respond, NewContext, FromContext and negotiator rows to the README, and its Standalone usage: a plain net/http handler calling `Respond`. Done when every export from this group has a row and the Standalone example compiles as an `Example` test.

## 5. The codec group and protobuf

- [x] 5.1 `module.go`, per design Decision 3: `CodecGroup` (`group:"httpnegotiation:codec"`) and `ProvideCodec(constructor)`, tagging the constructor's result into the group as a `Codec`. `protobuf/protobuf.go` and `protobuf/module.go`: the protobuf codec (decoding `application/x-protobuf`, `application/protobuf` and `application/vnd.google.protobuf` with `proto.UnmarshalOptions{Merge: true}`, writing `application/x-protobuf`, supporting `proto.Message` only) and `Module` (`fx.Module("httpnegotiation/protobuf", ProvideCodec(...))`). Done when the module builds.
- [x] 5.2 Tests in `module_test.go` and `protobuf/protobuf_test.go`, using a well-known type such as `wrapperspb.StringValue` as the message, for the spec's "The protobuf codec" scenarios ("Merging into a set field" through `durationpb.Duration`: a body setting only `seconds` decoded into a message with `nanos` already set keeps `nanos`), `Supports` refusing a plain struct, a nil codec left out of the group's collection, and `Module` under `fxtest.New` delivering the codec to an `fx.In` struct taking `CodecGroup`. Done when `go test -run 'TestProvideCodec|TestProtobuf|TestModule' -v ./...` passes.
- [x] 5.3 Add the CodecGroup, ProvideCodec, protobuf codec and protobuf Module rows to the README, and its With fx usage: listing `protobuf.Module` once beside httprouter and httprestclient. Write the negotiation section of `docs/http.md` from design Decisions 1 to 3 and 5. Done when every export has a row and the README's tables pass the constitution's table rules.

## 6. Verify httpnegotiation

- [x] 6.1 In `http/httpnegotiation`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`. Done when every step passes with no new warnings.
- [x] 6.2 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 6.1 and 6.2 until it passes. Done when every module passes.
- [x] 6.3 Review fixes: drop the unreachable `reflect.Interface` case from `isNil` in `codec.go`, and rewrap `NewNegotiator`'s godoc at 120 columns. Done when 6.1 and 6.2 pass again.

## 7. httprouter

Waits for `http/httpnegotiation/v0.1.0` to publish (design Migration Plan).

- [x] 7.1 Bump `http/httprouter/VERSION` from 0.3.0 to 0.4.0 (minor: a new export and a new requirement), and require the published `http/httpnegotiation` v0.1.0. Done when `go build ./...` passes in the module.
- [x] 7.2 Per design Decisions 4 and 7: a `Codecs` field on `ProviderParams` taking `httpnegotiation.CodecGroup`; the Provider building a negotiator from them, wrapping a duplicate's failure; a Binder that asks the negotiator whether it claims the body and, if not, delegates the whole request to `(&echo.DefaultBinder{}).Bind`; if so, calls `echo.BindPathValues`, then `echo.BindQueryParams` only for GET, DELETE, HEAD and QUERY, then decodes the body through the negotiator (design Decision 4); the middleware putting the negotiator on the request's context, installed only when a codec was plugged in. Done when the package builds.
- [x] 7.3 Tests for the spec's "Request bodies bind through the app's codecs" (path values beside a claimed body; query values left unbound on a claimed POST and bound on a claimed GET), "Unclaimed text bodies bind as before" (`text/xml` into `xml`-tagged fields; `text/plain` without a `body` field as a 415), "Form bodies bind as before", "Responses negotiate through the router's codecs" (two servers under `fxtest.New` with `protobuf.Module`) and "Routers without fx take codecs" scenarios, each failure checked end to end through `ProvideServer` as a problem-details response with its status. Done when the new tests pass with `-run ... -v`.
- [x] 7.4 Add the ProviderParams.Codecs row, a Binding section and a Responding section to the httprouter README. Done when every new export has a row and the README's tables pass the constitution's table rules.

## 8. httprestclient

Waits for `http/httpnegotiation/v0.1.0` to publish.

- [x] 8.1 Bump `http/httprestclient/VERSION` from 0.1.0 to 0.2.0 (minor, pre-1.0, for the breaking `NewProvider`), and require the published `http/httpnegotiation` v0.1.0. Done when `go build ./...` passes in the module.
- [x] 8.2 Per design Decision 8: `ProviderParams` with `fx.In` and a `Codecs` field taking `httpnegotiation.CodecGroup`; `NewProvider(ProviderParams)`, failing a build with `ErrDuplicateMediaType` for a plugged-in codec claiming `application/json` or another's media type; each plugged-in codec registered as resty's encoder and decoder for its media types; a request middleware, added with `AddRequestMiddleware`, setting `Accept` and `Content-Type` as the design says unless the request or the client sets them. Update every `NewProvider()` call in the module, its tests and examples included. Done when the package builds.
- [x] 8.3 Tests against `httptest` servers on 127.0.0.1:0 for the spec's "REST clients encode and decode through the app's codecs", "Accept follows the request's result", "Content-Type follows the request's body" and "REST clients without fx take codecs" scenarios, the fx ones under `fxtest.New` with `httpclient.Module`, `Module` and `protobuf.Module`, and one round trip against a net/http server that binds and answers through an httpnegotiation Negotiator with the protobuf codec, the core httprouter builds on (a router built by httprouter would make httprestclient require the unpublished httprouter 0.4.0). Done when the new tests pass with `-run ... -v`.
- [x] 8.4 Update the httprestclient README: the NewProvider row, new ProviderParams and ProviderParams.Codecs rows, the Standalone usage passing `ProviderParams`, and a Negotiation section covering `Accept` and `Content-Type`, and the parameterised `Content-Type` caveat from the design's risks. Done when every changed export has a row and the Standalone example compiles as an `Example` test.

## 9. Verify the consumers

- [x] 9.1 In `http/httprouter`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`. Done when every step passes with no new warnings.
- [x] 9.2 The same chain in `http/httprestclient`. Done when every step passes with no new warnings.
- [x] 9.3 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 9.1 to 9.3 until it passes. Done when every module passes.
- [x] 9.4 Review fixes: httprestclient sets `Accept` only when a plugged-in codec supports the result (spec, proposal, design, godoc and README updated, `TestNegotiationAccept` asserting no header otherwise); rewrap httprouter's Provider godoc; note in httprouter's README that claimed JSON bypasses `e.JSONSerializer`. Done when 9.1 to 9.3 pass again and TestNegotiationAccept's new cases pass with -v.

## Workflow follow-up

- Pull request 1 (groups 1 to 6) merges first and publishes `http/httpnegotiation/v0.1.0`; groups 7 to 9 start after.
- Before opening pull request 2, record in design.md what actually happened, roll the design's listed rationale into `docs/http.md`, and archive this change on that branch.
