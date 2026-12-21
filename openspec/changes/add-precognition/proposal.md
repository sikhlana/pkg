# Proposal

## Why

Forms want the server's validation as the user fills them in, without a second copy of the rules in the frontend.
Laravel's Precognition does this with a request header: the route's middleware and validation run, the action doesn't,
and the client gets a 204 or the validation errors. httprouter handlers bind and validate inside their bodies, so a
middleware can't run "only the validation part" of one; it has to be told what to validate. And the 422 such a form
reads today names fields with a string (`items[1].qty`) that only some form libraries parse, and proto entries carry
protovalidate's English message, when frontends map errors into their fields by path and translate rule codes
themselves.

## What Changes

- **httpvalidation, BREAKING:** a validation entry names its field by `path`, an array of segments: a string for a field
  name or map key, a number for a list index (`["items", 0, "qty"]`), the shape of a Standard Schema issue path, so
  each form library builds its own key from it. `field` and `message` are removed: the frontend translates `rule` and
  `param`. A rule on the value as a whole leaves `path` out. Merged failures sort by path, segment by segment, with
  indices in numeric order. A path also parses from dot or bracket text (`items.0.qty`, `items[0].qty`): the parser
  for precognition's field patterns and for what the struct validator's type walk can't place.
- **httppagination, BREAKING:** its 422 for a `per_page` above the cap follows: one entry with `"path":["per_page"]`.
- **httprouter:** a new package, `httprouter/precognition`: route middleware naming the request type. A request sending
  `Precognition: true` is bound into a new value of that type and validated, through the router's own binder and
  validators, and answered without running the handler: a 204 with `Precognition-Success: true` when it's valid, the
  422 problem when it isn't. The body is decoded once either way: by the middleware for a precognitive request, by the
  handler otherwise.
  - `Precognition-Validate-Only` limits the 422 to the fields it lists, by path, in dot or bracket syntax, with `*`
    matching one segment.
  - Responses the middleware answers carry `Precognition: true`, and every response passing through it varies on
    `Precognition`, as Laravel's do, so Laravel's client library recognises them.
  - Two checks: one a rule calls on its context, to skip costly work during a precognitive validation, and one a rate
    limiter's key function calls on the request, to count precognitive requests apart.
- **httpopenapi:** the documented 422 schema follows: `path`, an array of strings and integers, with no `field` or
  `message`.
- **httproutertest:** reading validation entries returns them with their path.

## Capabilities

### New Capabilities

None: `httprouter/precognition` is a package of httprouter's module and shares its spec, as `httprouter/pagination`
does.

### Modified Capabilities

- `httpvalidation`: entries name their field by path instead of a string, carry no message, and merge in path order.
- `httppagination`: the page-size cap's 422 entry names `per_page` by path.
- `httprouter`: precognitive requests are bound, validated and answered by route middleware without running the
  handler.
- `httpopenapi`: the documented validation problem's entries carry `path`, not `field` or `message`.
- `httproutertest`: validation entries are read with their path.

## Impact

- `http/httpvalidation`: exported API changes. `FieldError` loses `Field` and `Message` and gains `Path`, a new type
  whose segments encode as JSON strings or numbers, with `ParsePath` and its sentinel beside it. Minor bump, marked
  breaking. A client reading `field` or
  `message`, and a custom validator building a `FieldError`, must change.
- `http/httppagination`: exported API unchanged; the 422 its `ErrPerPageTooLarge` renders changes shape. Minor bump for
  the breaking change on the wire.
- `http/httprouter`: exported API grows: the new `precognition` package. Its root package's API is unchanged; its
  go.mod raises httpvalidation and httppagination, so an app on it gets one entry shape, the page-size cap's
  included. The package is plain functions: route middleware generic over the request type, and the two checks. No
  Module, no Config, no runner, no fx wiring: the middleware binds and validates through the router's `c.Bind` and
  `c.ValidateCtx`, which already use the app's codecs and validators.
- `http/httpopenapi`: exported API unchanged; the document's 422 schema changes, and its go.mod raises httpvalidation.
- `testing/httproutertest`: exported API changes underneath: `ValidationErrors` returns the new `FieldError`. Its
  go.mod raises httpvalidation.
- Dependencies: none new. httprouter already requires Echo and httpvalidation.
- Rollout: two tiers, one pull request each. Tier 1 is httpvalidation and httppagination; tier 2, once tier 1 is
  released, is httprouter, httpopenapi and httproutertest.
- Docs: the READMEs of all five modules, and the rationale rolled into `docs/http.md` at archive.
