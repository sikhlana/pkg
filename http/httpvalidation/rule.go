package httpvalidation

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/go-playground/validator/v10"
	"go.uber.org/fx"
)

// reservedTags are the tags go-playground needs for its own operation and panics on when registered, including the
// UTF-8 forms of the comma and the pipe.
var reservedTags = map[string]struct{}{
	"required":      {},
	"omitempty":     {},
	"omitzero":      {},
	"omitnil":       {},
	"dive":          {},
	"keys":          {},
	"endkeys":       {},
	"structonly":    {},
	"nostructlevel": {},
	"isdefault":     {},
	"-":             {},
	"0x2C":          {},
	"0x7C":          {},
}

// reservedTagChars are the characters go-playground panics on in a registered tag.
const reservedTagChars = ".[],|=+()`~!@#$%^&*\\\"/?<>{}"

// aliasPrefix starts the tag a field rule's check is registered under a second time, for the rule's own tag to be an
// alias of.
const aliasPrefix = "httpvalidation:"

// Rule is a custom check the built-in struct validator runs: a field rule for a validate tag, or a struct rule for a
// type. Only FieldRule and StructRule make one.
type Rule interface {
	register(v *validator.Validate, seen *seenRules) error
}

// seenRules records the tags and types registered so far, so a second rule for either fails rather than replacing
// the first.
type seenRules struct {
	tags  map[string]struct{}
	types map[reflect.Type]struct{}
}

// fieldRule is a check registered for a validate tag.
type fieldRule struct {
	tag string
	fn  validator.FuncCtx
}

// FieldRule returns a rule running fn on every field tagged with tag, handing it the context validation was given.
// fn isn't called for a nil pointer field, which fails with tag, as it does with a built-in tag: add omitnil or
// omitempty before tag where the field is optional. Reusing a built-in tag, such as email, replaces it for every
// struct in the app. NewStructValidator fails with ErrInvalidRule for an empty or reserved tag, a tag containing a
// character go-playground reserves, or a nil fn.
func FieldRule(tag string, fn validator.FuncCtx) Rule {
	return fieldRule{tag: tag, fn: fn}
}

func (r fieldRule) register(v *validator.Validate, seen *seenRules) error {
	if !validTag(r.tag) || r.fn == nil {
		return fmt.Errorf("%w: %q", ErrInvalidRule, r.tag)
	}

	if _, ok := seen.tags[r.tag]; ok {
		return fmt.Errorf("%w: %q", ErrDuplicateRule, r.tag)
	}

	seen.tags[r.tag] = struct{}{}

	if err := v.RegisterValidationCtx(r.tag, r.fn); err != nil {
		return err
	}

	// go-playground reads a tag it has an alias for, such as country_code, as the tags the alias stands for, without
	// looking for a check registered under it, and has no way to remove one. An alias of the rule's own replaces it;
	// it's set for every tag, since go-playground doesn't say which it has aliases for.
	v.RegisterAlias(r.tag, aliasPrefix+r.tag)

	return v.RegisterValidationCtx(aliasPrefix+r.tag, r.fn)
}

// validTag reports whether go-playground accepts tag for a custom rule.
func validTag(tag string) bool {
	if tag == "" || strings.ContainsAny(tag, reservedTagChars) {
		return false
	}

	_, reserved := reservedTags[tag]

	return !reserved
}

// structRule is a check registered for a struct type.
type structRule struct {
	typ reflect.Type
	fn  validator.StructLevelFuncCtx
}

// StructRule returns a rule running fn on every value of typ's type, handing it the context validation was given.
// typ is only used for its type: a pointer stands for its element type, and a nil pointer works. fn reports
// failures through validator.StructLevel's ReportError, whose field name is used as given; a report without one is
// an entry without a field. NewStructValidator fails with ErrInvalidRule for a nil typ or fn.
func StructRule(typ any, fn validator.StructLevelFuncCtx) Rule {
	t := reflect.TypeOf(typ)

	if t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	return structRule{typ: t, fn: fn}
}

func (r structRule) register(v *validator.Validate, seen *seenRules) error {
	if r.typ == nil || r.fn == nil {
		return fmt.Errorf("%w: %v", ErrInvalidRule, r.typ)
	}

	if _, ok := seen.types[r.typ]; ok {
		return fmt.Errorf("%w: %v", ErrDuplicateRule, r.typ)
	}

	seen.types[r.typ] = struct{}{}

	// A zero value of the type rather than the value given, since go-playground dereferences a pointer and would
	// panic on a nil one.
	v.RegisterStructValidationCtx(r.fn, reflect.New(r.typ).Elem().Interface())

	return nil
}

// RuleGroup is the fx group tag rules are plugged in through. httprouter collects it, so a rule in it reaches every
// router in the app. ProvideRule registers into it.
const RuleGroup = `group:"httpvalidation:rule"`

// ProvideRule plugs the rule constructor builds from the graph into RuleGroup. constructor can take any parameters fx
// can supply, and returns a Rule, optionally followed by an error. A constructor that returns a nil Rule plugs in
// nothing.
func ProvideRule(constructor any) fx.Option {
	return fx.Provide(fx.Annotate(constructor, fx.As(new(Rule)), fx.ResultTags(RuleGroup)))
}
