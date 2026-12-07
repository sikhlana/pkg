package faults_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/faults"
)

// faultError is a fault as a store module builds one: a code and a category, wrapping what it was built from.
type faultError struct {
	code     string
	category faults.Category
	err      error
}

func (f *faultError) Error() string {
	return "test fault " + f.code
}

func (f *faultError) Unwrap() error {
	return f.err
}

func (f *faultError) FaultCode() string {
	return f.code
}

func (f *faultError) Category() faults.Category {
	return f.category
}

var (
	_ faults.Categorizer = (*faultError)(nil)
	_ faults.FaultCoder  = (*faultError)(nil)
)

func TestCategoryOfAndCodeOf(t *testing.T) {
	t.Parallel()

	inner := &faultError{code: "23505", category: faults.Constraint}
	outer := &faultError{code: "40P01", category: faults.Contention, err: inner}

	tests := []struct {
		name         string
		err          error
		wantCategory faults.Category
		wantCode     string
		wantFound    bool
	}{
		{
			name:         "wrapped",
			err:          fmt.Errorf("inserting user: %w", inner),
			wantCategory: faults.Constraint,
			wantCode:     "23505",
			wantFound:    true,
		},
		{
			name:         "nested, the outer wins",
			err:          fmt.Errorf("committing: %w", outer),
			wantCategory: faults.Contention,
			wantCode:     "40P01",
			wantFound:    true,
		},
		{
			name:         "joined",
			err:          errors.Join(errors.New("closing rows"), inner),
			wantCategory: faults.Constraint,
			wantCode:     "23505",
			wantFound:    true,
		},
		{
			name:         "ordinary",
			err:          errors.New("calling billing"),
			wantCategory: faults.Unknown,
			wantCode:     "",
			wantFound:    false,
		},
		{
			name:         "nil",
			err:          nil,
			wantCategory: faults.Unknown,
			wantCode:     "",
			wantFound:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			category, found := faults.CategoryOf(tt.err)

			assert.Equal(t, tt.wantFound, found)
			assert.Equal(t, tt.wantCategory, category)

			code, found := faults.CodeOf(tt.err)

			assert.Equal(t, tt.wantFound, found)
			assert.Equal(t, tt.wantCode, code)
		})
	}
}
