package httpproblem_test

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/sikhlana/pkg/http/httpproblem"
)

// extractorsParams collects the extractor group, as httprouter's ProviderParams does.
type extractorsParams struct {
	fx.In

	Extractors []httpproblem.Extractor `group:"httpproblem:extractor"`
}

func TestExtractorNothingToAdd(t *testing.T) {
	empty := func(context.Context) map[string]any { return nil }

	with := httptest.NewRecorder()
	without := httptest.NewRecorder()

	httpproblem.NewWriter(empty).WriteError(with, request(t, "/orders"), errBase)
	httpproblem.NewWriter().WriteError(without, request(t, "/orders"), errBase)

	assert.Equal(t, without.Body.String(), with.Body.String())
}

func TestExtractorNilLeftOut(t *testing.T) {
	rec := httptest.NewRecorder()

	httpproblem.NewWriter(nil, traceExtractor).WriteError(rec, request(t, "/"), errBase)

	assert.Equal(t, "from-extractor", decode(t, rec.Body.Bytes())["trace_id"])
}

func TestProvideExtractor(t *testing.T) {
	var got []httpproblem.Extractor

	app := fxtest.New(t,
		fx.Supply("eu"),
		httpproblem.ProvideExtractor(func(region string) httpproblem.Extractor {
			return func(context.Context) map[string]any { return map[string]any{"region": region} }
		}),
		fx.Invoke(func(p extractorsParams) { got = p.Extractors }),
	)

	app.RequireStart().RequireStop()

	require.Len(t, got, 1)

	rec := httptest.NewRecorder()

	httpproblem.NewWriter(got...).WriteError(rec, request(t, "/"), errBase)

	assert.Equal(t, "eu", decode(t, rec.Body.Bytes())["region"])
}
