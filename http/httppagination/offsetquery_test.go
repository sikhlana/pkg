package httppagination_test

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httppagination"
	"go.saifmahmud.name/pkg/http/httpproblem"
)

func TestOffsetQueryResolveDefaults(t *testing.T) {
	page, err := httppagination.OffsetQuery{}.Resolve(20, 100)
	require.NoError(t, err)

	assert.Equal(t, httppagination.Page{Number: 1, Size: 20}, page)
	assert.Equal(t, 0, page.Offset())
}

func TestOffsetQueryResolveSentValues(t *testing.T) {
	page, err := httppagination.OffsetQuery{Page: new(3), PerPage: new(100)}.Resolve(20, 100)
	require.NoError(t, err)

	assert.Equal(t, httppagination.Page{Number: 3, Size: 100}, page)
}

func TestOffsetQueryValidTags(t *testing.T) {
	for _, q := range []httppagination.OffsetQuery{
		{},
		{Page: new(1), PerPage: new(1)},
		{Page: new(ceiling)},
	} {
		assert.NoError(t, validate(&q))
	}
}

func TestOffsetQueryValidation(t *testing.T) {
	tests := []struct {
		name  string
		query httppagination.OffsetQuery
		field string
		rule  string
		param string
	}{
		{name: "page 0", query: httppagination.OffsetQuery{Page: new(0)}, field: "page", rule: "gte", param: "1"},
		{
			name:  "negative page",
			query: httppagination.OffsetQuery{Page: new(-1)},
			field: "page",
			rule:  "gte",
			param: "1",
		},
		{
			name:  "per_page 0",
			query: httppagination.OffsetQuery{PerPage: new(0)},
			field: "per_page",
			rule:  "gte",
			param: "1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			field, rule, param := failure(t, validate(&tt.query))

			assert.Equal(t, tt.field, field)
			assert.Equal(t, tt.rule, rule)
			assert.Equal(t, tt.param, param)
		})
	}
}

func TestOffsetQueryPagePastTheCeiling(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("no int above 4294967295")
	}

	past := int64(math.MaxUint32) + 1
	q := httppagination.OffsetQuery{Page: new(int(past))}

	field, rule, param := failure(t, validate(&q))

	assert.Equal(t, "page", field)
	assert.Equal(t, "lte", rule)
	assert.Equal(t, "4294967295", param)
}

func TestOffsetQueryResolveAboveCap(t *testing.T) {
	_, err := httppagination.OffsetQuery{PerPage: new(500)}.Resolve(20, 100)

	require.ErrorIs(t, err, httppagination.ErrPerPageTooLarge)
	require.NotErrorIs(t, err, httppagination.ErrInvalidCursor)

	status, ok := errors.AsType[httpproblem.StatusCoder](err)
	require.True(t, ok)
	assert.Equal(t, http.StatusUnprocessableEntity, status.StatusCode())

	coder, ok := errors.AsType[httpproblem.Coder](err)
	require.True(t, ok)
	assert.Equal(t, "validation_failed", coder.Code())

	extender, ok := errors.AsType[httpproblem.Extender](err)
	require.True(t, ok)
	assert.Contains(t, extender.Extensions(), "errors")
}

func TestOffsetQueryAboveCapRendersLikeValidation(t *testing.T) {
	_, err := httppagination.OffsetQuery{PerPage: new(500)}.Resolve(20, 100)

	rec := render(t, err)

	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)

	p := decodeProblem(t, rec)

	assert.Equal(t, http.StatusUnprocessableEntity, p.Status)
	assert.Equal(t, "validation_failed", p.Code)
	assert.Equal(t, []fieldEntry{{Path: []string{"per_page"}, In: "query", Rule: "lte", Param: "100"}}, p.Errors)
	assert.JSONEq(t, `[{"path":["per_page"],"in":"query","rule":"lte","param":"100"}]`, rawErrors(t, rec))
}

func TestOffsetQueryAtCap(t *testing.T) {
	page, err := httppagination.OffsetQuery{PerPage: new(100)}.Resolve(20, 100)
	require.NoError(t, err)

	assert.Equal(t, 100, page.Size)
}
