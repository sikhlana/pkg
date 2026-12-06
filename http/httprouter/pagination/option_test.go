package pagination_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"go.saifmahmud.name/pkg/http/httppagination"

	"go.saifmahmud.name/pkg/http/httprouter/pagination"
)

// orderResponse is an order as a response lists it.
type orderResponse struct {
	Ref string `json:"ref"`
}

// toResponse returns o as a response lists it.
func toResponse(o order) orderResponse {
	return orderResponse{Ref: "o-" + strconv.Itoa(o.ID)}
}

// list is a page-level body.
type list struct {
	Orders []order `json:"orders"`
	Count  int     `json:"count"`
}

// toList returns rows as a page-level body.
func toList(rows []order) list {
	return list{Orders: rows, Count: len(rows)}
}

func TestBodyWithoutOptionIsTheRows(t *testing.T) {
	rows := orders(1, 3)

	assert.Equal(t, rows, pagination.BodyOf(rows))
}

func TestBodyBuildsFromThePage(t *testing.T) {
	rows := orders(1, 2)

	assert.Equal(t, list{Orders: rows, Count: 2}, pagination.BodyOf(rows, pagination.Body(toList)))
}

func TestMapKeepsOrderAndType(t *testing.T) {
	got := pagination.BodyOf(orders(3, 5), pagination.Map(toResponse))

	assert.Equal(t, []orderResponse{{Ref: "o-3"}, {Ref: "o-4"}, {Ref: "o-5"}}, got)
}

func TestMapOnAnEmptyPageEncodesAsAnEmptyList(t *testing.T) {
	for name, items := range map[string][]order{"empty": {}, "nil": nil} {
		t.Run(name, func(t *testing.T) {
			b, err := json.Marshal(pagination.BodyOf(items, pagination.Map(toResponse)))
			require.NoError(t, err)

			assert.JSONEq(t, "[]", string(b))
		})
	}
}

func TestLastOptionApplies(t *testing.T) {
	rows := orders(1, 2)

	assert.Equal(t, toList(rows), pagination.BodyOf(rows, pagination.Map(toResponse), pagination.Body(toList)))
}

// toListValue returns rows as a proto list of their ids.
func toListValue(rows []order) *structpb.ListValue {
	values := make([]*structpb.Value, len(rows))

	for i, o := range rows {
		values[i] = structpb.NewNumberValue(float64(o.ID))
	}

	return &structpb.ListValue{Values: values}
}

func TestBodyNegotiatesProtobuf(t *testing.T) {
	list := func(_ context.Context, page httppagination.Page) ([]order, error) {
		return orders(page.Offset()+1, page.Offset()+page.FetchSize()), nil
	}

	e := router(t, func(c *echo.Context) error {
		var req offsetRequest

		if err := bindValid(c, &req); err != nil {
			return err
		}

		return pagination.Simple(c, offsetPages(), req.OffsetQuery, list, pagination.Body(toListValue))
	})

	w := get(t, e, "/orders?per_page=3", "application/x-protobuf")

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "application/x-protobuf", w.Header().Get(echo.HeaderContentType))

	var got structpb.ListValue

	require.NoError(t, proto.Unmarshal(w.Body.Bytes(), &got))
	assert.True(t, proto.Equal(toListValue(orders(1, 3)), &got), "got %v", got.AsSlice())
}
