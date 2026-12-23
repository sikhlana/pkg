## Why

A handler calling `c.Validate(&req)` on an httprouter router gets Echo's `ErrValidatorNotRegistered`, which renders as a bare 500: request validation has no home. The earlier library's `http/validation` solved it, but it sat on top of the router, was wired per server, wrapped failures in an `HTTPError`, and reported fields by leaf name, by Go name for path and query values, and by proto name where clients see the proto3 JSON name. This change ports it as `http/httpvalidation`, shaped like httpnegotiation, and makes every router validate through it.

## What Changes

- New module `http/httpvalidation` (`github.com/sikhlana/pkg/http/httpvalidation`), starting at 0.1.0:
  - A `Validator` interface for context-aware validators that pass values they don't own, and a set that runs a built-in struct validator first, then the plugged-in validators, the first failure winning.
  - The built-in struct validator, on go-playground/validator with required structs enabled, checking a struct's `validate` tags and passing a struct without them.
  - Custom rules: field rules (a tag and a go-playground function) and struct-level rules (a type and a go-playground function), plugged in once for the whole app through a rule group, a duplicate tag or type, or a rule go-playground would refuse (an empty, reserved or separator-bearing tag, or a nil function), failing the build.
  - A validation failure: a 422 problem through httpproblem's interfaces, with code `validation_failed` and an `errors` member listing one entry per failure, with `field` (the full path, named as the client's encoding names it), `in` (body, path, query, form or header), `rule`, `param` and `message` when the validator supplies them. An entry for a rule on the whole struct or message has no `field`. A validator's own fault isn't a validation failure and renders as a 500.
  - A `protobuf` subpackage: a protovalidate validator for proto messages, naming fields by their proto3 JSON names, filling `param` from a standard rule's scalar value and passing protovalidate's message on, with a `Module` that plugs it into the validator group.
  - The validator group and its `ProvideValidator` helper, and the rule group and its `ProvideRule` helper.
- `http/httprouter`: every router sets an Echo validator over httpvalidation's set, built from the app's rules and validators, so `c.Validate` and `c.ValidateCtx` work with no wiring, and `c.ValidateCtx` hands the request's context to context-aware rules. `ProviderParams` takes the two groups. Binding is unchanged: handlers validate explicitly.
- Left out of the port: per-server validator wiring (validators pass what they don't own, so app-wide is safe), the `HTTPError` wrapper (httpproblem renders the failure's own members), go-playground's message translations (`rule` and `param` are the keys clients localise from), and validating outbound bodies in httprestclient.

## Capabilities

### New Capabilities

- `httpvalidation`: request values validated by a built-in struct validator and plugged-in validators; custom field and struct-level rules plugged in once for the whole app; failures rendered as a 422 problem whose entries name each field as the client's encoding names it, where it came from, the rule and its parameter; proto messages validated through protovalidate when plugged in.

### Modified Capabilities

- `httprouter`: routers validate through httpvalidation, so `c.Validate` and `c.ValidateCtx` work on every router with the app's rules and validators, and the Provider takes them.

## Impact

- **`http/httpvalidation` (new module):** all of its exported API is new. Exposure shape: a `Validator` interface, a plain constructor for the set and the struct validator, error types, and two fx groups (`httpvalidation:validator`, `httpvalidation:rule`) with their `ProvideValidator` and `ProvideRule` helpers, as httpnegotiation's codecs are exposed. The core has no `Module`, no `Config` and no runner; the `protobuf` subpackage has a `Module` that plugs its validator in, as httpnegotiation's does.
- **`http/httprouter`:** exported API grows: `ProviderParams` gains `Validators` and `Rules` fields. Internals: the router sets an Echo validator. `c.Validate` stops returning `ErrValidatorNotRegistered`. Requires `http/httpvalidation`.
- **New dependencies:** `buf.build/go/protovalidate`, in the `protobuf` subpackage alone, which pulls cel-go only into apps that import it. go-playground/validator is already in every router app's build through configvalidator.
- **Docs and repo files:** `docs/http.md` (request validation), `README.md` (a Modules row), `go.work` (`use ./http/httpvalidation`).
- **Release:** two tiers. httpvalidation publishes first; httprouter then requires its published version.
- **Supersedes:** add-httpproblem's archived follow-up that httpvalidation would travel inside an `*echo.HTTPError`.
