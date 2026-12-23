## Context

See proposal.md for why. httprouter sets no `echo.Validator`, so `c.Validate` returns `ErrValidatorNotRegistered`, a plain error httpproblem renders as a 500. Echo v5 calls the validator only when a handler asks: `c.Validate(i)` calls `Validate(i any) error`, and `c.ValidateCtx(i)` calls `ValidateCtx(ctx, i)` with the request's context when the validator has it, falling back to `Validate`. Binding never validates.

The source is the earlier library's `http/validation` and its router's validator. There the router owned the `Validator` interface, validation modules imported the router, validators were wired per server, and the router's adapter wrapped the first failure in a 400 `*echo.HTTPError`.

go-playground/validator v10 is already linked into every router app, through configvalidator. httpproblem renders any error implementing its interfaces, so a validation failure needs no adapter in httprouter.

## Goals / Non-Goals

**Goals:**

- `c.Validate` works on every router with no wiring, and `c.ValidateCtx` hands rules the request's context.
- One failure shape for structs and proto messages, naming each field as the client's encoding names it.
- protovalidate and cel-go built only by apps that import the protobuf subpackage.

**Non-Goals:**

- Validating on bind (handlers validate explicitly; settled in exploration).
- Localised messages, or messages for go-playground rules.
- Validating outbound bodies in httprestclient.
- A switch to name proto fields by their proto names.

## Decisions

### 1. The core owns the interface; httprouter imports it, as with httpnegotiation

httpvalidation's core package defines `Validator`, imports neither Echo nor a router, and exposes the groups. httprouter imports it, collects the groups in its Provider and sets the router's `echo.Validator`. A plain net/http handler can build the same set and call it.

`Validator` is `Validate(ctx context.Context, v any) error`: one context-aware method, since go-playground (`StructCtx`) and Echo (`ValidateCtx`) both pass a context. httprouter's adapter implements Echo's `Validate(i)` by calling it with `context.Background()` and `ValidateCtx(ctx, i)` by passing the request's context through. A rule that reads the context needs `c.ValidateCtx`; the README says so.

Alternative: the earlier library's shape, the router owning the interface and validation modules importing the router. Rejected for the reason httpnegotiation gave: a validator reaching every router without naming one only works if the router collects the group.

### 2. Built in: the struct validator; plugged in: everything else

A `Set` runs the built-in struct validator first, then the plugged-in validators in the order given, and returns the first failure. Validators pass values they don't own: go-playground passes non-structs and structs without `validate` tags (its `InvalidValidationError` is treated as a pass), and the protobuf validator passes anything that isn't a `proto.Message`. That is what makes app-wide wiring safe: the earlier library moved to per-server wiring because binders leaked content types between servers, which validators can't do. A nil validator, or a nil pointer behind one, is left out, as httpnegotiation leaves out a nil codec.

The struct validator is built with `validator.WithRequiredStructEnabled()`, as configvalidator's is, so `required` on a struct field fails at its zero value (go-playground's planned v11 default).

`NewSet(rules []Rule, validators ...Validator) (*Set, error)` builds both: the struct validator from the rules, then the set. `NewStructValidator(rules ...Rule)` builds the struct validator alone.

### 3. Rules plug in through one group, sealed

go-playground panics on a tag it doesn't know, and the built-in validator sees every struct first, so an app's custom tags have to reach the built-in itself: an app can't carry them in a validator of its own.

`Rule` is an interface with an unexported method, so only httpvalidation's constructors make one: `FieldRule(tag, validator.FuncCtx)` registers a tag (`RegisterValidationCtx`), and `StructRule(typ, validator.StructLevelFuncCtx)` registers a struct-level check for a type (`RegisterStructValidationCtx`). One group, `group:"httpvalidation:rule"` (`RuleGroup`), carries both kinds, and `ProvideRule(constructor)` tags the constructor's result into it with `fx.As(new(Rule))`. The API exposes go-playground's function types: they're the built-in's library, and wrapping them would be a pass-through.

Two field rules for one tag, or two struct rules for one type, fail the build with `ErrDuplicateRule`, carrying the tag or type: dig shuffles groups, so letting either win would depend on registration order. Struct rules compare types as go-playground registers them, a pointer as its element type, so `StructRule(T{}, f)` and `StructRule(&T{}, g)` are duplicates; the comparison is on `reflect.Type`, and the rule registers with go-playground through a zero value built from that type (`reflect.New(t).Elem().Interface()`), never the value given, so a nil `*T` works too, where go-playground's own indirection (`reflect.Indirect(v).Interface()`) would panic.

A rule go-playground would refuse fails the build with `ErrInvalidRule`, carrying the tag or type, checked before registering: an empty tag, a tag go-playground reserves (`required`, `omitempty`, `omitzero`, `omitnil`, `dive`, `keys`, `endkeys`, `structonly`, `nostructlevel`, `isdefault`, `-`, and the UTF-8 comma and pipe forms), a tag containing any character go-playground reserves in a tag (`.[],|=+()` and the other punctuation of its `restrictedTagChars`, of which `,` and `|` are the separators), and a nil function, for field and struct rules alike. go-playground panics on a reserved or separator-bearing tag rather than returning an error, which inside an fx build would crash startup instead of failing it. Any other built-in tag (`gte`, `email`) may be reused, which go-playground documents as overriding it; it exposes no list of built-in tags to check against.

A field rule doesn't run on a nil pointer field, go-playground's default (`RegisterValidationCtx` without its run-on-nil flag), and the field fails with the rule's tag, as it does with a built-in tag such as `gte`; `omitnil` or `omitempty` before the tag makes the field optional. `FieldRule` takes no flag, and a constructor for the run-on-nil case can follow if a real caller needs one.

Alternative: letting an app replace the built-in validator with its own go-playground instance. Rejected: it puts back the per-app setup the built-in exists to remove.

### 4. The failure: a 422 problem through httpproblem's interfaces, no wrapper

`*Error` holds `Fields []FieldError` and implements `StatusCode() int` (422), `Code() string` (`validation_failed`) and `Extensions()` (`{"errors": Fields}`), the shapes httpproblem reads, without importing it. It implements no `Detailer` or `Titler`: the title is the status's text, and the earlier library's fixed "Validation failed" detail repeated it. `Error()` lists the failing fields, for logs and spans.

`FieldError` carries `field`, `in`, `rule`, `param` and `message`, with `field`, `param` and `message` left out when empty.

422 over the earlier library's 400: RFC 9110 defines 422 for content the server understood but can't process, and it separates the stages: binding failures (malformed JSON, `abc` into an int) stay 400, validation failures are 422, and clients can tell them apart by status alone. The earlier library's 400 `HTTPError` wrapper is dropped: httprouter renders through httpproblem, which reads the error's own members.

A validator's own fault (a protovalidate constraint that won't compile) is returned as it is, so it renders as a 500.

### 5. Struct fields are named by the tag they bind from

The struct validator's tag name function returns the first of a field's `json`, `param`, `query`, `form` and `header` names, cut at the first comma, skipping a tag whose name is empty or `-`, and the Go name with none. `json` comes first because a field carrying two binding tags is almost always a body field that also accepts a query value.

The path is go-playground's `Namespace()`, which uses those names, without its first segment, the validated type's Go name: `CreateOrderRequest.items[1].qty` becomes `items[1].qty`. A segment for an anonymous embedded struct without a binding tag is dropped too, since encoding/json and Echo's binder both flatten it. `in` comes from the binding tag of the outermost field that isn't an untagged embedded struct, found by walking `StructNamespace()`'s Go field names on the validated type and skipping the embedded structs the name skips: `json` or none is `body`, `param` is `path`, and `query`, `form` and `header` are themselves. A field `id` tagged `param:"id"` inside an untagged embedded struct is therefore `id`, in `path`.

A struct-level rule reporting through go-playground's `ReportError` names its field itself, and that name is used as given; a report with an empty field name produces an entry without `field`.

No translation: go-playground's English translations would need a translator in the validator, a fallback for untranslated tags (which otherwise fall back to `fe.Error()`, leaking the Go type name), and would read differently from protovalidate's messages. `rule` and `param` are what a client localises from, so go-playground entries carry no message.

### 6. The protobuf subpackage names fields by their proto3 JSON names

`protobuf.Validator` wraps one `protovalidate.Validator`, built once, since building compiles the CEL environment. `protobuf.Module` (fx name `httpvalidation/protobuf`) plugs it into the validator group, as httpnegotiation's protobuf `Module` does.

A violation's field path is a list of elements carrying field numbers and subscripts. The validator walks it from the message's descriptor: each numbered element resolves by `Fields().ByNumber` to its `JSONName()`, which is never empty (an explicit `json_name`, the computed lowerCamel name, or `[full.name]` for an extension), and descends into its message type. An element without a number is a oneof, which JSON has no name for, and is named by its proto name. Subscripts follow go-playground's form, so struct and proto entries write paths alike: an index as `[1]`, and a map key unquoted, formatted as go-playground's `%v` formats it (`labels[env]`, `counts[7]`, `flags[true]`), not protovalidate's quoted `FieldPathString` form (`labels["env"]`). A violation without a path (a message-level rule, `message.oneof`) produces an entry without `field`. `in` is always `body`.

The proto3 JSON name is what protojson, the mfridman go-json plugin and protobuf-es all use, so it's what a client sees in JSON and in TypeScript. protovalidate's own path uses proto names (`tenant_id` rather than `tenantId`).

`rule` is the violation's rule id, `message` its message, which protovalidate sets on every violation (built-in checks, standard rules' CEL and custom expressions alike). `param` is `RuleValue` formatted when it's an integer, float or string, and left out otherwise (no value for custom expressions, lists such as `in`, messages). A bool is left out too, since protovalidate sets `true` for flag constraints (`required`, `enum.defined_only`, `string.email = true`), where it only switches the rule on, and a struct entry for `required` carries no param either; the exception is `bool.const` (rule descriptor `buf.validate.BoolRules.const`), whose bool is the expected value and stays.

### 7. httprouter: two groups, one set per build

`ProviderParams` gains `Validators []httpvalidation.Validator` tagged `group:"httpvalidation:validator"` and `Rules []httpvalidation.Rule` tagged `group:"httpvalidation:rule"`, the literal tags, as with codecs and extractors. Each build calls `NewSet`, so a duplicate or invalid rule fails every router build, wrapped as `building validator: ...` beside the name `ProvideServer` adds, as a duplicate codec does. The adapter sits in httprouter's `validation.go`, beside `negotiation.go` and `problem.go`.

### 8. Dropped from the port

- Per-server validator wiring (`ProvideDefaultValidator(name)`, `protobuf.ProvideValidator(name)`): app-wide is safe (Decision 2).
- The 400 `*echo.HTTPError` wrapper and its fixed detail (Decision 4).
- The earlier library's `failed on 'x' tag` messages (Decision 5).

### Dependencies

- `buf.build/go/protovalidate`, in the protobuf subpackage alone: the official implementation of buf.validate's constraints, whose standard rules are CEL; reimplementing them would mean writing a CEL evaluator. It pulls cel-go and antlr, which apps not importing the subpackage don't build.
- `github.com/go-playground/validator/v10`, already in every router app through configvalidator, the library configvalidator already standardises on.

### Review fixes (artifact review, 2026-12-04)

1. Rules go-playground would panic on (a reserved, empty or separator-bearing tag, a nil function) fail the build with `ErrInvalidRule` instead of crashing it (Decision 3; spec "Custom rules plug in once for the whole app", scenario "A reserved tag"; tasks 3.1 to 3.3, 7.2).
2. `in` skips untagged embedded structs as the field name does, so the embedded-struct scenario's `path` holds (Decision 5; spec "Nested fields are named by their full path", requirement text; task 3.1).
3. Proto map subscripts use go-playground's unquoted form, so struct and proto paths agree (Decision 6; spec "Proto fields are named by their JSON names", scenario "A map entry"; task 4.2); the ambiguity of a key holding `.` or `]` is under Risks.
4. Field rules don't run on nil, go-playground's default, recorded in Decision 3 (spec "Custom rules plug in once for the whole app", scenario "A field rule and a nil pointer"); the README says so (task 3.3).
5. Duplicate struct rules compare types with a pointer as its element type, as go-playground registers them, registering through a zero value so a nil `*T` works (Decision 3; spec "Custom rules plug in once for the whole app", requirement text and scenario "A duplicate struct-level rule through a pointer"; task 3.2).
6. Proto messages walking the struct validator first is under Risks, unchanged.

### Implementation fixes (apply, 2026-12-04)

1. A nil pointer field tagged with a custom rule fails with the tag rather than passing: go-playground doesn't call the rule, but reports the field, as for any built-in tag. The spec scenario "A field rule and a nil pointer" assumed it passed. Kept go-playground's behaviour, Saif's call; `omitnil` or `omitempty` makes a field optional (Decision 3; spec: new requirement "Nil pointer fields fail custom rules as they fail built-in ones", holding scenario "A field rule and a nil pointer", moved and corrected, and new scenario "An optional pointer field"; tasks 3.2, 3.3; `TestRuleNilPointerField`).
2. go-playground panics on any character of its `restrictedTagChars` in a tag, not only `,` and `|`, so `ErrInvalidRule` checks the whole set, or `.` and `=` would still crash an fx build (Decision 3; spec requirement text; `TestRuleInvalid`).
3. The protobuf tests compile a test `.proto` (`protobuf/testdata`) with buf and a local protoc-gen-go into `protobuf/messages_test.go`, through a `go:generate` directive in `helpers_test.go`, since protovalidate's generated test messages are internal to its module (task 4.2).

### Review fixes (code review, 2026-12-04, at e68d489)

1. A flag constraint rendered `param: "true"`, so a missing required proto field read `{"rule":"required","param":"true"}` where a struct field reads `{"rule":"required"}`. `param` now leaves bools out except `bool.const` (Decision 6; spec "Proto entries carry the constraint's message and value", requirement text and scenario "A flag constraint"; task 6.3; `TestProtobufParams` cases "required flag", "email flag", "defined_only flag").

### Review fixes (code review, 2026-12-04, at 91c1f3c)

1. A line of the Provider's godoc in `http/httprouter/provider.go` ran to 121 columns, past the repo's 120; the paragraph is rewrapped with its wording unchanged (task 7.2).
2. Every task was ticked but the change wasn't archived; it's archived on pull request 2's branch, with these notes, the follow-ups below, the `docs/http.md` link re-pointed to the archive, and the review and implementation fixes' durable rationale rolled into its httpvalidation section.

### For docs/http.md at archive

Decisions 1, 2, 3, 4, 5 and 6 are durable rationale: a new section, "httpvalidation: explicit validation, one failure shape", beside the httpnegotiation and httpproblem ones.

## Risks / Trade-offs

- [An unquoted map key containing `.` or `]` makes a path ambiguous (`labels[a.b]`)] → go-playground's form, kept for one shape across both validators; real keys rarely hold either. Noted, not acted on.
- [Every proto message passes through the struct validator before the protobuf validator, on every request] → go-playground caches each type's struct metadata, so the per-request cost is a walk of the cached fields with no tags to run; the core can't skip proto messages without importing protobuf. Noted, not acted on.

- [A custom rule reusing a built-in tag other than a reserved one changes it for every struct in the app] → go-playground's documented behaviour, and no list of built-in tags exists to check against; the README says so.
- [An unknown tag panics at validation time, not at startup] → go-playground's behaviour; Recover turns it into a 500 with the panic logged, and a handler test that validates its request catches it.
- [`c.Validate` gives rules no request context] → `c.ValidateCtx` does; the README says which to call.
- [A proto message encoded by plain encoding/json, without a JSON plugin, sees proto names, but entries carry JSON names] → protobuf's docs say not to use that tag for JSON; a proto-names switch can be added later as developer wiring.
- [Clients ported from the earlier library see 422 where they saw 400, and field names change] → `code: validation_failed` is unchanged; a minor bump and the README call it out.

## Migration Plan

Two release tiers: httpvalidation (core and protobuf subpackage, one module) merges and publishes 0.1.0 first; httprouter then requires the published version in its own pull request. Handlers that never call `c.Validate` see no change.

## Implementation notes

Pull request 1 (`http/httpvalidation` 0.1.0, #60):

1. The deviations are under "Implementation fixes (apply, 2026-12-04)": a nil pointer field fails a custom rule with its tag, as go-playground does for built-in tags, with `omitnil` or `omitempty` for an optional field; `ErrInvalidRule` checks every character of go-playground's `restrictedTagChars`, not only `,` and `|`; and the protobuf tests compile their own `.proto` with buf into `protobuf/messages_test.go`.
2. "Review fixes (code review, 2026-12-04, at e68d489)" took bools out of proto entries' `param`, except `bool.const`, so a flag constraint such as `required` reads as a struct entry does.
3. The module's go.mod raises the indirect `golang.org/x/crypto` to v0.59.0 and `golang.org/x/text` to v0.44.0, configvalidator's versions, clearing a module-level govulncheck finding (GO-2026-5932) under `GOWORK=off` that the code never reached.
4. The struct validator splits go-playground's namespace at the dots outside subscripts, so a map key holding `.` stays one segment (`labels[a.b]`); a key holding `]` is still the ambiguity noted under Risks.

Pull request 2 (httprouter 0.6.0):

5. The adapter is an unexported `validator` in `validation.go`, set through `echo.Config.Validator`, implementing `Validate` with `context.Background()` and `ValidateCtx` with the context Echo hands it.
6. httprouter's go.mod requires go-playground/validator directly, since its tests build rules from go-playground's function types.
7. "Review fixes (code review, 2026-12-04, at 91c1f3c)" rewrapped the Provider's godoc and archived the change.

## Follow-ups left open

- A switch to name proto fields by their proto names, for messages encoded by plain encoding/json without a JSON plugin, as developer wiring (Risks).
- A field rule constructor that runs on nil pointer fields, if a real caller needs one (Decision 3).
- Localised messages, chosen from Accept-Language (Non-Goals).
- Validating outbound bodies in httprestclient (Non-Goals).
- The archived rationale lives in `docs/http.md`'s httpvalidation section, which links here.
