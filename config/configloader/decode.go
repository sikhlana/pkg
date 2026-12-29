package configloader

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"

	"go.saifmahmud.name/pkg/config/configvalidator"
)

// decode decodes every layer into cfg, rejecting keys that match no field unless allowUnknown is set.
func (l *loader) decode(cfg any, allowUnknown bool) error {
	hooks := viper.DecodeHook(mapstructure.ComposeDecodeHookFunc(
		scrubbed(mapstructure.StringToTimeDurationHookFunc()),
		scalarToText,
		scrubbed(mapstructure.TextUnmarshallerHookFunc()),
		// After the text hook, so a type such as net.IP, a []byte that decodes itself from text, isn't split on commas.
		splitList,
	))

	unmarshal := l.v.UnmarshalExact

	if allowUnknown {
		unmarshal = l.v.Unmarshal
	}

	err := unmarshal(cfg, hooks)
	causes := decodeCauses(err)

	switch {
	case slices.ContainsFunc(causes, func(cause error) bool { return !keyCheck(cause) }):
		return fmt.Errorf("%w: %w", ErrUndecodableValue, err)
	case !allowUnknown && slices.ContainsFunc(causes, invalidKeys):
		// Keys below a section checkUnknownKeys leaves open, such as one in a type that contains itself.
		return fmt.Errorf("%w: %w", ErrUnknownKeys, err)
	default:
		return err
	}
}

// decodeCauses returns the cause of every failure mapstructure reports against a field in err, a decoding error.
func decodeCauses(err error) []error {
	switch e := err.(type) { //nolint:errorlint // Walks the tree by hand, to reach every DecodeError in a join.
	case nil:
		return nil
	case *mapstructure.DecodeError:
		// A DecodeError around others, such as a join of a struct's fields, is decided by them.
		if _, nested := errors.AsType[*mapstructure.DecodeError](e.Unwrap()); nested {
			return decodeCauses(e.Unwrap())
		}

		return []error{e.Unwrap()}
	case interface{ Unwrap() []error }:
		var causes []error

		for _, inner := range e.Unwrap() {
			causes = append(causes, decodeCauses(inner)...)
		}

		return causes
	default:
		return decodeCauses(errors.Unwrap(err))
	}
}

// keyCheck reports whether cause, a DecodeError's, is one of mapstructure's key checks, which name keys rather than a
// value: invalid keys or unset fields. mapstructure gives them no type of their own, only this text.
func keyCheck(cause error) bool {
	return invalidKeys(cause) || strings.HasPrefix(cause.Error(), "has unset fields: ")
}

// invalidKeys reports whether cause, a DecodeError's, is mapstructure's check for keys that match no field.
func invalidKeys(cause error) bool {
	return strings.HasPrefix(cause.Error(), "has invalid keys: ")
}

// scrubbed wraps hook so that on failure it names only the target type: parse errors often echo their input, in
// whole or in part, and config values include secrets.
func scrubbed(hook mapstructure.DecodeHookFunc) mapstructure.DecodeHookFuncValue {
	return func(from, to reflect.Value) (any, error) {
		out, err := mapstructure.DecodeHookExec(hook, from, to)
		if err != nil {
			return nil, fmt.Errorf("cannot parse value as %s", to.Type())
		}

		return out, nil
	}
}

// splitList turns a string headed for a slice into its comma-separated elements, each with the spaces around it
// trimmed, so "a, b" loads as a and b. An empty string is an empty slice. A slice of bytes is left alone, so weak
// decoding loads the string's bytes as they are: a key a platform injects from a file, say.
func splitList(from, to reflect.Type, data any) (any, error) {
	if from.Kind() != reflect.String || to.Kind() != reflect.Slice || to.Elem().Kind() == reflect.Uint8 {
		return data, nil
	}

	text := reflect.ValueOf(data).String()

	if text == "" {
		return []string{}, nil
	}

	elements := strings.Split(text, ",")

	for i, element := range elements {
		elements[i] = strings.TrimSpace(element)
	}

	return elements, nil
}

// scalarToText turns a number or boolean headed for a struct that decodes itself from text into its text form, so an
// unquoted 5 in a config file decodes as the text 5 does from the environment. A float's text has no exponent, since
// the JSON parser gives an integer as a float64 too, and an integer's text can't have one. A target of a numeric kind,
// such as slog.Level, already takes the number as it is.
func scalarToText(from, to reflect.Type, data any) (any, error) {
	if to.Kind() != reflect.Struct || !configvalidator.DecodesText(to) {
		return data, nil
	}

	v := reflect.ValueOf(data)

	switch from.Kind() { //nolint:exhaustive // Every other kind is left to the text hook or to decoding.
	case reflect.Bool:
		return strconv.FormatBool(v.Bool()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(v.Uint(), 10), nil
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(v.Float(), 'f', -1, from.Bits()), nil
	default:
		return data, nil
	}
}
