# Proposal

## Why

Three modules follow a Go type down to what it holds, and none of them stops when the type contains itself through a named map or slice, such as `type Tree map[string]Tree`:

- `llmschema.Reflect` recurses until the stack overflows. Go can't recover from that, so the whole process dies instead of returning `ErrRecursiveType`.
- `httpvalidation`'s struct validator loops for good, unless it meets a `validate` tag first. Every struct it's given that holds such a type hangs its caller and keeps a CPU core busy, so a handler validating one hangs on every request.
- `httpopenapi` overflows the stack while recording a route that accepts or returns one, inside the library that generates its schemas, so an app serving its API document dies at startup with nothing naming the route.

All three already handle a struct with a field that leads back to it. A map or slice that contains itself was missed.

## What Changes

- `Reflect` refuses a type that contains itself through a named map, slice or array with `ErrRecursiveType`, naming that type, as it does for a struct.
- The struct validator's check for `validate` tags ends for every struct, whatever types its fields have, and still finds a tag elsewhere in the struct.
- `httpopenapi` fails startup with `ErrUndescribableType`, naming the route and the type, when a route type reaches one that contains itself through pointers, slices and maps alone. A cycle that passes through a named struct is still described.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `llmschema`: the recursive-type requirement gains a scenario for a map that contains itself.
- `httpvalidation`: adds a requirement that a struct reaching a type that contains itself validates like any other.
- `httpopenapi`: the requirement that a type it can't describe fails startup gains scenarios for a type that contains itself.

## Impact

- `llm/llmschema`: internals only. Patch bump, 0.1.0 to 0.1.1.
- `http/httpvalidation`: internals only. Patch bump, 0.5.0 to 0.5.1.
- `http/httpopenapi`: internals, godoc and README. Patch bump, 0.4.0 to 0.4.1. No app that starts today is refused, since such a route type already killed it.
- No exported API, config or settings change in any of them, and no new dependency.
- No other module changes. `config/configloader` and `config/configvalidator` already end on such a type.
- One pull request.
