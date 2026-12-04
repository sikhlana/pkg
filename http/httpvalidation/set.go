package httpvalidation

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
)

// Set runs every validator that supports a value and merges their failures into one, so the result never depends on
// the order the validators were given in. It's safe for concurrent use.
type Set struct {
	validators []Validator
}

// NewSet returns a Set of validators, leaving out a nil validator or a nil pointer behind one. A Set without
// validators passes every value; list the StructValidator to check validate tags.
func NewSet(validators ...Validator) *Set {
	s := &Set{}

	for _, v := range validators {
		if !isNil(v) {
			s.validators = append(s.validators, v)
		}
	}

	return s
}

// Supports reports true: a Set takes any value and runs the validators that support it.
func (s *Set) Supports(any) bool {
	return true
}

// Validate runs every validator that supports v, handing it ctx. A validator's own fault, any error that isn't an
// *Error, is returned as it was, even beside another's failure. Otherwise the failures' entries merge into one *Error,
// sorted by field path, entries without a field first, then by rule, in, param and message.
func (s *Set) Validate(ctx context.Context, v any) error {
	var fields []FieldError

	for _, validator := range s.validators {
		if !validator.Supports(v) {
			continue
		}

		err := validator.Validate(ctx, v)
		if err == nil {
			continue
		}

		verr, ok := errors.AsType[*Error](err)

		if !ok {
			return err
		}

		fields = append(fields, verr.Fields...)
	}

	if len(fields) == 0 {
		return nil
	}

	slices.SortStableFunc(fields, func(a, b FieldError) int {
		return cmp.Or(
			strings.Compare(a.Field, b.Field),
			strings.Compare(a.Rule, b.Rule),
			strings.Compare(a.In, b.In),
			strings.Compare(a.Param, b.Param),
			strings.Compare(a.Message, b.Message),
		)
	})

	return &Error{Fields: fields}
}
