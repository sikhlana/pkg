# http/httpvalidation

Request validation for an fx app's [http/httprouter](../httprouter/README.md) routers and plain net/http handlers: structs checked against their validate tags and the app's custom rules, proto messages against their protovalidate constraints when plugged in, and failures rendered through [http/httpproblem](../httpproblem/README.md) as a 422 problem naming each failing field by its path, as the client sent it, and the rule it fails, for the client to translate.

## Configuration

httpvalidation has no Config. Which rules and validators an app runs is developer wiring: list Module for the struct validator, plug a rule in with ProvideRule, and a validator with its Module, such as protobuf.Module, or ProvideValidator.

Upgrading to 0.5.0: a validation entry names its field by `path`, an array of segments, a string for a field's name or a map key and a number for a list index (`["items", 1, "qty"]`), in place of `field` (`items[1].qty`). `field` and `message` are gone, the protobuf validator's protovalidate text included. A frontend builds its form key from `path`, joining the segments as its form library keys fields (`items.1.qty` with dots, `items[1].qty` with brackets around indices), and translates `rule` and `param` itself. Merged entries sort by path, indices in numeric order, so `items.2` now comes before `items.10`. A custom validator builds a `Path` for each entry, from `NameSegment` and `IndexSegment` or with `ParsePath`, and drops `Message`; a test asserting on `FieldError.Field` asserts on `FieldError.Path`.

## Exported Members

| Name | Description |
|------|-------------|
| Validator | Validates the values it supports: Supports(v) bool and Validate(ctx, v) error. Returns an Error for a value the client got wrong, and any other error for a fault of its own, which renders as a 500. |
| Validator.Supports | Reports whether the validator checks a value. A Set runs Validate only on values it supports. |
| Validator.Validate | Validates a value, handing the context to the rules it runs. |
| ValidatorGroup | The fx group tag validators plug in through: group:"httpvalidation:validator". httprouter collects it. |
| ProvideValidator | Plugs the validator a constructor builds from the graph into ValidatorGroup. A constructor returning a nil Validator plugs in nothing. |
| Set | Runs every validator that supports a value and merges their failures, so the result never depends on the order the validators were given in. Safe for concurrent use. |
| NewSet | Returns a Set of the given validators, leaving out a nil validator or a nil pointer behind one. A Set without the StructValidator checks no validate tags. |
| Set.Supports | Reports true: a Set takes any value. |
| Set.Validate | Runs every validator that supports the value. A validator's own fault is returned as it was, even beside another's failure; otherwise the failures merge into one Error, as Merging describes. |
| Module | Plugs a StructValidator, built from the rules in RuleGroup, into ValidatorGroup. An app that doesn't list it checks no validate tags at all. |
| StructValidator | Checks a struct's validate tags and the struct rules for its type, on go-playground/validator with required structs enabled. Passes a value that isn't a struct or a pointer to one, and a struct without validate tags. Safe for concurrent use. |
| NewStructValidator | Returns a StructValidator running the given rules, leaving out a nil rule. Fails with ErrInvalidRule or ErrDuplicateRule, naming the tag or type. |
| StructValidator.Supports | Reports whether a value is a struct, or a pointer to one, that carries a validate tag or has a struct rule, or reaches a type that does through exported or embedded fields, pointers, slices, arrays or maps, or has such a field of interface type. A field tagged protobuf_oneof doesn't count, so proto messages skip it. Computed once per type. |
| StructValidator.Validate | Checks a value and returns an Error listing every failure, naming each field by its full path, as Field names describes. |
| Rule | A custom check the struct validator runs: a field rule for a validate tag, or a struct rule for a type. Only FieldRule and StructRule make one. |
| FieldRule | A rule running a go-playground validator.FuncCtx on every field tagged with a tag, with the validation's context. |
| StructRule | A rule running a go-playground validator.StructLevelFuncCtx on every value of a type, with the validation's context. A pointer stands for its element type, and a nil pointer works. Failures are reported through ReportError, whose field name is used as given. |
| RuleGroup | The fx group tag rules plug in through: group:"httpvalidation:rule". httprouter collects it. |
| ProvideRule | Plugs the rule a constructor builds from the graph into RuleGroup. A constructor returning a nil Rule plugs in nothing. |
| Error | A validation failure, rendering through httpproblem as a 422 problem with code validation_failed and an errors member listing its fields, with no detail of its own. Its message lists the failing fields' paths, for logs and spans. |
| Error.Fields | One FieldError per failing rule. |
| Error.Error | Lists the failing fields' paths in dot form and the rules they fail. |
| Error.StatusCode | Returns 422. |
| Error.Code | Returns validation_failed. |
| Error.Extensions | Returns the errors member, holding Fields. |
| Binding | Returns the name a struct field binds from and where its value comes from, taken from its first json, param, query, form or header tag that names it: the whole path and the location a validation entry carries for a top-level field that isn't an untagged embedded struct (a nested field's entry carries its full path and the outermost field's location). Reports false when no binding tag names it, a name of - or empty not counting, so the caller applies its own fallback. |
| InBody, InPath, InQuery, InForm, InHeader | Where a field's value comes from, as Binding and FieldError.In report it: body (a json tag), path (param), query, form and header. |
| FieldError | One failing rule: path, in, rule and param, codes a client translates in the user's language. |
| FieldError.Path | The field's full path from the validated value, such as items, 1 and qty, each name as the client's encoding names it. Left out for a rule on the value as a whole. |
| FieldError.In | Where the field came from: body, path, query, form or header. |
| FieldError.Rule | The failing rule's name, such as required or string.min_len. When every alternative of a rule such as eq=0 or min=8 failed, all of them with their parameters, separated by a pipe. |
| FieldError.Param | The rule's parameter, such as 1 for gte=1. Left out when it has none, or when Rule holds several alternatives. |
| Path | A field's full path, one Segment per step: a field's name, a list index or a map key. Encodes as a JSON array of strings and non-negative integers, the shape of a Standard Schema issue path, so each client builds its own key from it. |
| Path.String | Renders the path with dots, such as items.1.qty, for logs and test messages. Not a wire format: a name holding a dot reads as two segments. |
| ParsePath | Reads path text in dot syntax (items.0.qty), bracket syntax (items[0].qty) or a mix, a bracket keeping its dots as one segment. A segment that is a canonical decimal fitting an int is an index, and any other, 007 included, a name. Text with an empty segment, or an unclosed or stray bracket, fails with ErrInvalidPath. |
| Segment | One step of a Path: a name or an index, never both. The zero Segment is the empty name. |
| NameSegment | Returns a segment naming a field by its binding name, a proto field by its JSON name, a oneof by its name, or a map key by its text, whatever the key's type. |
| IndexSegment | Returns a segment for a list or array index. Panics on a negative index. |
| Segment.Name | Returns the segment's name, reporting false when it's an index. |
| Segment.Index | Returns the segment's index, reporting false when it's a name. |
| Segment.String | Returns the segment's name, or its index in decimal. |
| Segment.MarshalJSON | Encodes a name as a JSON string and an index as a JSON number. |
| Segment.UnmarshalJSON | Decodes a JSON string as a name and a non-negative JSON integer that fits an int as an index. Anything else, such as a bool, null, a negative or fractional number, or an integer past an int's range, fails with ErrInvalidPath and leaves the segment unchanged. |
| ErrDuplicateRule | Two field rules for one tag, or two struct rules for one type, a pointer counting as its element type. Carries the tag or type. |
| ErrInvalidRule | A rule go-playground would refuse: an empty or reserved tag, a tag containing a character it reserves, a struct rule without a type, or a rule without a function. Carries the tag or type. |
| ErrInvalidPath | Path text ParsePath can't read, with an empty segment or an unclosed or stray bracket, or a JSON path segment that is neither a string nor a non-negative integer fitting an int. Carries the text. |
| protobuf.Validator | Checks proto messages against their protovalidate constraints, and supports nothing else. Safe for concurrent use. |
| protobuf.NewValidator | Returns a protobuf.Validator over one protovalidate validator, which compiles each message type's constraints once. |
| protobuf.Validator.Supports | Reports whether the value is a proto.Message. |
| protobuf.Validator.Validate | Checks a proto message and returns an Error with an entry per violation, naming fields by their proto3 JSON names and carrying the constraint's rule id, not its text. A constraint that can't be compiled or evaluated is returned as it is, rendering as a 500. |
| protobuf.Module | Plugs protobuf.Validator into ValidatorGroup, for every router in the app. |

## Usage

### Validating

Handlers validate explicitly: binding never does. A Set runs every validator that supports the value, and only those. The struct validator supports a struct that carries validate tags, or has a struct rule, itself or in a type it reaches; the protobuf validator supports proto messages. So a proto message skips go-playground unless a struct rule names its type, in which case both validators run. A value no validator supports passes.

A failure is an Error, which httpproblem renders as a 422 problem. For POST /orders:

```json
{"type":"about:blank","code":"validation_failed","title":"Unprocessable Entity","status":422,"instance":"/orders","errors":[{"path":["items",1,"qty"],"in":"body","rule":"gte","param":"1"},{"path":["sku"],"in":"body","rule":"sku"}]}
```

An entry carries codes, not text: a frontend maps it into its form by path and translates rule and param in the user's language. Form libraries key fields differently, so each joins the path its own way: items.1.qty for Nuxt UI (the Standard Schema issue path) and React Hook Form, items[1].qty for TanStack Form and VeeValidate.

#### Merging

When several validators fail one value, their entries merge into one Error, sorted by path segment by segment, so the failure is the same on every start of the app: entries without a path first, a path before the longer paths it begins, an index before a name at one position, indices in numeric order (items.2 before items.10) and names by their bytes, then by rule, in and param. A validator's own fault, such as a constraint protovalidate can't evaluate, wins over every failure and renders as a 500.

### Protobuf apps

A proto app lists protobuf.Module beside Module. Without it, a proto message's protovalidate constraints go unchecked, and nothing says so: the message passes.

A body that can't be bound at all (malformed JSON, abc into an int) stays a 400, so clients can tell binding from validation by status alone.

### Field names

A struct field is named by the first of its json, param, query, form and header tags, cut at the first comma and skipping one that's empty or -, and by its Go name with none. A nested field is named by its full path from the validated value: a name segment for each field, an index segment for each slice or array subscript, and a name segment holding each map key's text, whatever the key's type, so a map keyed by int gives the key 3 as the name 3, and a key holding dots or brackets stays one segment, unless it holds `].` (or `][` where the map's elements take a subscript of their own), which go-playground's unescaped namespace can't split back: such a key splits there, and the entry stays a 422. A binding name holding a dot or a bracket, such as filter[status], is one segment too. Behind a field of interface type the walk has no type to go by, so the rest of the path is read as ParsePath reads text: a subscript that's a canonical decimal there is an index, a map key of 7 included. An embedded struct without a binding tag is left out of the path, as encoding/json and Echo's binder flatten it. in comes from the binding tag of the outermost field on the path:

| Tag | in |
|-----|----|
| json, or none | body |
| param | path |
| query | query |
| form | form |
| header | header |

Entries carry rule and param, which are what a client localises from, and no message. A struct rule's ReportError names its own field, used as given: the names the walk finds among the type's fields join the path as above, the rest is read as path text, as ParsePath reads it, and text that isn't a path becomes one name segment, so a report never fails validation. A report without a field name is an entry without a path.

A proto field is named by its proto3 JSON name, as protojson, the mfridman/go-json plugin and protobuf-es write it (tenantId for tenant_id, or its json_name), and a oneof by its proto name; a list index is an index segment, and a map key a name segment: a string key as it is, an integer key in decimal and a bool key as true or false. Its entry carries rule, the constraint's id, and param when the constraint's value is a single number or string, or the expected bool of bool.const; protovalidate's message is dropped. A flag constraint, whose true only switches the rule on (required, string.email, enum.defined_only), carries no param, as a struct entry for required carries none.

A custom validator builds each entry's Path from NameSegment and IndexSegment, or reads it from text with ParsePath:

```go
entry := httpvalidation.FieldError{
	Path: httpvalidation.Path{httpvalidation.NameSegment("items"), httpvalidation.IndexSegment(i), httpvalidation.NameSegment("qty")},
	In:   httpvalidation.InBody,
	Rule: "stock",
}
```

### Custom rules

FieldRule registers a validate tag, and StructRule a check on a type. Both take go-playground's own function types and receive the context validation was given. A few things follow from go-playground's behaviour:

- A tag go-playground reserves (required, omitempty, dive and the like), an empty one, one containing a character it reserves such as "," or "|", or a missing function fails the build with ErrInvalidRule rather than panicking.
- Any other built-in tag, such as email, may be reused, which replaces it for every struct in the app. So may one that stands for several, such as country_code.
- A field rule isn't called for a nil pointer field, which fails with the rule's tag, as it does with a built-in one. Put omitnil or omitempty before the tag where the field is optional.
- A tag no rule registers panics when a struct carrying it is validated; a router's Recover turns that into a 500, and a handler test that validates its request catches it.

### Standalone

A plain net/http handler validates a decoded body through a Set and writes the failure through httpproblem:

```go
sku := httpvalidation.FieldRule("sku", func(_ context.Context, fl validator.FieldLevel) bool {
	return strings.HasPrefix(fl.Field().String(), "SKU-")
})

structs, err := httpvalidation.NewStructValidator(sku)
if err != nil {
	return err
}

set := httpvalidation.NewSet(structs, protobufValidator)

problems := httpproblem.NewWriter()

handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	var req CreateOrder

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "malformed body", http.StatusBadRequest)
		return
	}

	if err := set.Validate(r.Context(), &req); err != nil {
		problems.WriteError(w, r, err) // a 422 problem, or a 500 for a validator's own fault
		return
	}

	// ...
})
```

### With fx

httprouter collects the validator group. List Module first: without it, validate tags go unchecked, silently. Provide a rule once, beside it, and list protobuf.Module to validate proto messages, and every router validates with them, with no per-server wiring:

```go
app := kernel.New(kernel.Options{
	// ...
	Shared: fx.Options(
		httpserver.Module, httprouter.Module,
		httpvalidation.Module,
		httpvalidation.ProvideRule(func(skus *catalog.SKUs) httpvalidation.Rule {
			return httpvalidation.FieldRule("sku", func(ctx context.Context, fl validator.FieldLevel) bool {
				return skus.Exists(ctx, fl.Field().String())
			})
		}),
		protobuf.Module,
		api.Module,
	),
})
```

A handler validates with c.Validate, or with c.ValidateCtx when a rule reads the request's context, since c.Validate hands rules none:

```go
func (h *OrdersHandler) create(c *echo.Context) error {
	var req CreateOrder
	if err := c.Bind(&req); err != nil {
		return err
	}

	if err := c.ValidateCtx(&req); err != nil {
		return err
	}

	// ...
}
```

Two rules for one tag or type, or an invalid rule, fail startup with ErrDuplicateRule or ErrInvalidRule. Plug in a validator of your own with ProvideValidator; its Supports names the values it checks:

```go
httpvalidation.ProvideValidator(func() httpvalidation.Validator { return OrderLimits{} })
```
