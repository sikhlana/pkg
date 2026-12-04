package httpnegotiation

import (
	"errors"
	"io"
	"reflect"
)

// Text is the codec for text/* bodies, at order 100. It decodes only: it copies a body into the target's field tagged
// body, a string, a []byte or an io.ReadCloser streaming the body, and declines a target without one. It's never
// offered for a response. Module plugs it in.
type Text struct{}

// MediaTypes returns text/*.
func (Text) MediaTypes() []string {
	return []string{"text/*"}
}

// ContentType returns the empty string: Text only decodes.
func (Text) ContentType() string {
	return ""
}

// Order returns 100.
func (Text) Order() int {
	return 100
}

// CanDecode reports whether target points to a struct with a settable field tagged body that's a string, a []byte or
// an io.ReadCloser.
func (Text) CanDecode(target any) bool {
	_, ok := bodyField(target)

	return ok
}

// CanEncode reports false: Text only decodes.
func (Text) CanEncode(any) bool {
	return false
}

// Decode fills target's body field from r. An io.ReadCloser field takes r itself, unread, wrapped to close as a no-op
// when r isn't an io.ReadCloser.
func (Text) Decode(r io.Reader, target any) error {
	field, ok := bodyField(target)

	if !ok {
		return ErrUnsupportedMediaType
	}

	if field.Type() == reflect.TypeFor[io.ReadCloser]() {
		rc, isCloser := r.(io.ReadCloser)

		if !isCloser {
			rc = io.NopCloser(r)
		}

		field.Set(reflect.ValueOf(rc))

		return nil
	}

	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}

	if field.Kind() == reflect.String {
		field.SetString(string(b))
	} else {
		field.SetBytes(b)
	}

	return nil
}

// Encode fails with errors.ErrUnsupported: Text only decodes.
func (Text) Encode(io.Writer, any) error {
	return errors.ErrUnsupported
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
