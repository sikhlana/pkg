package httpvalidation

import "context"

// Set runs the built-in struct validator, then each plugged-in validator in the order given, and returns the first
// failure without running the validators after it. It's safe for concurrent use.
type Set struct {
	validators []Validator
}

// NewSet returns a Set whose struct validator runs the given rules, followed by validators, leaving out a nil
// validator or a nil pointer behind one. It fails as NewStructValidator does.
func NewSet(rules []Rule, validators ...Validator) (*Set, error) {
	sv, err := NewStructValidator(rules...)
	if err != nil {
		return nil, err
	}

	s := &Set{validators: []Validator{sv}}

	for _, v := range validators {
		if !isNil(v) {
			s.validators = append(s.validators, v)
		}
	}

	return s, nil
}

// Validate runs each validator over v in turn, handing it ctx, and returns the first error, an *Error or a
// validator's own fault as it was returned.
func (s *Set) Validate(ctx context.Context, v any) error {
	for _, validator := range s.validators {
		if err := validator.Validate(ctx, v); err != nil {
			return err
		}
	}

	return nil
}
