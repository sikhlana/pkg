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
// [*Error], is returned as it was, even beside another's failure. Otherwise the failures' entries merge into one
// [*Error], sorted by path segment by segment, then by rule, in and param. Entries without a path come first, a path
// comes before the longer paths it begins, and at one position an index comes before a name, indices in numeric order
// and names by their bytes.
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
			slices.CompareFunc(a.Path, b.Path, compareSegments),
			strings.Compare(a.Rule, b.Rule),
			strings.Compare(a.In, b.In),
			strings.Compare(a.Param, b.Param),
		)
	})

	return &Error{Fields: fields}
}
