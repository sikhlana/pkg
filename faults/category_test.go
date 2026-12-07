package faults_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/faults"
)

func TestCategory(t *testing.T) {
	t.Parallel()

	tests := []struct {
		category  faults.Category
		name      string
		transient bool
	}{
		{category: faults.Unknown, name: "unknown", transient: false},
		{category: faults.Contention, name: "contention", transient: true},
		{category: faults.Capacity, name: "capacity", transient: true},
		{category: faults.Unavailable, name: "unavailable", transient: true},
		{category: faults.Timeout, name: "timeout", transient: true},
		{category: faults.Constraint, name: "constraint", transient: false},
		{category: faults.Input, name: "input", transient: false},
		{category: faults.Missing, name: "missing", transient: false},
		{category: faults.Denied, name: "denied", transient: false},
		{category: faults.Category(99), name: "unknown", transient: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.name, tt.category.String())
			assert.Equal(t, tt.transient, tt.category.Transient())
		})
	}
}

func TestCategoryZeroValue(t *testing.T) {
	t.Parallel()

	var c faults.Category

	assert.Equal(t, faults.Unknown, c)
	assert.False(t, c.Transient())
	assert.Equal(t, "unknown", c.String())
}
