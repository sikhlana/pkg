package httpnegotiation

import (
	"fmt"
	"io"
	"reflect"
	"strings"
)

// textBodyField returns the field the text binder fills for a mediaType body bound into target, reporting false
// when mediaType isn't text/* or target has no body field.
func textBodyField(mediaType string, target any) (reflect.Value, bool) {
	if !strings.HasPrefix(mediaType, "text/") {
		return reflect.Value{}, false
	}

	return bodyField(target)
}

// bodyField returns the settable field of the struct target points to that's tagged body and is a string, a []byte
// or an io.ReadCloser, reporting false when there's none.
func bodyField(target any) (reflect.Value, bool) {
	rv := reflect.ValueOf(target)

	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, false
	}

	s := rv.Elem()

	for i := range s.NumField() {
		if _, ok := s.Type().Field(i).Tag.Lookup("body"); !ok {
			continue
		}

		field := s.Field(i)

		if field.CanSet() && textField(field.Type()) {
			return field, true
		}
	}

	return reflect.Value{}, false
}

// textField reports whether a body field of type t can take a text body.
func textField(t reflect.Type) bool {
	return t == reflect.TypeFor[io.ReadCloser]() ||
		t.Kind() == reflect.String ||
		t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8
}

// bindText fills field, which bodyField returned, from body. An io.ReadCloser field takes body itself, unread.
func bindText(body io.ReadCloser, field reflect.Value) error {
	if field.Type() == reflect.TypeFor[io.ReadCloser]() {
		field.Set(reflect.ValueOf(body))

		return nil
	}

	b, err := io.ReadAll(body)
	if err != nil {
		return bodyError(fmt.Errorf("reading text body: %w", err))
	}

	if field.Kind() == reflect.String {
		field.SetString(string(b))
	} else {
		field.SetBytes(b)
	}

	return nil
}
