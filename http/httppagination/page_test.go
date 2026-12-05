package httppagination_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/http/httppagination"
)

// ceiling is the highest page: 4294967295, or the largest int on a 32-bit platform.
const ceiling = min(math.MaxUint32, math.MaxInt)

func TestPageOffset(t *testing.T) {
	// The ceiling's offset at 15 a page fits an int64, not a 32-bit int, where it saturates.
	ceilingOffset := int64(ceiling-1) * 15
	saturated := int(min(ceilingOffset, int64(math.MaxInt)))

	tests := []struct {
		name string
		page httppagination.Page
		want int
	}{
		{name: "first page", page: httppagination.Page{Number: 1, Size: 20}, want: 0},
		{name: "middle page", page: httppagination.Page{Number: 3, Size: 15}, want: 30},
		{name: "ceiling", page: httppagination.Page{Number: ceiling, Size: 15}, want: saturated},
		{name: "past the ceiling", page: httppagination.Page{Number: math.MaxInt, Size: 15}, want: saturated},
		{name: "overflow", page: httppagination.Page{Number: ceiling, Size: math.MaxInt}, want: math.MaxInt},
		{name: "below 1", page: httppagination.Page{Number: 0, Size: 15}, want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.page.Offset())
		})
	}
}

func TestPageLimitAndFetchSize(t *testing.T) {
	p := httppagination.Page{Number: 2, Size: 20}

	assert.Equal(t, 20, p.Limit())
	assert.Equal(t, 21, p.FetchSize())
}
