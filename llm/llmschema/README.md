# llm/llmschema

Builds the JSON schemas a structured-output LLM call needs: generated strict from the Go type or proto message the answer parses into, or made strict from a fragment published elsewhere, constrained at runtime, cut down to the wire form one provider accepts, and used to validate the answer against every constraint the wire form dropped. [docs/llm.md](../../docs/llm.md) says why it's shaped this way.

## Configuration

None. llmschema is plain functions. An app that lets the operator pick the provider keeps that choice in its own config and passes it to Wire.

## Exported Members

### llmschema

| Name | Description |
|------|-------------|
| Reflect | Returns the schema of a Go type, fully inlined and strict: every object closed, every property required, and a field tagged omitempty or omitzero made nullable, unless also tagged jsonschema required. Every jsonschema tag constraint is kept. A type with MarshalText and no schema of its own, such as netip.Addr, is a string, which its JSONSchemaExtend method can add to, such as an enum of its values. Each call returns a fresh schema. Fails with ErrRecursiveType, ErrOpenObject, ErrCustomMarshaler, or ErrUnsupportedKeyword on a keyword outside the allowlist, such as a []byte field's contentEncoding. |
| StrictFragment | Returns a strict copy of a JSON schema fragment, under the same rule as Reflect, in the fragment's own property order and with nothing removed. The fragment is left unmodified. oneOf becomes anyOf, as both wire forms read it, so validation means what the model was told. Fails with ErrOpenObject, with ErrUnsupportedKeyword on a keyword outside the allowlist or a $ref, anyOf or oneOf beside properties, or with ErrOneOfWithAnyOf. Its root $defs and the local refs into them are kept, and a node pointing at one isn't open for lacking properties itself. |
| SetEnum | Constrains the property at a path to a list of values: an array's elements, or a nullable property's non-null branch, keeping null allowed. An empty list changes nothing. Fails with ErrUnknownPath, or ErrNotString when those values aren't strings. |
| Describe | Replaces the description of the property at a path, on the non-null branch of a nullable property. Fails with ErrUnknownPath. |
| SetProperty | Adds a strict copy of a schema to an object schema as a property and lists it as required. The given schema is left unchanged. Fails with ErrOpenObject or ErrUnsupportedKeyword when it can't be made strict, and ErrUnsupportedKeyword on the schema true or false. |
| Object | Returns a closed object schema whose properties, in sorted name order and all required, are fragments made strict and kept as raw JSON. Fails as StrictFragment does, and with ErrUnsupportedKeyword on a false fragment or one holding $ref, $dynamicRef, $defs or definitions. |
| Wire | Takes a *jsonschema.Schema, or JSON text as a jsontext.Value, json.RawMessage or []byte, and returns it in the form one provider's call carries, as JSON in the schema's property order, with the limits and formats the provider won't take removed and written into descriptions. The schema is left unmodified. |
| Validate | Checks an answer against the full schema, given as Wire takes it, every dropped limit and known format included. An answer repeating a member name is a violation, and so is one holding a number with an exponent past 1,000 either way. Returns nil, a ValidationError, or ErrInvalidSchema for a schema that won't compile, including one with a $ref outside itself, which is never loaded. |
| OpenAI | The provider name of OpenAI's structured outputs, for Wire. |
| Anthropic | The provider name of Anthropic's structured outputs, for Wire. |
| ValidationError | Every way an answer fails its schema. |
| ValidationError.Violations | Each violation once, one property to a violation, sorted by Pointer then Message, so the same answer always gives the same text. |
| ValidationError.Error | The violations one per line, as text to send back to the model for the single retry. |
| Violation | One way an answer fails its schema. |
| Violation.Pointer | The RFC 6901 JSON Pointer of the failing value, "" for the root. |
| Violation.Message | What is wrong with the value. |
| ErrOpenObject | A map, patternProperties, an any value, an empty subschema, an object with neither properties nor additionalProperties false, or an array with no item schema. The error names its JSON Pointer. |
| ErrRecursiveType | A Go type that refers to itself. The error names the type. |
| ErrCustomMarshaler | A Go type that writes its own JSON with MarshalJSON or MarshalJSONTo and has no JSONSchema or JSONSchemaAlias method to describe it. The error names the type. |
| ErrUnknownPath | A path that names no property, or ends inside a property built by Object. The schema is left unchanged. |
| ErrNotString | Enum values for a property whose values, after array items and the non-null branch, aren't strings. The schema is left unchanged. |
| ErrUnknownProvider | A provider Wire has no policy for. |
| ErrRootNotObject | A schema given to Wire whose root isn't an object. |
| ErrUnsupportedKeyword | A keyword outside the allowlist, at build time or in Wire; a $ref, anyOf or oneOf beside properties, or in a Go type's schema any $ref or nested $defs, in a schema being made strict; or a false fragment, or a reference or definitions keyword anywhere in one, given to Object. The error names its JSON Pointer. |
| ErrOneOfWithAnyOf | A node holding both oneOf and anyOf, which neither the strict pass nor a wire form can carry once oneOf becomes anyOf. The error names its JSON Pointer. |
| ErrAnyOfWithSiblings | A node holding anyOf or oneOf beside type or properties, which anthropic refuses. The error names its JSON Pointer. |
| ErrInvalidSchema | A schema Validate can't compile: a programming error, never one to send back to the model. |

### llmschema/protobuf

| Name | Description |
|------|-------------|
| FromProto | Returns the schema of a proto message in protojson's shape, under the same rules: closed, inlined, no enum zero value, every field required, and a field with presence nullable unless protovalidate marks it required or it's a proto2 required field. Oneof members are described as exclusive. Given descriptor files with source info, comments become descriptions. Fails with llmschema.ErrOpenObject. |

## Usage

### Standalone

Build the full schema from the type the answer decodes into, add the constraints only known at runtime, and send the provider its wire form. Validate the answer against the full schema, retry once with the violations, then decode:

```go
type Classification struct {
	Reasoning string `json:"reasoning"`
	Summary   string `json:"summary"        jsonschema:"maxLength=80,description=One-line summary."`
	Category  string `json:"category"`
	Note      string `json:"note,omitempty"`
}

// Model sends one structured-output request and returns the answer's JSON text.
type Model interface {
	Complete(ctx context.Context, prompt string, schema jsontext.Value) ([]byte, error)
}

func Classify(ctx context.Context, model Model, provider string, categories []string, prompt string) (Classification, error) {
	schema, err := llmschema.Reflect[Classification]()
	if err != nil {
		return Classification{}, err
	}

	if err = llmschema.SetEnum(schema, categories, "category"); err != nil {
		return Classification{}, err
	}

	wire, err := llmschema.Wire(provider, schema)
	if err != nil {
		return Classification{}, err
	}

	answer, err := model.Complete(ctx, prompt, wire)
	if err != nil {
		return Classification{}, err
	}

	if err = llmschema.Validate(schema, answer); err != nil {
		if _, ok := errors.AsType[*llmschema.ValidationError](err); !ok {
			return Classification{}, err
		}

		retry := prompt + "\n\nYour previous answer was invalid:\n" + err.Error()

		if answer, err = model.Complete(ctx, retry, wire); err != nil {
			return Classification{}, err
		}

		if err = llmschema.Validate(schema, answer); err != nil {
			return Classification{}, fmt.Errorf("validating retried answer: %w", err)
		}
	}

	var out Classification

	if err = json.Unmarshal(answer, &out); err != nil {
		return Classification{}, fmt.Errorf("decoding answer: %w", err)
	}

	return out, nil
}
```

Here `json` is `encoding/json/v2`. A null `note` decodes to the empty string. The model sees the summary's limit as "One-line summary. At most 80 characters long." on providers that won't take `maxLength`; Validate still enforces it.

A proto message works the same way through the protobuf package, decoded with protojson:

```go
schema, err := protobuf.FromProto((&pb.Classification{}).ProtoReflect().Descriptor(), files)
if err != nil {
	return err
}

wire, err := llmschema.Wire(llmschema.Anthropic, schema)
if err != nil {
	return err
}

answer, err := model.Complete(ctx, prompt, wire)
if err != nil {
	return err
}

if err = llmschema.Validate(schema, answer); err != nil {
	return err // or retry once, as above
}

var out pb.Classification

if err = protojson.Unmarshal(answer, &out); err != nil {
	return err // a oneof answered twice fails here: this error is the retry text
}
```

`files` holds descriptor files with source info, as [protoschema's README](../../proto/protoschema/README.md#descriptions) builds them, or nil for no descriptions.

#### What a schema holds

- **Nullability** follows `omitempty` or `omitzero`: a field tagged with either is required and nullable, `anyOf` its schema and null. A field tagged `jsonschema:"required"`, and a pointer field without them, stays required and non-null. For proto messages it follows field presence.
- **Refused shapes.** Types that write their own JSON with MarshalJSON, `json.RawMessage` among them, fail with ErrCustomMarshaler unless they supply a schema. Maps, `any`, `google.protobuf.Struct`, `Value`, `ListValue` and `Any`, and arrays with no item schema fail with ErrOpenObject: a closed open object only ever comes back `{}`. Recursive Go types fail with ErrRecursiveType, recursive messages with ErrOpenObject.
- **Allowed keywords.** Schemas may hold only these, at build time and in Wire; any other fails with ErrUnsupportedKeyword naming it:
  - structure: `type`, `properties`, `required`, `additionalProperties`, `items`, `prefixItems`, `enum`, `const`, `anyOf`, `oneOf`, and in fragments `$defs`, `definitions` and `$ref`;
  - annotations: `description`, `title`, `default`, and `examples`, `$comment`, `deprecated`, `readOnly`, `writeOnly`, `$schema` and `$id`, which Wire drops;
  - limits and `format`, which Wire keeps or moves into descriptions per provider: `minLength`, `maxLength`, `pattern`, `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `multipleOf`, `minItems`, `maxItems`, `uniqueItems`, `minProperties`, `maxProperties`, `format`;
  - `x-` extensions, kept in the full schema and dropped by Wire.

  So a `[]byte` field, which reflects with `contentEncoding`, is refused, as are older drafts' array-valued `items` and boolean exclusive bounds, which Validate's draft 2020-12 compiler can't read.
- **Fragments** published elsewhere go through StrictFragment, or Object to combine several into one schema; a property built by Object is opaque to SetEnum and Describe. An allOf is refused rather than merged, since closing each branch would make them refuse each other's properties, as are a $ref, anyOf or oneOf beside properties, such as a discriminated union. oneOf becomes anyOf in the full schema. Object refuses references and definitions anywhere in a fragment, which stop resolving once it sits under a property.
- **Oneof exclusivity** isn't in the schema; each member's description asks for at most one, and protojson.Unmarshal refuses an answer that sets two.

#### Wire forms

| Provider | Removed and described | Formats kept |
|----------|-----------------------|--------------|
| openai | minLength, maxLength, pattern, uniqueItems, minProperties, maxProperties, default; oneOf becomes anyOf | date-time, time, date, duration, email, hostname, ipv4, ipv6, uuid |
| anthropic | minimum, maximum, exclusiveMinimum, exclusiveMaximum, multipleOf, minLength, maxLength, minItems, maxItems, uniqueItems, minProperties, maxProperties; oneOf becomes anyOf | date-time, time, date, duration, email, hostname, uri, ipv4, ipv6, uuid |

Any other format, such as protojson's int64, is removed and described too. Keywords that shape the answer are never removed: Wire fails on any keyword outside the allowlist instead.

### With fx

llmschema has no Module. Build the schema once where the code that calls the model is constructed, and keep the full schema and its wire form beside each other:

```go
type Classifier struct {
	model  Model
	schema *jsonschema.Schema
	wire   jsontext.Value
}

type ClassifierParams struct {
	fx.In

	Model  Model
	Config Config
}

func NewClassifier(p ClassifierParams) (*Classifier, error) {
	schema, err := llmschema.Reflect[Classification]()
	if err != nil {
		return nil, err
	}

	if err = llmschema.SetEnum(schema, p.Config.Categories, "category"); err != nil {
		return nil, err
	}

	wire, err := llmschema.Wire(p.Config.Provider, schema)
	if err != nil {
		return nil, err
	}

	return &Classifier{model: p.Model, schema: schema, wire: wire}, nil
}

var Module = fx.Module("classifier", fx.Provide(NewClassifier))
```

A schema the provider can't take then fails the app at startup, not on the first call.
