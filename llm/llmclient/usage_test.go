package llmclient_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"go.saifmahmud.name/pkg/llm/llmclient"
)

// telemetryRecorder is an in-memory tracer and meter provider.
type telemetryRecorder struct {
	spans  *tracetest.SpanRecorder
	reader *sdkmetric.ManualReader
	tp     *sdktrace.TracerProvider
	mp     *sdkmetric.MeterProvider
}

func newTelemetryRecorder() telemetryRecorder {
	spans := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()

	return telemetryRecorder{
		spans:  spans,
		reader: reader,
		tp:     sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)),
		mp:     sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
	}
}

// histograms returns every histogram data point collected so far, by metric name.
func (r telemetryRecorder) histograms(t *testing.T) map[string][]metricdata.HistogramDataPoint[float64] {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, r.reader.Collect(t.Context(), &rm))

	out := map[string][]metricdata.HistogramDataPoint[float64]{}

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			switch data := m.Data.(type) {
			case metricdata.Histogram[float64]:
				out[m.Name] = append(out[m.Name], data.DataPoints...)
			case metricdata.Histogram[int64]:
				for _, dp := range data.DataPoints {
					out[m.Name] = append(out[m.Name], metricdata.HistogramDataPoint[float64]{
						Attributes:   dp.Attributes,
						Count:        dp.Count,
						Bounds:       dp.Bounds,
						BucketCounts: dp.BucketCounts,
						Sum:          float64(dp.Sum),
					})
				}
			}
		}
	}

	return out
}

// attrs returns kvs as a map of their emitted values.
func attrs(kvs []attribute.KeyValue) map[string]any {
	out := map[string]any{}

	for _, kv := range kvs {
		out[string(kv.Key)] = kv.Value.AsInterface()
	}

	return out
}

// TestHistogramsTellCallsApart checks calls well apart in length, up to the default timeout, and in prompt size, up to
// the largest context windows, each land in a bucket of their own.
func TestHistogramsTellCallsApart(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		calls := []struct {
			took   time.Duration
			prompt int64
		}{
			{50 * time.Millisecond, 20},
			{200 * time.Millisecond, 700},
			{time.Second, 12_000},
			{4 * time.Second, 50_000},
			{time.Minute, 200_000},
			{10 * time.Minute, 2_000_000},
		}

		tel := newTelemetryRecorder()
		n := 0

		m := &fakeModel{complete: func(context.Context, llmclient.Request) (llmclient.Response, error) {
			defer func() { n++ }()

			time.Sleep(calls[n].took - time.Nanosecond) // Within the default 10-minute timeout.

			return llmclient.Response{
				Text:  "ok",
				Stop:  llmclient.StopEnd,
				Usage: llmclient.Usage{InputTokens: calls[n].prompt},
			}, nil
		}}

		c, err := llmclient.New(llmclient.Params{
			Name: "chat", Spec: config("local"), Provider: m.provider(), MeterProvider: tel.mp,
		})
		require.NoError(t, err)

		for range calls {
			_, err = c.Complete(t.Context(), ask("hi"))
			require.NoError(t, err)
		}

		hist := tel.histograms(t)

		for _, name := range []string{"gen_ai.client.operation.duration", "gen_ai.client.token.usage"} {
			require.Len(t, hist[name], 1, name)

			counts := hist[name][0].BucketCounts
			used := slices.DeleteFunc(slices.Clone(counts), func(count uint64) bool { return count == 0 })

			assert.Len(t, used, len(calls), "%s: buckets in use of %v", name, hist[name][0].Bounds)
			assert.Zero(t, counts[len(counts)-1], "%s: samples past the last boundary", name)
		}
	})
}

type tenantKey struct{}

func TestEveryCallIsRecorded(t *testing.T) {
	t.Parallel()

	boom := errors.New("upstream down")

	cases := map[string]struct {
		complete  func(ctx context.Context, req llmclient.Request) (llmclient.Response, error)
		cancel    bool
		errorType string
		is        error
		usage     llmclient.Usage
		reason    string
		model     string
	}{
		"success": {
			complete: func(context.Context, llmclient.Request) (llmclient.Response, error) {
				return llmclient.Response{
					Text:         "ok",
					Stop:         llmclient.StopEnd,
					FinishReason: "stop",
					Model:        "m-1-2026",
					Usage:        llmclient.Usage{InputTokens: 12, OutputTokens: 3},
				}, nil
			},
			usage:  llmclient.Usage{InputTokens: 12, OutputTokens: 3},
			reason: "stop",
			model:  "m-1-2026",
		},
		"refusal": {
			complete: func(context.Context, llmclient.Request) (llmclient.Response, error) {
				return llmclient.Response{
					Stop:  llmclient.StopContentFilter,
					Usage: llmclient.Usage{InputTokens: 120},
				}, llmclient.ErrContentFiltered
			},
			errorType: "content_filter",
			is:        llmclient.ErrContentFiltered,
			usage:     llmclient.Usage{InputTokens: 120},
			reason:    "content_filter",
		},
		"provider error": {
			complete: func(context.Context, llmclient.Request) (llmclient.Response, error) {
				return llmclient.Response{}, boom
			},
			errorType: "_OTHER",
			is:        boom,
		},
		"cancelled": {
			complete: func(ctx context.Context, _ llmclient.Request) (llmclient.Response, error) {
				<-ctx.Done()

				return llmclient.Response{}, ctx.Err()
			},
			cancel:    true,
			errorType: "canceled",
			is:        context.Canceled,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			tel := newTelemetryRecorder()
			rec := &spyRecorder{}
			m := &fakeModel{complete: tc.complete}

			c, err := llmclient.New(llmclient.Params{
				Name:           "chat",
				Spec:           config("local"),
				Provider:       m.provider(),
				TracerProvider: tel.tp,
				MeterProvider:  tel.mp,
				Recorder:       rec,
			})
			require.NoError(t, err)

			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), tenantKey{}, "acme"))
			defer cancel()

			if tc.cancel {
				cancel()
			}

			_, err = c.Complete(ctx, ask("hi"))

			if tc.is != nil {
				require.ErrorIs(t, err, tc.is)
			} else {
				require.NoError(t, err)
			}

			calls := rec.Calls()
			require.Len(t, calls, 1)
			assert.Equal(t, tc.usage, calls[0].Usage)
			assert.Equal(t, 1, calls[0].Attempt)

			if tc.is != nil {
				require.ErrorIs(t, calls[0].Err, tc.is)
			}

			recCtx := rec.Contexts()[0]
			require.NoError(t, recCtx.Err())
			assert.Equal(t, "acme", recCtx.Value(tenantKey{}))

			assertSpan(t, tel, tc.usage, tc.reason, tc.model, tc.errorType)
			assertMetrics(t, tel, tc.usage, tc.errorType)
		})
	}
}

// assertSpan checks tel recorded one chat span over m-1 with the outcome given.
func assertSpan(
	t *testing.T,
	tel telemetryRecorder,
	usage llmclient.Usage,
	reason, model, errorType string,
) {
	t.Helper()

	spans := tel.spans.Ended()
	require.Len(t, spans, 1)

	span := spans[0]
	assert.Equal(t, "chat m-1", span.Name())
	assert.Equal(t, trace.SpanKindClient, span.SpanKind())

	want := map[string]any{
		"gen_ai.operation.name": "chat",
		"gen_ai.provider.name":  "local",
		"gen_ai.request.model":  "m-1",
	}

	// A call that reported no usage has no token attributes, rather than zeros that read as tokens used.
	if usage != (llmclient.Usage{}) {
		want["gen_ai.usage.input_tokens"] = usage.InputTokens
		want["gen_ai.usage.output_tokens"] = usage.OutputTokens
	}

	if model != "" {
		want["gen_ai.response.model"] = model
	}

	if reason != "" {
		want["gen_ai.response.finish_reasons"] = []string{reason}
	}

	wantStatus := codes.Unset

	if errorType != "" {
		want["error.type"] = errorType
		wantStatus = codes.Error
	}

	assert.Equal(t, wantStatus, span.Status().Code)
	assert.Equal(t, want, attrs(span.Attributes()))
}

// assertMetrics checks tel recorded one chat duration, and the tokens when there were any.
func assertMetrics(t *testing.T, tel telemetryRecorder, usage llmclient.Usage, errorType string) {
	t.Helper()

	hist := tel.histograms(t)

	durations := hist["gen_ai.client.operation.duration"]
	require.Len(t, durations, 1)
	assert.Equal(t, uint64(1), durations[0].Count)

	durationAttrs := attrs(durations[0].Attributes.ToSlice())
	assert.Equal(t, "chat", durationAttrs["gen_ai.operation.name"])
	assert.Equal(t, "local", durationAttrs["gen_ai.provider.name"])
	assert.Equal(t, "m-1", durationAttrs["gen_ai.request.model"])

	if errorType != "" {
		assert.Equal(t, errorType, durationAttrs["error.type"])
	}

	tokens := hist["gen_ai.client.token.usage"]

	if usage == (llmclient.Usage{}) {
		assert.Empty(t, tokens)

		return
	}

	byType := map[any]float64{}

	for _, dp := range tokens {
		byType[attrs(dp.Attributes.ToSlice())["gen_ai.token.type"]] = dp.Sum
	}

	want := map[any]float64{}

	if usage.InputTokens > 0 {
		want["input"] = float64(usage.InputTokens)
	}

	if usage.OutputTokens > 0 {
		want["output"] = float64(usage.OutputTokens)
	}

	assert.Equal(t, want, byType)
}

func TestTheSpanParentsTheProvidersWork(t *testing.T) {
	t.Parallel()

	tel := newTelemetryRecorder()

	var inner trace.SpanContext

	m := &fakeModel{complete: func(ctx context.Context, _ llmclient.Request) (llmclient.Response, error) {
		inner = trace.SpanContextFromContext(ctx)

		return llmclient.Response{}, nil
	}}

	c, err := llmclient.New(
		llmclient.Params{Name: "chat", Spec: config("local"), Provider: m.provider(), TracerProvider: tel.tp},
	)
	require.NoError(t, err)

	_, err = c.Complete(t.Context(), ask("hi"))
	require.NoError(t, err)

	spans := tel.spans.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, spans[0].SpanContext(), inner)
}

func TestEmbeddingsAreRecorded(t *testing.T) {
	t.Parallel()

	tel := newTelemetryRecorder()
	m := &fakeModel{embed: func(context.Context, []string) ([][]float32, llmclient.Usage, error) {
		return [][]float32{{1}}, llmclient.Usage{InputTokens: 2}, nil
	}}

	e, err := llmclient.NewEmbedder(llmclient.Params{
		Name:           "vectors",
		Spec:           config("local"),
		Provider:       m.provider(),
		TracerProvider: tel.tp,
		MeterProvider:  tel.mp,
	})
	require.NoError(t, err)

	_, _, err = e.Embed(t.Context(), []string{"a"})
	require.NoError(t, err)

	spans := tel.spans.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, "embeddings m-1", spans[0].Name())

	tokens := tel.histograms(t)["gen_ai.client.token.usage"]
	require.Len(t, tokens, 1, "an input sample and no zero output sample")
	assert.Equal(t, "input", attrs(tokens[0].Attributes.ToSlice())["gen_ai.token.type"])
	assert.Equal(t, "embeddings", attrs(spans[0].Attributes())["gen_ai.operation.name"])
}

// The globals are process-wide, so the test can't run in parallel.
func TestTelemetryNeverUsesTheGlobals(t *testing.T) {
	tp := otel.GetTracerProvider() //nolint:forbidigo // the test restores the global it changes
	mp := otel.GetMeterProvider()  //nolint:forbidigo // the test restores the global it changes

	t.Cleanup(func() {
		otel.SetTracerProvider(tp) //nolint:forbidigo // restores the global the test changes
		otel.SetMeterProvider(mp)  //nolint:forbidigo // restores the global the test changes
	})

	global := newTelemetryRecorder()
	local := newTelemetryRecorder()

	otel.SetTracerProvider(global.tp) //nolint:forbidigo // the test checks the globals stay unused
	otel.SetMeterProvider(global.mp)  //nolint:forbidigo // the test checks the globals stay unused

	for name, p := range map[string]llmclient.Params{
		"none":   {},
		"tracer": {TracerProvider: local.tp},
		"meter":  {MeterProvider: local.mp},
	} {
		p.Name, p.Spec, p.Provider = "chat", config("local"), (&fakeModel{}).provider()

		c, err := llmclient.New(p)
		require.NoError(t, err, name)

		_, err = c.Complete(t.Context(), ask("hi"))
		require.NoError(t, err, name)
	}

	assert.Empty(t, global.spans.Ended())
	assert.Empty(t, global.histograms(t))
	assert.Len(t, local.spans.Ended(), 1)
	assert.NotEmpty(t, local.histograms(t))
}

func TestARecorderCanAnnotateTheSpan(t *testing.T) {
	t.Parallel()

	tel := newTelemetryRecorder()

	c, err := llmclient.New(llmclient.Params{
		Name:           "chat",
		Spec:           config("local"),
		Provider:       (&fakeModel{}).provider(),
		TracerProvider: tel.tp,
		Recorder:       annotator{},
	})
	require.NoError(t, err)

	_, err = c.Complete(t.Context(), ask("hi"))
	require.NoError(t, err)

	spans := tel.spans.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, "acme", attrs(spans[0].Attributes())["tenant"])
}

// annotator is a Recorder that sets an attribute on the span in its context.
type annotator struct{}

func (annotator) Record(ctx context.Context, _ llmclient.Call) {
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("tenant", "acme"))
}

func TestAStreamsResponseModelIsOnTheSpan(t *testing.T) {
	t.Parallel()

	tel := newTelemetryRecorder()
	m := &fakeModel{
		stream: func(context.Context, llmclient.Request, func(string) error) (llmclient.StreamResult, error) {
			return llmclient.StreamResult{Stop: llmclient.StopEnd, Model: "m-1-2026"}, nil
		},
	}

	c, err := llmclient.New(
		llmclient.Params{Name: "chat", Spec: config("local"), Provider: m.provider(), TracerProvider: tel.tp},
	)
	require.NoError(t, err)

	_, err = c.Stream(t.Context(), ask("hi"), func(string) error { return nil })
	require.NoError(t, err)

	spans := tel.spans.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, "m-1-2026", attrs(spans[0].Attributes())["gen_ai.response.model"])
}

func TestAnIncompleteStreamIsRecordedAsAFailure(t *testing.T) {
	t.Parallel()

	tel := newTelemetryRecorder()
	rec := &spyRecorder{}
	usage := llmclient.Usage{InputTokens: 120, OutputTokens: 4}
	m := &fakeModel{
		stream: func(context.Context, llmclient.Request, func(string) error) (llmclient.StreamResult, error) {
			return llmclient.StreamResult{Usage: usage, UsageReported: true, Model: "m-1-2026"}, nil
		},
	}

	c, err := llmclient.New(llmclient.Params{
		Name:           "chat",
		Spec:           config("local"),
		Provider:       m.provider(),
		TracerProvider: tel.tp,
		MeterProvider:  tel.mp,
		Recorder:       rec,
	})
	require.NoError(t, err)

	_, err = c.Stream(t.Context(), ask("hi"), func(string) error { return nil })

	assertSpan(t, tel, usage, "", "m-1-2026", "stream_incomplete")
	assertMetrics(t, tel, usage, "stream_incomplete")

	calls := rec.Calls()
	require.Len(t, calls, 1)
	assert.Equal(t, usage, calls[0].Usage)
	require.ErrorIs(t, calls[0].Err, llmclient.ErrStreamIncomplete)
	require.ErrorIs(t, err, llmclient.ErrStreamIncomplete)
}
