// Package configvalidator checks a config struct with its validate tags and its own Validate methods, reporting every
// violation at once under the config key an operator would write, such as http.port, and never the value.
package configvalidator

import (
	"fmt"
	"iter"
	"reflect"
)

// Validate checks cfg's validate tags, then calls the outermost Validator in each branch, skipping fields tagged
// validate:"-", and returns every violation as an Errors of *Error keyed by config key, or nil. A Validator isn't
// called when a tag failed on or beneath it, or when its method may be promoted from a nil embedded pointer. A type
// that decodes itself from text (see DecodesText) is a single value, never searched inside. A map entry is keyed by its
// key's text form or underlying value. Violations never contain values; what a Validator returns is kept as it is,
// under its key.
//
// Validate returns ErrNilConfig when cfg is nil. It's safe for concurrent use.
func Validate[T any](cfg *T) error {
	if cfg == nil {
		return ErrNilConfig
	}

	return validate(reflect.ValueOf(cfg).Elem()).orNil()
}

// ValidateField validates field, which must point to a value beneath the one parent points to, and reports each
// violation under field's key within parent. It's how a Validate method checks one of its fields: for a messaging
// config whose amqp field fails on url, ValidateField(m, &m.AMQP) reports "amqp.url", and the walk adds the method's
// own key to make "messaging.amqp.url". field may sit beneath fields tagged validate:"-", and value and pointer
// receivers both work.
//
// A nil field returns ErrNilConfig, under the field's key when parent holds exactly one nil pointer of field's type,
// as it does when an optional section is missing. ValidateField panics when parent is nil or field isn't beneath it,
// since that's a bug in the calling method rather than a problem with the config.
func ValidateField[P, F any](parent *P, field *F) error {
	root := reflect.ValueOf(parent).Elem()

	if field == nil {
		if at, ok := findNil(root, reflect.TypeFor[*F]()); ok {
			return Errors{newError(at, ErrNilConfig)}
		}

		return ErrNilConfig
	}

	target := reflect.ValueOf(field)

	at, ok := findField(root, nil, target)

	if !ok {
		panic(fmt.Sprintf("configvalidator: ValidateField: %T isn't a field beneath %T", field, parent))
	}

	return at.prefix(validate(target.Elem())).orNil()
}

// UnderKey returns the problems in err, which a caller found in a part of a config it checked on its own, each under the
// key path gives, one segment at a time, followed by the key err names itself: for a section whose check reports
// "client.addrs", UnderKey(err, "lock", "redis") reports "lock.redis.client.addrs". It reads err as [Validate] reads
// what a [Validator] returns: an error that carries no key, or that wraps one that does, is reported whole under path,
// and still matches what it did. UnderKey returns an [Errors], or nil when err holds no problem, and never modifies err.
func UnderKey(err error, path ...string) error {
	return entryPath(path).prefix(err).orNil()
}

// validate runs both passes over root and returns every violation, keyed beneath root.
func validate(root reflect.Value) Errors {
	var w walker

	for _, violation := range checkTags(root) {
		w.failed = append(w.failed, violation.at)
		w.violations = append(w.violations, violation)
	}

	w.visit(root, nil)

	return w.violations
}

// findField returns the path of the value target points to, which must sit beneath v, whose path is at. v itself is
// never a match, so a parent can't be its own field.
func findField(v reflect.Value, at path, target reflect.Value) (path, bool) {
	for childAt, child := range children(v, at, target.Type().Elem()) {
		if isAt(child, target) {
			return childAt, true
		}

		if found, ok := findField(child, childAt, target); ok {
			return found, true
		}
	}

	return nil, false
}

// findNil returns the path of the one nil pointer of type t beneath v, and false when there's none or more than one.
func findNil(v reflect.Value, t reflect.Type) (path, bool) {
	var (
		found path
		count int
		find  func(reflect.Value, path)
	)

	find = func(v reflect.Value, at path) {
		for childAt, child := range children(v, at, t) {
			if child.Type() == t && child.IsNil() {
				found = childAt
				count++
			}

			find(child, childAt)
		}
	}

	find(v, nil)

	return found, count == 1
}

// children yields the values directly beneath v whose addresses can be taken through v, with their paths: what a
// non-nil pointer or interface holds, a struct's exported and embedded fields, and the elements of a slice, array or
// map that could be or hold a value of type want.
func children(v reflect.Value, at path, want reflect.Type) iter.Seq2[path, reflect.Value] {
	switch v.Kind() { //nolint:exhaustive // Only these kinds hold values beneath them.
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			return pointee(v, at)
		}
	case reflect.Struct:
		return fields(v, at)
	case reflect.Slice, reflect.Array:
		if holds(v.Type().Elem(), want) {
			return elements(v, at)
		}
	case reflect.Map:
		if holds(v.Type().Elem(), want) {
			return values(v, at)
		}
	}

	return func(func(path, reflect.Value) bool) {}
}

// pointee yields what pointer or interface v holds, at v's own path.
func pointee(v reflect.Value, at path) iter.Seq2[path, reflect.Value] {
	return func(yield func(path, reflect.Value) bool) {
		yield(at, v.Elem())
	}
}

// fields yields struct v's exported and embedded fields.
func fields(v reflect.Value, at path) iter.Seq2[path, reflect.Value] {
	return func(yield func(path, reflect.Value) bool) {
		for f, field := range v.Fields() {
			if reachable(f) && !yield(at.child(fieldSegment(f)), field) {
				return
			}
		}
	}
}

// elements yields slice or array v's elements.
func elements(v reflect.Value, at path) iter.Seq2[path, reflect.Value] {
	return func(yield func(path, reflect.Value) bool) {
		for i := range v.Len() {
			if !yield(at.child(segment{kind: indexKind, index: i}), v.Index(i)) {
				return
			}
		}
	}
}

// values yields map v's values, which aren't addressable themselves but may hold pointers to values that are.
func values(v reflect.Value, at path) iter.Seq2[path, reflect.Value] {
	return func(yield func(path, reflect.Value) bool) {
		for k, value := range v.Seq2() {
			if !yield(at.child(segment{kind: entryKind, name: EntryName(k)}), value) {
				return
			}
		}
	}
}

// holds reports whether a value of type t could be, or hold, a value of type want: it is want, or a kind that holds
// other values. A slice of bytes or strings is then passed over without looking at each element.
func holds(t, want reflect.Type) bool {
	return t == want || containerKind(t.Kind())
}

// containerKind reports whether a value of kind k can hold other values.
func containerKind(k reflect.Kind) bool {
	switch k { //nolint:exhaustive // Every other kind is a single value.
	case reflect.Interface, reflect.Pointer, reflect.Struct, reflect.Slice, reflect.Array, reflect.Map:
		return true
	default:
		return false
	}
}

// isAt reports whether v is the value target points to.
func isAt(v, target reflect.Value) bool {
	return v.CanAddr() && v.Type() == target.Type().Elem() && v.Addr().UnsafePointer() == target.UnsafePointer()
}
