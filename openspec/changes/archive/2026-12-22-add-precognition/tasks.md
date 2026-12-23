# Tasks

Two tiers, one pull request each (design.md Decision 13). Tier 1 changes httpvalidation and httppagination; tier 2
starts only once both tier 1 releases are tagged and served by proxy.golang.org, and changes httprouter, with its new
`precognition` package, httpopenapi and httproutertest. No module is created, so there's no root README row or
`make gowork`. No mocked interface or proto changes, so there's no `make generate` task: the httpvalidation/protobuf
test messages already have the `int32`- and `bool`-keyed maps the new scenarios use.

Each implementation task follows design.md and the module's delta spec, and lands tests for each changed scenario, run
with `-run <Test> -v` so they're seen to run. "Verify" means the constitution's chain on that module:
`make -C <module> fix`, `make -C <module> lint` (the no-fix run), `make -C <module> test` (go test -race ./...) and
`make -C <module> vulncheck`, all passing.

## 1. Tier 1: http/httpvalidation

- [x] 1.1 Add `Path` and `Segment` (design.md Decision 7): constructors for a name and an index, accessors that report
  the kind, JSON encoding as a string or number, decoding that refuses a bool, a negative or a fractional number, and
  `Path.String()` in dot form, and `ParsePath` with its `ErrInvalidPath` sentinel. `FieldError` gains `Path`
  (`json:"path,omitempty"`) and loses `Field` and `Message`. Done when tests for "Paths read back as they were
  written" (the round trip and both refusals) and "Paths parse from dot or bracket text" pass
- [x] 1.2 Build the struct validator's paths from the type walk: an index for a slice or array subscript, a name for a
  map key of any key type, taking as many subscripts as the field's type has levels, and past the fields the walk
  knows, the rest of go-playground's namespace parsed with `ParsePath`. Text the walk can't split, or `ParsePath`
  refuses, becomes one name segment: a path never fails validation (design.md Decision 7).
  Done when tests for "Struct fields are named by their binding tag", "Nested fields are named by their full path"
  (dotted, int and `]`-holding map keys included), "Rules on the whole value name no field", and a struct rule
  reporting a field below its type pass
- [x] 1.3 Build the protobuf validator's paths from protovalidate's field path elements, map keys as names (integer
  keys in decimal, bool keys as `true` or `false`), and drop the constraint's message. Done when tests for "Proto fields
  are named by their JSON names" (the `by_number` key 7 and a `flags` key included) and "Proto entries carry the
  constraint's rule and value" pass, with no entry carrying a message
- [x] 1.4 Merge entries in path order, ties broken by rule, `in` and `param` (design.md Decision 9). Done when tests for
  "Failures merge in path order" pass, `["items", 2, "qty"]` sorting before `["items", 10, "qty"]`, and two
  equal-path, equal-rule entries keeping one order
- [x] 1.5 Render paths in `Error()` with `Path.String()`, and update the error, example and module tests that assert on
  field strings or messages. Done when `go test ./...` passes in the module and no test refers to `FieldError.Field`
  or `FieldError.Message`
- [x] 1.6 README: Exported Members gains `Path`, `Segment`, their constructors and methods, `ParsePath`,
  `ErrInvalidPath` and `FieldError.Path`, and loses `FieldError.Field` and `FieldError.Message`; the 422 example,
  "Field names" and "Merging" describe paths and codes only; an upgrade paragraph, "Upgrading to 0.5.0:" as
  httprouter's README has for 0.15.0, says `field` and `message` are gone, how a frontend builds its key from `path`,
  and that a custom validator builds a `Path`. Done when every exported symbol is listed and no row mentions `field`
  or `message`
- [x] 1.7 Bump `http/httpvalidation/VERSION` from 0.4.0 to 0.5.0 (minor: breaking before 1.0)
- [x] 1.8 Verify http/httpvalidation

## 2. Tier 1: http/httppagination

- [x] 2.1 Render `ErrPerPageTooLarge`'s entry with `"path":["per_page"]` in place of `field`, still by hand (design.md
  Decision 10). Done when the "Page size capped per endpoint" tests pass, asserting no `field` or `message` member
- [x] 2.2 README: the `ErrPerPageTooLarge` row names the entry's path, and an "Upgrading to 0.5.0:" paragraph says the
  entry carries `path` in place of `field`. Done when no row mentions `field`
- [x] 2.3 Bump `http/httppagination/VERSION` from 0.4.0 to 0.5.0 (minor: a breaking change on the wire)
- [x] 2.4 Verify http/httppagination

## 3. Tier 1: sweep

- [x] 3.1 Run `make sweep`. It's expected to fail only in tier 2's httprouter, httpopenapi and httproutertest, whose
  tests read the old entry shape in workspace mode; record those failures in design.md, and repeat the touched
  modules' verification and the sweep until everything else passes

## 3b. Tier 1: review fixes, round 1

- [x] 3b.1 httpvalidation: the struct walk takes a field's whole binding name off the namespace, so a name holding a
  bracket or a dot (`filter[status]`, `a.b`) is one segment, as `Binding` names it; verify with tests in
  struct_test.go and a `filter[status]` case in `TestBindingAgreesWithEntries`
- [x] 3b.2 Note in design.md and the README's "Field names" that behind an interface field a digit subscript reads as
  an index, a map key included
- [x] 3b.3 design.md's Risks and Migration Plan step 2 say an invalid OpenAPI document between the tiers, and that tier
  2 must follow tier 1 promptly
- [x] 3b.4 Link the symbols the godoc this change wrote or touched names
- [x] 3b.5 Verify http/httpvalidation and http/httppagination, then make sweep

## 4. Tier 2: take tier 1's releases

- [x] 4.1 Waits for tier 1's releases. Require `go.saifmahmud.name/pkg/http/httpvalidation v0.5.0` in httprouter,
  httpopenapi and httproutertest, and `go.saifmahmud.name/pkg/http/httppagination v0.5.0` in httprouter whatever its
  tests need (design.md Decision 13). Done when `make -C <module> fix` tidies each go.mod with no replace directive

## 5. Tier 2: http/httprouter

- [x] 5.1 Update httprouter's tests that assert on validation entries to read `path`. Done when `go test ./...`
  passes in the module's root package and `pagination`
- [x] 5.2 Add `precognition/precognition.go`, the package doc and `For[T]` (design.md Decisions 1 and 2): a precognitive
  request is bound into `new(T)`, validated with `c.ValidateCtx` and answered with the 204 or the error, never calling
  `next`; any other request goes to `next` with its body unread; a pointer `T` panics with `precognition: For: ...`,
  naming the type, when `For` is built. Done when tests for "Precognitive requests are validated without running the
  handler" (route middleware after `For` included), "Other requests reach the handler untouched" and "The request type
  isn't a pointer" pass, on a router built by httprouter's Provider with httpnegotiation's codecs and httpvalidation's
  struct validator, with a handler that records its calls
- [x] 5.3 Set `Precognition: true` on every response the middleware answers, `Precognition-Success: true` on the 204,
  and append `Precognition` to `Vary` through the response's `Before` hook, before `next` when the response doesn't
  unwrap (design.md Decision 4). Done when tests for "Precognitive answers say so, and every answer varies on it" pass,
  a handler's own `Vary: Accept` included
- [x] 5.4 Add `precognition/only.go` and `precognition/errors.go` (design.md Decision 5): read
  `Precognition-Validate-Only` telling an absent header from an empty one, parse its patterns with httpvalidation's
  `ParsePath`, `*` matching one segment, filter the returned failure by comparing segment text whatever the kinds,
  answer the 204 when nothing is left, and answer a malformed pattern with the 400 problem, code
  `invalid_validate_only`, matching `ErrInvalidValidateOnly`. Done when tests for "Validate-Only limits the answer to
  the fields it lists" (an entry without a path, an integer map key, an empty header and no header included) and "A
  malformed Validate-Only pattern is the client's error" pass, and a validator's own fault stays a 500
- [x] 5.5 Add `precognition/request.go` with `Requested` and `IsPrecognitive` and the context marker the middleware sets
  before validating (design.md Decision 6). Done when tests for "Rules can tell a precognitive validation" and
  "Middleware can tell a precognition request" pass, the rule seeing the marker only on the precognitive request
- [x] 5.6 README: an `httprouter/precognition` Exported Members table, and a Precognition usage section covering:
  - a route using `For`, last among its middleware, with a limiter listed before it;
  - the responses, Validate-Only, a rule using `IsPrecognitive`, and a rate limiter's key function using `Requested`;
  - side effects in earlier middleware, and the missing `Precognition: true` on their responses;
  - the CORS settings a cross-origin frontend needs (`ExposeHeaders` with `Precognition` and `Precognition-Success`,
    and `AllowHeaders` with `Precognition` and `Precognition-Validate-Only` when it's set);
  - a body that won't bind being a 400 for the whole form, and how a frontend sends empty typed inputs.

  Also change the Validation section's "merged in field order" to path order. Done when every exported symbol of the
  package is listed
- [x] 5.7 Bump `http/httprouter/VERSION` from 0.15.0 to 0.16.0 (minor: new exports and a raised requirement)
- [x] 5.8 Verify http/httprouter

## 6. Tier 2: http/httpopenapi

- [x] 6.1 Set the documented entries' `path` by hand to an array whose items are `type: [string, integer]` with
  `minimum: 0`, leaving no `field` or `message` property (design.md Decision 10), and say "path entries" where the
  README describes the 422. Done when tests for "Operations accepting a type document the validation problem" pass,
  an encoded failure with path `["items", 1, "qty"]` validating against the component
- [x] 6.2 Bump `http/httpopenapi/VERSION` from 0.3.0 to 0.4.0 (minor: a raised requirement and a changed document)
- [x] 6.3 Verify http/httpopenapi

## 7. Tier 2: testing/httproutertest

- [x] 7.1 Decode validation entries into the new `FieldError` and update its tests and README examples asserting on
  `Field`. Done when tests for "Problems and validation entries can be read" pass, an index read back as an index
- [x] 7.2 Bump `testing/httproutertest/VERSION` from 0.3.0 to 0.4.0 (minor: a raised requirement)
- [x] 7.3 Verify testing/httproutertest

## 8. Tier 2: sweep

- [x] 8.1 Run `make sweep` (go test -short across every module in go.work); if it fails, fix, and repeat the touched
  modules' verification and the sweep until it passes

## Workflow follow-up

- Open tier 1's pull request after its tasks pass; tier 2's waits for tier 1's releases.
- Archive the change on tier 2's branch, recording what happened in design.md and rolling its rationale into
  `docs/http.md` as "Docs rollup at archive" lists.
