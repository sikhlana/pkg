package llmclient

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/invopop/jsonschema"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"go.saifmahmud.name/pkg/llm/llmschema"
	"go.saifmahmud.name/pkg/llm/llmschema/protobuf"
)

// maxSchemaName is the longest schema name OpenAI takes.
const maxSchemaName = 64

// defaultSchemaName names a schema whose type gives no usable name.
const defaultSchemaName = "answer"

// Structured asks c for an answer of type T, validated against its full schema and decoded into T. The schema is
// [Request.Schema] when it's set, such as one with runtime enums, and otherwise T's own: [protobuf.FromProto]'s from
// its descriptor for a proto message, and [llmschema.Reflect]'s for anything else. Its name is the request's, or T's
// type name with every character outside a-z, A-Z, 0-9, "_" and "-" replaced by "_" and cut to 64, falling back to
// answer. A proto message, given as its pointer type such as *pb.Answer, decodes with protojson; anything else with
// encoding/json/v2.
//
// An answer that violates the schema, or passes it but doesn't decode, is retried once, with the failed answer and the
// violations or the decode error, and with "-retry" appended to [Request.IdempotencyKey] when it's set. The retry
// failing the same way returns [ErrInvalidAnswer] wrapping its violations or decode error. An answer cut off at the
// output cap returns [ErrTruncated] without a retry, and a transport, provider or refusal error returns at once.
//
// Nothing is sent for a schema that can't be built, compiled or shaped, which fails with [ErrInvalidRequest] wrapping
// its own error, nor for a
// request carrying tools or a schema name outside OpenAI's pattern, which fail with [ErrUnsupportedSetting]. The
// returned [Usage] sums every attempt, and each is recorded with its own outcome: an answer that fails its schema or
// decoding, or stops at the output cap, is recorded as that attempt's error.
func Structured[T any](ctx context.Context, c *Client, req Request) (T, Usage, error) {
	var zero T

	if len(req.Tools) > 0 {
		return zero, Usage{}, classify(fmt.Errorf("%w: tools in a structured request", ErrUnsupportedSetting))
	}

	schema, err := structuredSchema[T](req.Schema)
	if err != nil {
		return zero, Usage{}, invalidRequest(err)
	}

	req.Schema = schema

	var (
		out     T
		problem error
	)

	// judge checks each answer inside its attempt, so the attempt is recorded with the answer's outcome.
	judge := func(resp Response) error {
		var fatal error

		out, problem, fatal = check[T](resp, schema.Schema)

		switch {
		case fatal != nil:
			return fatal
		case problem != nil:
			return fmt.Errorf("%w: %w", ErrInvalidAnswer, problem)
		default:
			return nil
		}
	}

	resp, err := c.complete(ctx, req, 1, judge)
	total := resp.Usage

	switch {
	case problem == nil && err != nil:
		return zero, total, err
	case problem == nil:
		return out, total, nil
	}

	retry := req
	retry.Messages = append(slices.Clip(req.Messages),
		AssistantMessage(resp.Text),
		UserMessage("Your answer didn't match the schema:\n"+problem.Error()+"\nAnswer again with JSON only."),
	)

	if req.IdempotencyKey != "" {
		retry.IdempotencyKey = req.IdempotencyKey + "-retry"
	}

	resp, err = c.complete(ctx, retry, 2, judge)
	total = total.add(resp.Usage)

	if err != nil {
		return zero, total, err
	}

	return out, total, nil
}

// structuredSchema returns the schema [Structured] sends for T: given's when set, otherwise T's own, under given's name
// or one derived from T.
func structuredSchema[T any](given *Schema) (*Schema, error) {
	var (
		name string
		full any
	)

	if given != nil {
		name, full = given.Name, given.Schema
	}

	if full == nil {
		s, err := ownSchema[T]()
		if err != nil {
			return nil, fmt.Errorf("building the schema of %s: %w", reflect.TypeFor[T](), err)
		}

		full = s
	}

	switch name {
	case "":
		name = schemaName(reflect.TypeFor[T]())
	default:
		if err := checkSchemaName(name); err != nil {
			return nil, err
		}
	}

	// Validate compiles the schema before checking the value, so a schema it can't compile fails here, before anything
	// is sent, rather than after the answer is billed.
	if err := llmschema.Validate(full, []byte("null")); errors.Is(err, llmschema.ErrInvalidSchema) {
		return nil, fmt.Errorf("compiling the schema of %s: %w", reflect.TypeFor[T](), err)
	}

	return &Schema{Name: name, Schema: full}, nil
}

// ownSchema returns T's schema: from its descriptor in protojson's shape when T is a proto message, which is how its
// answer decodes, and from its Go type otherwise.
func ownSchema[T any]() (*jsonschema.Schema, error) {
	var zero T

	if m, ok := any(zero).(proto.Message); ok {
		return protobuf.FromProto(m.ProtoReflect().Descriptor(), nil)
	}

	return llmschema.Reflect[T]()
}

// checkSchemaName returns [ErrUnsupportedSetting] for a schema name OpenAI refuses: empty, longer than 64, or with a
// character outside a-z, A-Z, 0-9, "_" and "-".
func checkSchemaName(name string) error {
	if name == "" || len(name) > maxSchemaName || sanitise(name) != name {
		return fmt.Errorf("%w: schema name %q outside [a-zA-Z0-9_-]{1,64}", ErrUnsupportedSetting, name)
	}

	return nil
}

// schemaName derives a schema name from t's name, pointers removed.
func schemaName(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	name := sanitise(t.Name())

	if len(name) > maxSchemaName {
		name = name[:maxSchemaName]
	}

	if name == "" {
		return defaultSchemaName
	}

	return name
}

// sanitise replaces every character of s outside [a-zA-Z0-9_-] with "_".
func sanitise(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			return r
		default:
			return '_'
		}
	}, s)
}

// check validates resp's answer against schema and decodes it. A problem worth one retry, its violations or a decode
// error, is returned as problem; err is one that ends the call.
func check[T any](resp Response, schema any) (T, error, error) {
	var zero T

	if resp.Stop == StopLength {
		return zero, nil, ErrTruncated
	}

	answer := []byte(resp.Text)

	if err := llmschema.Validate(schema, answer); err != nil {
		if _, ok := errors.AsType[*llmschema.ValidationError](err); ok {
			return zero, err, nil
		}

		return zero, nil, err
	}

	out, err := decode[T](answer)
	if err != nil {
		return zero, err, nil
	}

	return out, nil, nil
}

// decode decodes answer into a T: with protojson when T is a proto message, and with encoding/json/v2 otherwise.
func decode[T any](answer []byte) (T, error) {
	var out T

	if m, ok := any(out).(proto.Message); ok {
		msg := m.ProtoReflect().New().Interface()

		if err := protojson.Unmarshal(answer, msg); err != nil {
			return out, fmt.Errorf("decoding answer: %w", err)
		}

		decoded, _ := msg.(T)

		return decoded, nil
	}

	if err := json.Unmarshal(answer, &out); err != nil {
		return out, fmt.Errorf("decoding answer: %w", err)
	}

	return out, nil
}
