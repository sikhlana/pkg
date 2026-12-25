# Tasks

## 1. llmschema refuses maps and slices that contain themselves

- [ ] 1.1 Add tests beside `TestReflectRefusesRecursiveTypes` in `llm/llmschema/llmschema_test.go`: a struct with a field whose type is a named map of itself, a named slice of itself, a named array of slices of itself (`type grid [2][]grid`), and a named slice and named map that refer to each other each fail with `ErrRecursiveType` naming the type, and a struct using one named slice in two fields succeeds. Verify the first four overflow the stack on the current code, running each alone since that kills the test binary, and that the last passes.
- [ ] 1.2 Record named slices, arrays and maps on `checkRecursion`'s path per design.md Decision 1, and update its godoc, which says a struct repeats. Verify the tests from 1.1 and the module's existing tests pass, the existing ones unedited.
- [ ] 1.3 Bump `llm/llmschema/VERSION` to 0.1.1 (patch: a fix). No README edit: its `ErrRecursiveType` row already covers any type that refers to itself.
- [ ] 1.4 Run the verification chain on `llm/llmschema`: `make -C llm/llmschema fix`, `lint`, `test`, then `vulncheck`. Verify each exits 0 and that `go.mod` and `go.sum` haven't changed.

## 2. httpvalidation ends on types that contain themselves

- [ ] 2.1 Add rows to the `Supports` table in `http/httpvalidation/struct_test.go` for an untagged struct with a field whose type is a named map of itself, a named slice of itself, a named array of slices of itself, and a named slice and named map that refer to each other (all false), and for a struct with a field whose type is a named map of itself before a tagged field (true). Add a test validating that last struct through a `Set`, with a nested value in the map and the tagged field empty, that gets exactly the tagged field's entry. Verify the new cases never return on the current code, by running them alone with a short `-timeout`.
- [ ] 2.2 Check `visited` for every type at the top of `reaches`, and recurse through pointers, slices, arrays and maps, per design.md Decision 2, updating its godoc, which says `visited` holds struct types. Verify the tests from 2.1 and the module's existing tests pass, the existing ones unedited.
- [ ] 2.3 Bump `http/httpvalidation/VERSION` to 0.5.1 (patch: a fix). No README edit: what the validator supports doesn't change.
- [ ] 2.4 Run the verification chain on `http/httpvalidation`: `make -C http/httpvalidation fix`, `lint`, `test`, then `vulncheck`. Verify each exits 0 and that `go.mod` and `go.sum` haven't changed.

## 3. httpopenapi refuses types it can't describe without end

- [ ] 3.1 Add tests beside `TestSchemaUndescribableTypeFailsStartup` in `http/httpopenapi/schema_test.go`:
  - refused, each matching `httprouter.ErrRouteRegistration` and `ErrUndescribableType` and naming the route and the type: a named map of itself as a response; a slice of a named slice of itself; an accepted struct with such a field, directly and through an embedded struct; a query field of such a type; and a named slice and named map that refer to each other;
  - still described: a named map of a named struct that has a field of that map type, as a response and starting from the struct; a struct whose field of such a type is tagged `json:"-"`; and a named slice of arrays of itself.

  Verify each refused case overflows the stack on the current code, running each alone since that kills the test binary, and that the described ones pass.
- [ ] 3.2 Refuse such a type at the start of `run`, per design.md Decision 3, and add it to the godoc of `run` and `ErrUndescribableType`. Verify the tests from 3.1 and the module's existing tests pass, the existing ones unedited.
- [ ] 3.3 Add the case to the `ErrUndescribableType` row in `http/httpopenapi/README.md`, saying that a named struct in the cycle makes the type describable, so an unnamed one needs a name. Leave the overview paragraph alone, since `cmd/pkg` bakes it in. Verify `make check-readmes` and `make check-generated` pass.
- [ ] 3.4 Bump `http/httpopenapi/VERSION` to 0.4.1 (patch: a fix).
- [ ] 3.5 Run the verification chain on `http/httpopenapi`: `make -C http/httpopenapi fix`, `lint`, `test`, then `vulncheck`. Verify each exits 0 and that `go.mod` and `go.sum` haven't changed.

## 4. Every module

- [ ] 4.1 Run `make sweep` from the root. If it fails, fix and repeat 1.4, 2.4, 3.5 and 4.1 until it passes.
