# Design

## Context

See proposal.md for why. What shapes the approach:

- **Laravel's Precognition**, read from the framework's 12.x source and the `laravel/precognition` client:
  - `HandlePrecognitiveRequests` is route middleware. On a request with `Precognition: true` it marks the request and
    swaps the controller dispatcher for one that resolves the action's parameters, which validates any FormRequest,
    then aborts with a 204 and `Precognition-Success: true`. Every middleware runs; the action never does.
  - `Precognition-Validate-Only`, a comma-separated list of field patterns with `*` matching one dot segment, cuts the
    rules down before validating. A failure is the ordinary 422.
  - The middleware sets `Precognition: true` on every response to a precognitive request and appends `Precognition` to
    `Vary` on every response. The client throws when a precognitive response lacks `Precognition: true`, treats a 204
    with `Precognition-Success: true` as success, and hands a 422 to the form.
- **Our handlers validate inside their bodies.** A handler calls `c.Bind` then `c.ValidateCtx`, and Laravel's trick,
  validating while the action's parameters are resolved, has no counterpart: nothing outside the body knows the
  request type.
- **httprouter already owns binding and validation.** Every router's binder decodes through the app's codecs, and its
  `echo.Validator` runs the app's httpvalidation validators, so code holding the Echo context validates exactly as a
  handler does, with no wiring of its own.
- **Errors leave through the router's error handler.** A middleware returns an error and the handler renders it as a
  problem, keeping headers set on the response before it, as httpratelimit's refusals rely on.
- **httpvalidation's entries today:** `field` is a string with bracket subscripts (`items[1].qty`, `labels[env]`), built
  from go-playground's namespace or protovalidate's field path; `message` is set only by the protobuf validator, to
  protovalidate's English text. httppagination renders its `per_page` entry by hand in the same shape, without
  importing httpvalidation. httpopenapi reflects `FieldError` into the documented 422 schema; httproutertest decodes
  responses into it.
- **What form libraries expect as a field key** (from their docs and source):

  | Library | Key |
  |---------|-----|
  | Nuxt UI (Standard Schema issues) | items.0.qty, the issue path joined with dots |
  | React Hook Form | items.0.qty; brackets unsupported |
  | TanStack Form | items[0].qty |
  | VeeValidate | items[0].qty, errors keyed by the declared name |
  | Radix Form | whatever name the app gives the field |

  No single string serves them all; the path as an array does, one line of mapping each.

## Goals / Non-Goals

**Goals:**

- A precognitive request is decoded once, by the middleware, and the handler never runs for it.
- Validation failures are one shape everywhere, precognitive or not: httpvalidation's 422 problem. A body that won't
  bind keeps the binder's 400 or 415 (Non-Goals).
- A frontend maps an entry into its form from `path` and translates it from `rule` and `param`, with no server text.
- Laravel's client library accepts our precognitive responses: the headers and statuses match.

**Non-Goals:**

- Laravel's error body (`{"errors": {"items.0.qty": ["..."]}}`): its form helpers won't read ours. The low-level
  client works; a form maps our entries itself.
- `Precognition: true` on responses from middleware before the route's (auth's 401, CSRF's 403, a limiter's 429).
- Documenting precognition in httpopenapi (the 204 and the headers on routes using it): a follow-up if wanted.
- A typed handler that binds and validates before calling the handler with the value: a bigger idea of its own.
- One vocabulary for rules: struct entries keep go-playground's tags (`gte`), proto entries protovalidate's rule ids
  (`int32.gte`).
- Files: a multipart body binds as Echo binds it, and a file the handler checks through `c.FormFile` isn't checked on
  a precognitive request. Laravel's client leaves files out of precognitive requests by default.
- Span attributes or metric labels marking precognitive requests.
- Type errors as field entries. A body that won't decode into the request type, such as a Vue number input sending
  `""` for an `int` field, is the binder's 400 `malformed_body` for the whole form, naming no field, so nothing
  validates until every typed input decodes; Laravel validates raw strings, so there it's one field's rule failure.
  The README says how to avoid it: send `null` or leave out an empty typed input, or bind such inputs into string
  fields. Reporting a field that won't decode as a 422 entry would change httpnegotiation's binding for every
  request: a change of its own if wanted.
- A per-field check for costly rules. Every rule runs on every precognitive request, whichever field the user is
  editing, and `IsPrecognitive` lets a rule skip itself only entirely; Laravel filters rules first, so its costly rule
  runs only while its field is listed. A check telling a rule whether its field is listed would need the rule to know
  its own path, which a go-playground rule doesn't easily, and an indexed lookup per edit is cheap for most rules. A
  follow-up if a rule needs it.

## Decisions

### 1. Route middleware that names the request type

`g.POST("/orders", h.create, precognition.For[CreateOrder]())`. For a request sending `Precognition: true`, the
middleware binds `new(T)` with `c.Bind`, validates it with `c.ValidateCtx`, and answers: a 204 when validation passes,
the error otherwise. It never calls `next`. Any other request goes straight to `next`, its body unread.

So each request is decoded once: a precognitive one by the middleware, which then stops; a normal one by the handler,
since the middleware never touches its body. A real double decode can't happen anyway: `r.Body` is a stream, and the
handler would find it empty.

Alternatives considered:

- **The validator aborts after a clean validation**, as Laravel's `afterValidationHook` does for Validate-Only: the
  middleware marks the request, the router's validator returns a "passed" error from `c.ValidateCtx`, and the
  middleware maps it to the 204. The type is named once, but the handler runs up to its `ValidateCtx`, and a handler
  that never validates runs whole: a real write on every field the user edits. Unsafe by default, and it needs
  httprouter's validator to know about precognition.
- **A typed handler** (`Handle(func(c, req *CreateOrder) error)`) that binds and validates, then calls the function or
  answers the 204. The type is named once and the handler never runs, but every handler changes shape. Kept out
  (Non-Goals).

The price of the choice is the type named twice, on the route and in the handler's `var req CreateOrder`. A route test
catches drift; httpopenapi's `Accepts[T]` could later drive the middleware so the type is named once.

`T` is the type the handler binds into, without its pointer. A pointer `T` would bind into `**X`, so `For` panics,
naming the type (`precognition: For: ...`, as the constitution starts panic messages), when it's built. It's built
while a handler registers its routes, so the Provider turns the panic into `ErrRouteRegistration` and the build fails
at startup, naming the server. A proto message is given as its message type
(`For[acmev1.CreateOrderRequest]()`), bound into `new(T)`, never copied.

### 2. Laravel's protocol, our body

| Request | Response |
|---------|----------|
| No Precognition, or not exactly true | The handler's, with Vary: Precognition |
| Precognition: true, valid | 204, no body, Precognition: true, Precognition-Success: true, Vary: Precognition |
| Precognition: true, invalid | httpvalidation's 422 problem, Precognition: true, Vary: Precognition |
| Precognition: true, unbindable | The binder's 400 or 415 problem, Precognition: true, Vary: Precognition |
| Precognition: true, malformed Validate-Only | 400 problem, code invalid_validate_only, Precognition: true, Vary: Precognition |
| Precognition: true, a validator's own fault | 500 problem, Precognition: true, Vary: Precognition |

`Precognition` is compared exactly to `true`, as Laravel does. Headers for an error are set on the response before the
middleware returns it, and the router's error handler keeps them. A router without a validator returns Echo's
`ErrValidatorNotRegistered`, a 500, as `c.ValidateCtx` does in a handler.

A frontend on another origin reads these headers only through CORS: the router's `CORS.ExposeHeaders` must list
`Precognition` and `Precognition-Success`, or Laravel's client can't see `Precognition: true` and throws "Did not
receive a Precognition response", an error that doesn't point at CORS. A router that sets `CORS.AllowHeaders`
explicitly must list `Precognition` and `Precognition-Validate-Only` there too; an empty list echoes what the
preflight asks for. The middleware changes no CORS setting; the README says so.

### 3. Where it runs in the chain

Route middleware runs after the router's own middleware and the group's, so authentication, CSRF and rate limits apply
to precognitive requests, as Laravel runs every middleware: an unauthenticated client can't probe the rules. The cost
is the gap in Non-Goals: responses those earlier middleware answer don't carry `Precognition: true`, so Laravel's client
throws on them where it would call `onUnauthorized`. Closing it would take a second, outer middleware that knows which
routes are precognitive; nothing needs it yet.

Among a route's own middleware, `For` goes last: it never calls `next`, so route middleware listed after it, whether
in Echo's registration arguments or through httpopenapi's `Middleware` option, never runs on a precognitive request. A
limiter or an authorisation check listed after `For` would silently stop applying to precognitive requests. The README
shows the order, and a scenario pins it.

A precognitive request counts against the route's rate limiter like any other, when the limiter comes before `For`. A
limiter's key function can call the request check (Decision 6) to bucket precognitive requests apart.

### 4. Vary is appended when the response is written

A handler that sets `Vary` with `Header().Set` would wipe a value the middleware added before calling `next`. So the
middleware registers an `echo.Response` `Before` hook that appends `Precognition` to whatever `Vary` holds when the
status is written, as Laravel appends after the action. When the response doesn't unwrap to an `*echo.Response`, it
adds the value before calling `next` instead. On the precognitive path it sets the headers itself.

### 5. Validate-Only: patterns matched against paths, after validating

An absent header filters nothing. A present one, read by map lookup or `Header.Values`, since `Header.Get` can't tell
absent from empty, is split at commas, each entry trimmed; empty entries are ignored. Each pattern parses through
httpvalidation's `ParsePath` (Decision 7): dot syntax (`items.0.qty`), bracket syntax (`items[0].qty`) or a mix, a
bracket keeping the dots inside it, so `labels[app.kubernetes.io/name]` is two segments. A segment that is exactly `*`
matches any one segment. A pattern matches an entry when the entry's path has the same length and every segment
matches, comparing segment text, an index's decimal or a name, whatever the kinds: `slots.3` parses to the index 3,
and still matches an int-keyed map's entry `["slots", "3"]`. An entry without a path matches nothing. A present
header with no pattern in it filters everything out, so a failure is answered with the 204, as Laravel answers it;
that can hide a client bug as a malformed pattern would, but it keeps parity with Laravel's client, which never sends
one.

A pattern that doesn't parse (an empty segment, an unclosed or stray bracket) is a 400 problem, code
`invalid_validate_only`, whose detail names the pattern, matching an exported `ErrInvalidValidateOnly`, and nothing is
validated. Laravel's regex never fails and a malformed pattern matches nothing there, which would answer a client bug
with a 204; a 400 makes it visible.

Filtering happens after validation, on the returned `*httpvalidation.Error`: the entries left form a new `Error`, and
none left is the 204. A validator's own fault isn't filtered and stays a 500. Laravel filters rules before validating,
so unrelated rules don't run. Neither validator can do that by path: go-playground's partial validation names Go
fields, not the client's names, and protovalidate's `WithFilter` decides per field descriptor, so it can't tell list
element 0 from element 3. Filtering entries treats both validators alike. Every rule therefore runs on every
precognitive request, which is why rules get the context check (Decision 6).

### 6. Two checks

- **`IsPrecognitive(ctx) bool`** reports whether the context belongs to a precognitive validation. The middleware puts a
  marker on the request's context before `c.ValidateCtx`, which hands that context to rules, so a rule with a costly
  lookup can skip it while the user is typing, as Laravel's `isPrecognitive()` lets a FormRequest vary its rules. The
  handler never sees the marker: it doesn't run for a precognitive request.
- **`Requested(r *http.Request) bool`** reports whether a request asks for precognition, its header being exactly
  `true`. Middleware before the route's runs before any marker exists, so it reads the header.

Both are plain functions; the package has no Module, Config or wiring.

### 7. httpvalidation's Path

`FieldError` loses `Field` and `Message` and gains `Path`:

- `Path` is a slice of `Segment`s. A segment is a name (a field's binding name, a proto JSON name, a oneof's name or
  a map key) or an index. Constructors build each kind and accessors read it, so no segment holds both. A segment
  encodes as a JSON string or number, and decodes from either, refusing anything else (a bool, a negative or
  fractional number); `Path` encodes as an array and is left out when empty, as `field` was.
- `Path.String()` renders the path with dots (`items.1.qty`), for `Error()`'s log text and test messages. It's for
  people, not a wire format.
- **`ParsePath(s string) (Path, error)`** reads path text a person or a client writes, in dot syntax, bracket syntax
  or a mix: dots split names outside brackets, and a bracket holds one segment whose dots stay in it. A segment that
  is a canonical decimal fitting an `int` (no sign, no leading zero but `0` itself) is an index; anything else,
  `007` included, is a name. An empty segment, or an unclosed or stray bracket, fails with an exported
  `ErrInvalidPath` carrying the text. Precognition's Validate-Only patterns use it, and so can a custom validator
  building a `Path` or a test. No library parses this syntax in Go (JavaScript has lodash's `toPath`); it's a short
  walk over the string.
- **The struct validator** walks the field types as it does today, so it knows at each subscript whether it indexes a
  slice or array (an index) or a map (a name, the key's text, whatever the key type). go-playground's namespace isn't
  text `ParsePath` can take: it writes map keys unescaped (`fmt.Sprintf("%v", key)` between brackets), so a client's
  key `a]b` arrives as `labels[a]b]`. The walk therefore keeps its own type-guided split, taking as many subscripts as
  the field's type has levels, which recovers `a]b` for a one-level map. Past the fields the walk knows, as a struct
  rule may report, the rest parses with `ParsePath`.
- **A path never fails validation.** Where the walk can't split a subscript cleanly into the levels the type has, or
  `ParsePath` refuses the rest past the walk, the remaining text becomes one name segment, so the entry is still a
  422 with a path that begins correctly, never a validator's own fault and never a 500.
- **The protobuf validator** builds the path from protovalidate's field path elements: a field by its JSON name, a
  oneof by its name, a list index as an index, and a map key as a name: string keys as they are, integer keys in
  decimal, bool keys as `true` or `false`.
- `Binding` is unchanged: it names one field, the whole path of a top-level field's entry.

Alternatives considered: `field` in dot notation beside `path` (two copies of one fact, the string one lossy for a key
holding a dot), and `field` in dot notation alone (TanStack and VeeValidate would convert, and a dotted key would split
wrongly). A plain `[]any` for `Path` would decode indices as `float64`, which tests would have to compare by hand.

### 8. Codes only

No entry carries a message. The struct validator never had one; the protobuf validator drops protovalidate's. A client
translates `rule` and `param`, in the user's language, with the parameter where its text needs one. `Error()` never
printed messages, so logs lose nothing. A custom validator that wants to explain itself does it through its rule name.

### 9. Merge order by path

Merged entries sort by path segment by segment: no path first, a path before the longer paths it begins, an index
before a name at the same position, indices numerically, names by their bytes, then by rule, `in` and `param`. Today's
sort breaks ties after rule the same way, so two equal-path, equal-rule entries from different validators keep one
order. Today's string sort put `items[10]` before `items[2]`; segment order fixes that and stays the same on every
start of the app.

### 10. The modules that follow the shape

- **httppagination** renders `ErrPerPageTooLarge`'s entry with `"path":["per_page"]` in place of `field`, still by
  hand: importing httpvalidation for one entry isn't worth a dependency.
- **httpopenapi** keeps reflecting `FieldError` for the entry schema, then sets `path` by hand: openapi3gen would
  describe `Segment` as an object, so `path` becomes an array whose items have `type: [string, integer]` with
  `minimum: 0`, which OpenAPI 3.1's JSON Schema allows.
- **httproutertest** decodes entries into the new `FieldError`, so `ValidationErrors` returns paths with their
  segments' kinds.

### 11. Package layout

`http/httprouter/precognition`, package `precognition`, a package of httprouter's module like `httprouter/pagination`,
sharing httprouter's spec, VERSION and commit scope:

- `precognition.go`: the package doc and `For`;
- `only.go`: reading Validate-Only, its patterns parsed by httpvalidation's `ParsePath`, and filtering a failure by
  it;
- `request.go`: `Requested`, `IsPrecognitive` and the context marker;
- `errors.go`: `ErrInvalidValidateOnly` and the error rendering the 400.

It imports Echo and httpvalidation, both already httprouter's requirements, so no dependency is added.

### 12. Tests

- httpvalidation: every changed scenario, the JSON round trip and refusal of other kinds, `ParsePath` in both
  syntaxes, its canonical indices and its refusals, integer, dotted and bracket-holding map keys for both validators,
  the merge order with indices 2 and 10 and its tie-breaks, and the struct-rule report past the type walk.
- httprouter/precognition: tests drive a real router built by httprouter's Provider with httpnegotiation's codecs and
  httpvalidation's struct validator, through `httptest`, and cover each delta scenario: the valid and invalid answers,
  the handler not running (a handler that records its calls), a normal request's body reaching the handler whole,
  group middleware refusing first, route middleware listed after `For` not running, the headers on every path, `Vary`
  beside a handler's own, Validate-Only's matching in both syntaxes with wildcards, dotted keys and an integer map key,
  the malformed pattern's 400, the context check inside a rule, the request check, and the pointer type failing the
  build.
- httppagination, httpopenapi and httproutertest: their changed scenarios, httpopenapi's including an encoded failure
  validated against the documented component.

### 13. Tiers and versions

Tier 1, one pull request: httpvalidation 0.4.0 to 0.5.0 and httppagination 0.4.0 to 0.5.0, both breaking, minor bumps.
Tier 2, one pull request once tier 1 is released: httprouter 0.15.0 to 0.16.0, httpopenapi 0.3.0 to 0.4.0 and
httproutertest 0.3.0 to 0.4.0, each requiring httpvalidation 0.5.0. httprouter also requires httppagination 0.5.0,
whatever its tests need: an app on httprouter 0.16.0 gets httpvalidation 0.5.0's entries, and without the raise its
page-size cap's entry would still carry `field`, two shapes in one app.

## Risks / Trade-offs

- [The route and the handler name the request type separately and drift apart] → a route test sending a precognitive
  request; httpopenapi's `Accepts[T]` could drive the middleware later.
- [Middleware before the route's has side effects on precognitive requests: a counter, an audit log, a limiter's
  token] → the request check lets such middleware skip or bucket them; the README says so, as Laravel's docs do.
- [Every rule runs on every precognitive request, costly ones included] → the context check lets a rule skip its
  costly part.
- [Precognitive 422s mix with real ones in route metrics and spans] → successes show as 204s, apart from real
  responses; marking them is a Non-Goal until someone needs it.
- [Frontends reading `field` or `message` break] → the upgrade notes in httpvalidation's and httppagination's READMEs;
  the only consumers are this repo's own apps.
- [An app upgrading httpvalidation before tier 2 gets a wrong OpenAPI schema for `path`] → ship tier 2 right after
  tier 1; httpopenapi's tier 2 release fixes it.
- [Laravel's client throws on a 401, 403 or 429 from earlier middleware] → Non-Goal; our own frontends handle the
  status.
- [Route middleware listed after `For` silently stops applying to precognitive requests] → `For` goes last (Decision
  3); the README shows the order and a scenario pins it.
- [A cross-origin frontend can't read the headers without CORS exposing them] → the README names the CORS settings
  (Decision 2).
- [A form with an empty typed input gets a 400 for every field] → Non-Goal; the README says how to send such inputs.

## Migration Plan

1. Tier 1 pull request: httpvalidation and httppagination, with upgrade notes. Merge, and wait for both releases to be
   tagged and served by proxy.golang.org.
2. Tier 2 pull request: httprouter with the precognition package, httpopenapi and httproutertest, requiring the tier 1
   releases. The change is archived on this branch.
3. Apps: frontends read `path` instead of `field` and translate `rule` and `param`; tests asserting on `Field` switch to
   `Path`. Rollback is pinning the previous minor versions.

## Open Questions

- The exported names, `For`, `IsPrecognitive`, `Requested`, `ParsePath` and the segment constructors, can be settled
  in implementation without changing the specs.

## Docs rollup at archive

Into `docs/http.md`:

- under httpvalidation: why entries carry a path array and codes only (the library table, Decisions 7 and 8), and the
  merge order by path, replacing today's "sorted by field path" text;
- a new section on precognition: why the middleware names the type, the alternatives rejected, Laravel's protocol with
  our body, and filtering after validation (Decisions 1, 2, 3 and 5).
