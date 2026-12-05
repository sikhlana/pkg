package pagination_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/http/httprouter/pagination"
)

func TestPagesCheck(t *testing.T) {
	tests := []struct {
		name  string
		pages pagination.Pages
		want  string
	}{
		{
			name:  "default below 1",
			pages: pagination.Pages{MaxSize: 100},
			want:  "pagination: Offset: default page size 0 below 1",
		},
		{
			name:  "max below default",
			pages: pagination.Pages{DefaultSize: 50, MaxSize: 20},
			want:  "pagination: Offset: max page size 20 below default page size 50",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.PanicsWithValue(t, tt.want, func() { tt.pages.Check("Offset") })
		})
	}
}

func TestPagesCheckPassesUsableSizes(t *testing.T) {
	assert.NotPanics(t, func() { pagination.Pages{DefaultSize: 20, MaxSize: 20}.Check("Simple") })
}
