package llmschema

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The providers [Wire] has a policy for.
const (
	// OpenAI names OpenAI's structured outputs.
	OpenAI = "openai"

	// Anthropic names Anthropic's structured outputs.
	Anthropic = "anthropic"
)

// policy is what one provider's wire form removes beyond the allowlist every wire form applies, and
// the date it was last checked against the provider's documentation.
type policy struct {
	checked string

	// removed holds limits the wire form drops and writes into the description in words.
	removed []string

	// formats holds the format values the provider takes; any other is removed like a limit.
	formats []string

	// noAnyOfSiblings refuses anyOf beside type or properties.
	noAnyOfSiblings bool
}

// policyFor returns the dated policy of a provider. Entries change when a provider's docs do.
func policyFor(provider string) (policy, bool) {
	switch provider {
	case OpenAI:
		return policy{
			checked: "2026-12-12",
			// OpenAI documents length and pattern as supported, but its strict mode cuts text to meet
			// maxLength, which leaves junk, so they're removed as policy. Its docs list no uniqueItems,
			// minProperties, maxProperties or default, so they're removed too.
			removed: []string{
				kwMinLength,
				kwMaxLength,
				kwPattern,
				kwUniqueItems,
				kwMinProperties,
				kwMaxProperties,
				kwDefault,
			},
			formats: []string{"date-time", "time", "date", "duration", "email", "hostname", "ipv4", "ipv6", "uuid"},
		}, true
	case Anthropic:
		return policy{
			checked: "2026-12-12",
			removed: []string{
				kwMinimum, kwMaximum, kwExclusiveMinimum, kwExclusiveMaximum, kwMultipleOf,
				kwMinLength, kwMaxLength, kwMinItems, kwMaxItems, kwUniqueItems, kwMinProperties, kwMaxProperties,
			},
			formats: []string{
				"date-time",
				"time",
				"date",
				"duration",
				"email",
				"hostname",
				"uri",
				"ipv4",
				"ipv6",
				"uuid",
			},
			noAnyOfSiblings: true,
		}, true
	default:
		return policy{}, false
	}
}

// Wire returns the schema in the form one provider's call carries, as JSON in the schema's own
// property order: the limits and format values the provider won't take removed and appended to the
// node's description in words, so the model still sees them; the annotations examples, $comment,
// deprecated, readOnly, writeOnly, $schema and $id, and x- extensions, dropped silently; and oneOf
// renamed anyOf, the one union keyword both providers' strict modes take. The schema is a
// [jsonschema.Schema] pointer, or JSON text as a [jsontext.Value], [encoding/json.RawMessage] or
// []byte; any other value is marshalled deterministically. It's left unmodified.
//
// A keyword that shapes the answer is never removed. Wire fails with [ErrUnknownProvider], with
// [ErrRootNotObject], with [ErrUnsupportedKeyword] on any keyword outside llmschema's allowlist (the
// README lists it), with [ErrOneOfWithAnyOf], and for [Anthropic] with [ErrAnyOfWithSiblings]. Each
// names the JSON Pointer at fault.
func Wire(provider string, schema any) (jsontext.Value, error) {
	p, ok := policyFor(provider)

	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownProvider, provider)
	}

	raw, err := toJSON(schema)
	if err != nil {
		return nil, err
	}

	if raw.Kind() != '{' {
		return nil, ErrRootNotObject
	}

	root, err := readObject(raw)
	if err != nil {
		return nil, fmt.Errorf("reading schema: %w", err)
	}

	if !slices.Contains(typesOf(root), typeObject) {
		return nil, ErrRootNotObject
	}

	out, err := p.wire(raw, "")
	if err != nil {
		return nil, err
	}

	if err = out.Compact(); err != nil {
		return nil, fmt.Errorf("compacting wire form: %w", err)
	}

	return out, nil
}

// toJSON returns a schema given to [Wire] or [Validate] as JSON text: a [jsontext.Value] (which
// [encoding/json.RawMessage] is an alias of) or []byte as it is, and any other value marshalled
// deterministically.
func toJSON(schema any) (jsontext.Value, error) {
	switch v := schema.(type) {
	case jsontext.Value:
		return v, nil
	case []byte:
		return v, nil
	}

	raw, err := json.Marshal(schema, json.Deterministic(true))
	if err != nil {
		return nil, fmt.Errorf("marshalling schema: %w", err)
	}

	return raw, nil
}

func (p policy) wire(v jsontext.Value, ptr string) (jsontext.Value, error) {
	if v.Kind() != '{' {
		return v, nil
	}

	members, err := readObject(v)
	if err != nil {
		return nil, fmt.Errorf("reading %q: %w", ptr, err)
	}

	if err = p.check(members, ptr); err != nil {
		return nil, err
	}

	var (
		kept  []member
		notes []string
	)

	for _, m := range members {
		class := classify(m.name)

		switch {
		case class == classDropped, class == classVendor:
			continue
		case slices.Contains(p.removed, m.name):
			if note := limit(m.name, m.value); note != "" {
				notes = append(notes, note)
			}
		case m.name == kwFormat && !slices.Contains(p.formats, unquote(m.value)):
			notes = append(notes, "Format: "+unquote(m.value)+".")
		default:
			var value jsontext.Value

			if value, err = p.children(m, pointer(ptr, m.name)); err != nil {
				return nil, err
			}

			name := m.name

			// Neither provider's strict mode takes oneOf; anyOf is the union keyword both take.
			if name == kwOneOf {
				name = kwAnyOf
			}

			kept = append(kept, member{name: name, value: value})
		}
	}

	if len(notes) > 0 {
		description, _ := lookup(kept, kwDescription)

		if text := unquote(description); text != "" {
			notes = append([]string{text}, notes...)
		}

		kept = put(kept, kwDescription, stringValue(strings.Join(notes, " ")))
	}

	return writeObject(kept), nil
}

// check fails on a node the provider refuses outright.
func (p policy) check(members []member, ptr string) error {
	for _, m := range members {
		if classify(m.name) == classOther {
			return unsupported(ptr, m.name)
		}
	}

	if keyword := draftForm(members); keyword != "" {
		return unsupported(ptr, keyword)
	}

	anyOf, oneOf := has(members, kwAnyOf), has(members, kwOneOf)

	if anyOf && oneOf {
		return fmt.Errorf("%w: %q", ErrOneOfWithAnyOf, ptr)
	}

	if p.noAnyOfSiblings && (anyOf || oneOf) && (has(members, kwType) || has(members, kwProperties)) {
		return fmt.Errorf("%w: %q", ErrAnyOfWithSiblings, ptr)
	}

	return nil
}

// children returns a member's value with every subschema it holds in wire form.
func (p policy) children(m member, ptr string) (jsontext.Value, error) {
	switch m.name {
	case kwProperties, kwDefs, kwDefinitions:
		return p.wireMap(m.value, ptr)
	case kwPrefixItems, kwAnyOf, kwOneOf, kwAllOf:
		return p.wireList(m.value, ptr)
	case kwItems, kwAdditionalProperties:
		return p.wire(m.value, ptr)
	default:
		return m.value, nil
	}
}

func (p policy) wireMap(v jsontext.Value, ptr string) (jsontext.Value, error) {
	members, err := readObject(v)
	if err != nil {
		return nil, fmt.Errorf("reading %q: %w", ptr, err)
	}

	for i, m := range members {
		if members[i].value, err = p.wire(m.value, pointer(ptr, m.name)); err != nil {
			return nil, err
		}
	}

	return writeObject(members), nil
}

func (p policy) wireList(v jsontext.Value, ptr string) (jsontext.Value, error) {
	values, err := readArray(v)
	if err != nil {
		return nil, fmt.Errorf("reading %q: %w", ptr, err)
	}

	for i, sub := range values {
		if values[i], err = p.wire(sub, pointer(ptr, strconv.Itoa(i))); err != nil {
			return nil, err
		}
	}

	return writeArray(values), nil
}

// limit says a removed limit in words, or returns "" for one that limits nothing.
func limit(keyword string, value jsontext.Value) string {
	n := string(value)

	switch keyword {
	case kwMinLength:
		if n == "0" {
			return ""
		}

		return "At least " + count(n, "character") + " long."
	case kwMaxLength:
		return "At most " + count(n, "character") + " long."
	case kwPattern:
		return "Matches the regular expression " + strconv.Quote(unquote(value)) + "."
	case kwDefault:
		compact := value.Clone()

		// The value came from a decoded document, so it compacts.
		_ = compact.Compact()

		return "Defaults to " + string(compact) + "."
	case kwMinimum:
		return "At least " + n + "."
	case kwMaximum:
		return "At most " + n + "."
	case kwExclusiveMinimum:
		return "Greater than " + n + "."
	case kwExclusiveMaximum:
		return "Less than " + n + "."
	case kwMultipleOf:
		return "A multiple of " + n + "."
	case kwMinItems:
		if n == "0" {
			return ""
		}

		return "At least " + count(n, "item") + "."
	case kwMinProperties:
		if n == "0" {
			return ""
		}

		return "At least " + properties(n) + "."
	case kwMaxProperties:
		return "At most " + properties(n) + "."
	case kwMaxItems:
		return "At most " + count(n, "item") + "."
	case kwUniqueItems:
		if value.Kind() == 't' {
			return "Items are unique."
		}
	}

	return ""
}

func count(n, noun string) string {
	if n == "1" {
		return n + " " + noun
	}

	return n + " " + noun + "s"
}

func properties(n string) string {
	if n == "1" {
		return "1 property"
	}

	return n + " properties"
}
