package httpvalidation_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpvalidation"
)

var (
	_ json.Marshaler   = httpvalidation.Segment{}
	_ json.Unmarshaler = (*httpvalidation.Segment)(nil)
)

func TestPathRoundTrip(t *testing.T) {
	entry := httpvalidation.FieldError{Path: path("items", 1, "qty"), In: "body", Rule: "gte", Param: "1"}

	b, err := json.Marshal(entry)

	require.NoError(t, err)
	assert.JSONEq(t, `{"path":["items",1,"qty"],"in":"body","rule":"gte","param":"1"}`, string(b))

	var got httpvalidation.FieldError

	require.NoError(t, json.Unmarshal(b, &got))
	assert.Equal(t, entry, got)

	index, isIndex := got.Path[1].Index()

	assert.True(t, isIndex)
	assert.Equal(t, 1, index)

	for _, i := range []int{0, 2} {
		_, isName := got.Path[i].Name()

		assert.True(t, isName, "segment %d is a name", i)
	}
}

func TestPathRoundTripKeepsKinds(t *testing.T) {
	var got httpvalidation.Path

	require.NoError(t, json.Unmarshal([]byte(`["7", 7, ""]`), &got))
	assert.Equal(t, httpvalidation.Path{
		httpvalidation.NameSegment("7"), httpvalidation.IndexSegment(7), httpvalidation.NameSegment(""),
	}, got)
}

func TestPathRefusesOtherKinds(t *testing.T) {
	for _, segment := range []string{`true`, `-1`, `1.5`, `1e2`, `null`, `{}`, `[]`} {
		t.Run(segment, func(t *testing.T) {
			var got httpvalidation.FieldError

			err := json.Unmarshal([]byte(`{"path":["items",`+segment+`],"in":"body","rule":"gte"}`), &got)

			require.ErrorIs(t, err, httpvalidation.ErrInvalidPath)
			assert.Contains(t, err.Error(), segment)
		})
	}
}

func TestPathLeftOutWhenEmpty(t *testing.T) {
	for name, p := range map[string]httpvalidation.Path{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			b, err := json.Marshal(httpvalidation.FieldError{Path: p, In: "body", Rule: "dates"})

			require.NoError(t, err)
			assert.JSONEq(t, `{"in":"body","rule":"dates"}`, string(b))
		})
	}
}

func TestPathString(t *testing.T) {
	assert.Equal(t, "items.1.qty", path("items", 1, "qty").String())
	assert.Equal(t, "labels.app.kubernetes.io/name", path("labels", "app.kubernetes.io/name").String())
	assert.Empty(t, httpvalidation.Path(nil).String())
}

func TestSegment(t *testing.T) {
	name := httpvalidation.NameSegment("qty")

	n, isName := name.Name()
	i, isIndex := name.Index()

	assert.Equal(t, "qty", n)
	assert.True(t, isName)
	assert.Zero(t, i)
	assert.False(t, isIndex)
	assert.Equal(t, "qty", name.String())

	index := httpvalidation.IndexSegment(3)

	n, isName = index.Name()
	i, isIndex = index.Index()

	assert.Empty(t, n)
	assert.False(t, isName)
	assert.Equal(t, 3, i)
	assert.True(t, isIndex)
	assert.Equal(t, "3", index.String())
}

func TestIndexSegmentNegative(t *testing.T) {
	assert.PanicsWithValue(t, "httpvalidation: IndexSegment: negative index -1", func() {
		httpvalidation.IndexSegment(-1)
	})
}

func TestParsePath(t *testing.T) {
	for text, want := range map[string]httpvalidation.Path{
		"items.0.qty":                    path("items", 0, "qty"),
		"items[0].qty":                   path("items", 0, "qty"),
		"items[0][1]":                    path("items", 0, 1),
		"[0].qty":                        path(0, "qty"),
		"codes.007":                      path("codes", "007"),
		"codes.0":                        path("codes", 0),
		"codes.+1":                       path("codes", "+1"),
		"codes.99999999999999999999":     path("codes", "99999999999999999999"),
		"labels[app.kubernetes.io/name]": path("labels", "app.kubernetes.io/name"),
		"labels[007]":                    path("labels", "007"),
		"items.*.qty":                    path("items", "*", "qty"),
		"items[*].qty":                   path("items", "*", "qty"),
		"name":                           path("name"),
	} {
		t.Run(text, func(t *testing.T) {
			got, err := httpvalidation.ParsePath(text)

			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

func TestParsePathMalformed(t *testing.T) {
	for _, text := range []string{
		"", "items..qty", "items.", ".items", "items[0.qty", "items]0", "items[]", "items.[0]", "items[0]qty",
		"items[a[b]", "]",
	} {
		t.Run(text, func(t *testing.T) {
			got, err := httpvalidation.ParsePath(text)

			require.ErrorIs(t, err, httpvalidation.ErrInvalidPath)
			assert.Contains(t, err.Error(), `"`+text+`"`)
			assert.Nil(t, got)
		})
	}
}
