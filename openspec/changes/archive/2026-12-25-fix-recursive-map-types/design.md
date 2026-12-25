# Design

## Context

Each walk guards against recursion only when it reaches a struct:

- `checkRecursion` (`llm/llmschema/llmschema.go`) keeps the types on the current path, but on a slice, array or map it recurses into the element without adding the container to the path. `Tree` leads to `Tree` with an unchanged path, so the walk never ends.
- `reaches` (`http/httpvalidation/struct.go`) steps through pointers, slices, arrays and maps in a `for` loop that runs before its `visited` check. `Tree`'s element is `Tree`, so the loop never exits. The answer is cached only once found, so every call starts the loop again.
- `http/httpopenapi` hands each route type to kin-openapi's `openapi3gen`. When that meets a type it's already inside, its `generateCycleSchemaRef` follows pointers, slices and maps to the first type that is neither and refers to that type's component. `Tree` has no such type, so it recurses until the stack overflows. That's v0.153.0, which `go.mod` pins; v0.154.0, the newest release, does the same.

`httpopenapi`'s own walk, `nested`, marks every type it visits, containers included, so it ends, but it runs after the generator. `config/configloader` walks a map's entries, not its type, and `config/configvalidator` walks values, so both end too.

## Goals / Non-Goals

**Goals:** every walk ends on a type that contains itself through its fields, elements or map values, with the errors and answers the modules already give. The last two non-goals are the exceptions.

**Non-Goals:**

- A shared type walker. The three ask different questions (is there any cycle on this path; is there a tag anywhere; is there a cycle with no struct in it), follow different fields, and share no code today.
- Describing such a type in the OpenAPI document. See Decision 3.
- A cycle whose only named type is a pointer, such as `type P *P` or `type P *[]P`, wherever it appears. `checkRecursion` strips pointers before it looks at a type, so it would still never end on one. Nobody names a pointer type to build a tree.
- A struct that embeds a pointer to itself, as a route type. kin-openapi flattens embedded structs without checking for a cycle, so `httpopenapi` still never finishes recording the route. The other two modules handle one.

## Decisions

### 1. llmschema records named containers on the path

A slice, array or map goes through the same check as a struct: when its type is already on the path the walk fails with `ErrRecursiveType`, and otherwise the type joins the path before its element or fields are walked.

Every struct is recorded, as now. A slice, array or map is recorded only when its type has a name. Go can only write a self-referring type through a named one, so, named pointers aside, every cycle meets a recorded type twice, and leaving unnamed containers out keeps the error naming what the developer wrote: recording `[]node` would make `Reflect[[]node]()` name `[]node` instead of `node`.

The path, rather than a set of every type seen, stays: a type used twice side by side isn't a cycle.

A recursive map fails with `ErrRecursiveType` rather than `ErrOpenObject`, although a map is refused either way, because the recursion check runs before the reflector, and has to.

### 2. httpvalidation marks every type it visits

The `visited` check moves to the top of `reaches`, ahead of the kind switch, and pointers, slices, arrays and maps recurse into their element instead of looping. That's `nested`'s shape in `httpopenapi`.

A type visited before answers false, as a struct does today. That's right for containers too: the walk stops at the first true, so a type seen earlier has either answered false or is still being walked by a caller that will give its answer.

### 3. httpopenapi refuses the type before the generator sees it

`run`, which every request, response and parameter type goes through, first looks for a type that contains itself through pointers, slices and maps alone, and fails with `ErrUndescribableType` naming it. The registration error already names the route.

The search has to match the generator, or it would refuse types that work today:

- It follows the fields `allJSONFields` returns, which mirrors the generator's choice of fields, hidden ones included. A field tagged `json:"-"` holding a `Tree` isn't followed by either, so it stays allowed.
- It doesn't follow arrays, because the generator doesn't: it describes one as an open schema, which ends the cycle.
- It stops at a struct on the way round, because the generator refers back to the struct's component. `type Dir map[string]Entry`, with a `Dir` field in `Entry`, is described today and stays so. An unnamed struct there has no component to refer to, and startup already fails, with `ErrUndescribableType` but an error that names no type. That stays as it is, and the README says to name the struct.

Within one run of pointers, slices and maps there's a single next type each time, so finding a cycle is noticing a named type twice. The error names that type, as in Decision 1.

A new sentinel was rejected: the outcome for the developer is that of a channel or a func, a route type the document can't hold, and the message says why.

Describing the type was rejected. It would need components for types that aren't structs, which the module doesn't have, and generating them without the library, for a shape no route has had, since the app would have died. The recursion belongs to kin-openapi, and once a release ends it, this check can go.

The generator's `ThrowErrorOnCycle` option was rejected too: it fails on every cycle, so recursive structs would stop being described.

## Risks / Trade-offs

- [A type that writes its own JSON is refused, though its schema would be an open one] → the generator walks a type before the module replaces its schema, so it overflows today as well. Refusing it at startup is the better failure.
- [The error text for an existing recursive struct changes] → only when the walk reaches the struct through its own named slice, array or map. With `type Nodes []Node`, and a `Nodes` field in `Node`, `Reflect[Nodes]()` names `Nodes` where it named `Node`, while `Reflect[Node]()` still names `Node`. Both types are on the cycle, and the sentinel is the same.
- [A deep but finite type is refused] → only a type already on the current path is, so depth doesn't matter.

## Migration Plan

One pull request, with no module needing another's new version, so there's no release order. `llm/llmclient` requires `llmschema`, and `http/httprouter`, `http/httpopenapi` and `testing/httproutertest` require `httpvalidation`; none of those requirements has to move, and an app picks the fixes up at once by requiring `llmschema` 0.1.1, `httpvalidation` 0.5.1 and `httpopenapi` 0.4.1 itself.

Follow-up outside this change: the crash hasn't been reported to kin-openapi yet. Once a release fixes it, Decision 3's check can go.

## Docs rollup at archive

Nothing to roll up. `docs/llm.md` already says recursion is refused and that a type used twice isn't a cycle.

## Outcome

Built as designed, in one pull request: `llmschema` 0.1.1, `httpvalidation` 0.5.1 and `httpopenapi` 0.4.1. The review of the implementation changed nothing.

One gap between Decision 3's check and the generator was found and accepted. Of a struct whose name ends in `Ref` and that has `Ref` and `Value` fields, kin-openapi reads only `Value`, while the check follows every field. So such a struct with another field that contains itself is now refused, though it started before, with that field missing from the document. The proposal's claim that no app that starts today is refused is wrong for that shape alone, which nobody is expected to write.

Open follow-up: report the crash to kin-openapi. Decision 3's check can go once a release fixes it.
