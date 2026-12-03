# http/httpvalidation

Request validation for an fx app's [http/httprouter](../httprouter/README.md) routers and plain net/http handlers: structs checked against their validate tags and the app's custom rules, proto messages against their protovalidate constraints when plugged in, and failures rendered through [http/httpproblem](../httpproblem/README.md) as a 422 problem naming each failing field as the client sent it.

## Configuration

httpvalidation has no Config. Which rules and validators an app runs is developer wiring: plug a rule in with ProvideRule, and a validator with its Module, such as protobuf.Module, or ProvideValidator.

## Exported Members

| Name | Description |
|------|-------------|
| Validator | Validates the values it owns and passes the rest: Validate(ctx, v) error. Returns an Error for a value the client got wrong, and any other error for a fault of its own, which renders as a 500. |
| Validator.Validate | Validates a value, handing the context to the rules it runs. |
| ValidatorGroup | The fx group tag validators plug in through: group:"httpvalidation:validator". httprouter collects it. |
| ProvideValidator | Plugs the validator a constructor builds from the graph into ValidatorGroup. A constructor returning a nil Validator plugs in nothing. |
| Set | Runs the built-in struct validator, then each plugged-in validator in order, and returns the first failure without running the rest. Safe for concurrent use. |
| NewSet | Returns a Set whose struct validator runs the given rules, followed by the given validators, leaving out a nil validator or a nil pointer behind one. Fails as NewStructValidator does. |
| Set.Validate | Runs each validator in turn and returns the first error, an Error or a validator's own fault as it was returned. |
| StructValidator | Checks a struct's validate tags and the struct rules for its type, on go-playground/validator with required structs enabled. Passes a value that isn't a struct or a pointer to one, and a struct without validate tags. Safe for concurrent use. |
| NewStructValidator | Returns a StructValidator running the given rules, leaving out a nil rule. Fails with ErrInvalidRule or ErrDuplicateRule, naming the tag or type. |
| StructValidator.Validate | Checks a value and returns an Error listing every failure, naming each field by its full path and binding tag. |
| Rule | A custom check the struct validator runs: a field rule for a validate tag, or a struct rule for a type. Only FieldRule and StructRule make one. |
| FieldRule | A rule running a go-playground validator.FuncCtx on every field tagged with a tag, with the validation's context. |
| StructRule | A rule running a go-playground validator.StructLevelFuncCtx on every value of a type, with the validation's context. A pointer stands for its element type, and a nil pointer works. Failures are reported through ReportError, whose field name is used as given. |
| RuleGroup | The fx group tag rules plug in through: group:"httpvalidation:rule". httprouter collects it. |
| ProvideRule | Plugs the rule a constructor builds from the graph into RuleGroup. A constructor returning a nil Rule plugs in nothing. |
| Error | A validation failure, rendering through httpproblem as a 422 problem with code validation_failed and an errors member listing its fields, with no detail of its own. Its message lists the failing fields, for logs and spans. |
| Error.Fields | One FieldError per failing rule. |
| Error.Error | Lists the failing fields and the rules they fail. |
| Error.StatusCode | Returns 422. |
| Error.Code | Returns validation_failed. |
| Error.Extensions | Returns the errors member, holding Fields. |
| FieldError | One failing rule: field, in, rule, param and message. |
| FieldError.Field | The field's full path from the validated value, such as items[1].qty, each segment named as the client's encoding names it. Left out for a rule on the value as a whole. |
| FieldError.In | Where the field came from: body, path, query, form or header. |
| FieldError.Rule | The failing rule's name, such as required or string.min_len. |
| FieldError.Param | The rule's parameter, such as 1 for gte=1. Left out when it has none. |
| FieldError.Message | The validator's own description of the failure. Left out when the validator supplies none, as the struct validator never does. |
| ErrDuplicateRule | Two field rules for one tag, or two struct rules for one type, a pointer counting as its element type. Carries the tag or type. |
| ErrInvalidRule | A rule go-playground would refuse: an empty or reserved tag, a tag containing a character it reserves, a struct rule without a type, or a rule without a function. Carries the tag or type. |
| protobuf.Validator | Checks proto messages against their protovalidate constraints and passes any other value. Safe for concurrent use. |
| protobuf.NewValidator | Returns a protobuf.Validator over one protovalidate validator, which compiles each message type's constraints once. |
| protobuf.Validator.Validate | Checks a proto message and returns an Error with an entry per violation, naming fields by their proto3 JSON names. A constraint that can't be compiled or evaluated is returned as it is, rendering as a 500. |
| protobuf.Module | Plugs protobuf.Validator into ValidatorGroup, for every router in the app. |

## Usage

### Validating

Handlers validate explicitly: binding never does. A Set runs the built-in struct validator first, then the plugged-in validators in order, and the first failure wins. Each validator passes values it doesn't own (the struct validator passes anything that isn't a struct, and the protobuf validator anything that isn't a proto message), so validators plugged in for the whole app never meet a value meant for another.

A failure is an Error, which httpproblem renders as a 422 problem. For POST /orders:

```json
{"type":"about:blank","code":"validation_failed","title":"Unprocessable Entity","status":422,"instance":"/orders","errors":[{"field":"sku","in":"body","rule":"sku"},{"field":"items[1].qty","in":"body","rule":"gte","param":"1"}]}
```

A body that can't be bound at all (malformed JSON, abc into an int) stays a 400, so clients can tell binding from validation by status alone.

### Field names

A struct field is named by the first of its json, param, query, form and header tags, cut at the first comma and skipping one that's empty or -, and by its Go name with none. A nested field is named by its full path from the validated value, an index as [1] and a map key unquoted as [env]; an embedded struct without a binding tag is left out of the path, as encoding/json and Echo's binder flatten it. in comes from the binding tag of the outermost field on the path:

| Tag | in |
|-----|----|
| json, or none | body |
| param | path |
| query | query |
| form | form |
| header | header |

go-playground entries carry rule and param, which are what a client localises from, and no message. A struct rule's ReportError names its own field, used as given; a report without a field name is an entry without field.

A proto field is named by its proto3 JSON name, as protojson, the mfridman/go-json plugin and protobuf-es write it (tenantId for tenant_id, or its json_name), and a oneof by its proto name. Its entry carries protovalidate's message, and param when the constraint's value is a single number or string, or the expected bool of bool.const. A flag constraint, whose true only switches the rule on (required, string.email, enum.defined_only), carries no param, as a struct entry for required carries none.

### Custom rules

FieldRule registers a validate tag, and StructRule a check on a type. Both take go-playground's own function types and receive the context validation was given. A few things follow from go-playground's behaviour:

- A tag go-playground reserves (required, omitempty, dive and the like), an empty one, one containing a character it reserves such as "," or "|", or a missing function fails the build with ErrInvalidRule rather than panicking.
- Any other built-in tag, such as email, may be reused, which replaces it for every struct in the app.
- A field rule isn't called for a nil pointer field, which fails with the rule's tag, as it does with a built-in one. Put omitnil or omitempty before the tag where the field is optional.
- A tag no rule registers panics when a struct carrying it is validated; a router's Recover turns that into a 500, and a handler test that validates its request catches it.

### Standalone

A plain net/http handler validates a decoded body through a Set and writes the failure through httpproblem:

```go
sku := httpvalidation.FieldRule("sku", func(_ context.Context, fl validator.FieldLevel) bool {
	return strings.HasPrefix(fl.Field().String(), "SKU-")
})

set, err := httpvalidation.NewSet([]httpvalidation.Rule{sku}, protobufValidator)
if err != nil {
	return err
}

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

httprouter collects the rule and validator groups from 0.6.0. Provide a rule once, beside it, and list protobuf.Module to validate proto messages, and every router validates with them, with no per-server wiring:

```go
app := kernel.New(kernel.Options{
	// ...
	Shared: fx.Options(
		httpserver.Module, httprouter.Module,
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

Two rules for one tag or type, or an invalid rule, fail startup with ErrDuplicateRule or ErrInvalidRule. Plug in a validator of your own with ProvideValidator; it should pass values it doesn't own:

```go
httpvalidation.ProvideValidator(func() httpvalidation.Validator { return OrderLimits{} })
```
