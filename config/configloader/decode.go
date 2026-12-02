package configloader

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"

	"github.com/sikhlana/pkg/config/configvalidator"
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

	if allowUnknown {
		return l.v.Unmarshal(cfg, hooks)
	}

	return l.v.UnmarshalExact(cfg, hooks)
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
// unquoted 5 in a config file decodes as the text 5 does from the environment. A target of a numeric kind, such as
// slog.Level, already takes the number as it is.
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
		return strconv.FormatFloat(v.Float(), 'g', -1, from.Bits()), nil
	default:
		return data, nil
	}
}
