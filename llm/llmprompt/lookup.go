package llmprompt

import (
	"errors"
	"fmt"
	"reflect"
)

// index is text/template's own index, but fails on a map key that isn't there, as reading it as a
// field does. The builtin gives the zero value instead, which renders as <no value>, as nothing, or
// as a 0 nobody set.
func index(item reflect.Value, keys ...reflect.Value) (reflect.Value, error) {
	if !item.IsValid() || item.Kind() == reflect.Interface && item.IsNil() {
		return reflect.Value{}, errors.New("index of untyped nil")
	}

	for _, key := range keys {
		held := follow(item)

		if !held.IsValid() {
			return reflect.Value{}, errors.New("index of nil pointer")
		}

		var err error

		switch held.Kind() { //nolint:exhaustive // Nothing else can be indexed.
		case reflect.Map:
			if item, err = entry(held, key); err == nil && !item.IsValid() {
				err = fmt.Errorf("map has no entry for key %#v", key)
			}
		case reflect.Slice, reflect.Array, reflect.String:
			item, err = element(held, key)
		default:
			err = fmt.Errorf("can't index item of type %s", held.Type())
		}

		if err != nil {
			return reflect.Value{}, err
		}
	}

	return item, nil
}

// dig reads a key that may be missing: {{dig "site" "name" "unknown" .}} is what . holds under site,
// then name, or the default before the map when either isn't there or holds nil. sprig's dig takes
// its arguments in the same order, but only a map[string]any.
func dig(args ...reflect.Value) (reflect.Value, error) {
	const fewest = 3

	if len(args) < fewest {
		return reflect.Value{}, fmt.Errorf("dig wants at least %d arguments, a key, a default and a map: got %d",
			fewest, len(args))
	}

	keys, fallback, item := args[:len(args)-2], args[len(args)-2], args[len(args)-1]

	for _, key := range keys {
		held := follow(item)

		if !held.IsValid() {
			return fallback, nil
		}

		if held.Kind() != reflect.Map {
			return reflect.Value{}, fmt.Errorf("can't read a key from a value of type %s", held.Type())
		}

		var err error

		if item, err = entry(held, key); err != nil {
			return reflect.Value{}, err
		}
	}

	if !follow(item).IsValid() {
		return fallback, nil
	}

	return item, nil
}

// follow returns what v points to or holds, through every pointer and interface, or the zero Value
// when that's nil.
func follow(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		v = v.Elem()
	}

	return v
}

// entry returns what m holds under key, or the zero Value when it holds nothing there. An integer
// key fits a map keyed by any integer type, as in text/template.
func entry(m, key reflect.Value) (reflect.Value, error) {
	key, want := follow(key), m.Type().Key()

	switch {
	case !key.IsValid():
		return reflect.Value{}, fmt.Errorf("value is nil; should be of type %s", want)
	case key.Type().AssignableTo(want):
	case isInteger(key.Kind()) && isInteger(want.Kind()):
		key = key.Convert(want)
	default:
		return reflect.Value{}, fmt.Errorf("value has type %s; should be %s", key.Type(), want)
	}

	return m.MapIndex(key), nil
}

// element returns the element of list, a slice, an array or a string, at the integer at.
func element(list, at reflect.Value) (reflect.Value, error) {
	at = follow(at)

	if !at.IsValid() {
		return reflect.Value{}, errors.New("cannot index slice/array with nil")
	}

	var i int64

	switch {
	case at.CanInt():
		i = at.Int()
	case at.CanUint():
		i = int64(at.Uint()) //nolint:gosec // One too large turns negative, which is out of range too.
	default:
		return reflect.Value{}, fmt.Errorf("cannot index slice/array with type %s", at.Type())
	}

	if i < 0 || i >= int64(list.Len()) {
		return reflect.Value{}, fmt.Errorf("index out of range: %d", i)
	}

	return list.Index(int(i)), nil
}

func isInteger(k reflect.Kind) bool {
	return k >= reflect.Int && k <= reflect.Uintptr
}
