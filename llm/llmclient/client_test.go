package llmclient_test

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/llm/llmclient"
)

// ask is a request of one user message.
func ask(text string) llmclient.Request {
	return llmclient.Request{Messages: []llmclient.Message{llmclient.UserMessage(text)}}
}

func TestNewBuildsAClientWithoutFx(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}
	c := newClient(t, m, config("local"), nil)

	resp, err := c.Complete(t.Context(), ask("hello"))
	require.NoError(t, err)

	assert.Equal(t, llmclient.Response{Text: "ok", Stop: llmclient.StopEnd}, resp)
	assert.Zero(t, m.params.HTTPClient.Timeout)
	assert.Empty(t, m.params.APIKey())
	assert.False(t, m.params.StreamOnly)
}

func TestNewRefusesInvalidSettings(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		name string
		cfg  llmclient.Config
		is   error
		key  string
	}{
		"invalid name":     {name: "a b", cfg: config("local"), is: llmclient.ErrInvalidName},
		"missing provider": {name: "chat", cfg: llmclient.Config{Model: "m-1"}, key: "provider"},
		"missing model":    {name: "chat", cfg: llmclient.Config{Provider: "local"}, key: "model"},
		"http timeout": {
			name: "chat",
			cfg:  llmclient.Config{Provider: "local", Model: "m-1", HTTP: httpclient.Config{Timeout: time.Second}},
			is:   llmclient.ErrUnsupportedSetting,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			m := &fakeModel{}

			_, err := llmclient.New(llmclient.Params{Name: tc.name, Config: tc.cfg, Provider: m.provider()})
			require.Error(t, err)
			assert.Contains(t, err.Error(), fmt.Sprintf("%q", tc.name))

			if tc.is != nil {
				require.ErrorIs(t, err, tc.is)
			}

			if tc.key != "" {
				violation, ok := errors.AsType[*configvalidator.Error](err)
				require.True(t, ok)
				assert.Equal(t, tc.key, violation.Key)
			}
		})
	}
}

func TestProviderSettingFailsStartupNamingTheClient(t *testing.T) {
	t.Parallel()

	refusing := func(llmclient.Config, llmclient.ProviderParams) (llmclient.Model, error) {
		return nil, fmt.Errorf("%w: thinking on provider strict", llmclient.ErrUnsupportedSetting)
	}

	a := fx.New(
		fx.NopLogger,
		httpclient.Module,
		llmclient.Module,
		llmclient.ProvideProvider("strict", func() llmclient.Provider { return refusing }),
		llmclient.ProvideClient("chat", func() llmclient.Config { return config("strict") }),
		fx.Invoke(fx.Annotate(func(*llmclient.Client) {}, fx.ParamTags(llmclient.NameTag("chat")))),
	)

	require.ErrorIs(t, a.Err(), llmclient.ErrUnsupportedSetting)
	assert.Contains(t, a.Err().Error(), `"chat"`)
	assert.Contains(t, a.Err().Error(), "thinking")
}

func TestProvideClientFailsOnAnUnknownProvider(t *testing.T) {
	t.Parallel()

	a := fx.New(app(&fakeModel{},
		llmclient.ProvideClient("chat", func() llmclient.Config { return config("gemini") }),
		fx.Invoke(fx.Annotate(func(*llmclient.Client) {}, fx.ParamTags(llmclient.NameTag("chat")))),
	))

	require.ErrorIs(t, a.Err(), llmclient.ErrUnknownProvider)
	assert.Contains(t, a.Err().Error(), `"chat"`)
	assert.Contains(t, a.Err().Error(), `"gemini"`)
}

func TestProvideClientFailsOnADuplicateName(t *testing.T) {
	t.Parallel()

	a := fx.New(app(&fakeModel{},
		llmclient.ProvideClient("chat", func() llmclient.Config { return config("local") }),
		llmclient.ProvideClient("chat", func() llmclient.Config { return config("local") }),
	))

	require.Error(t, a.Err())
	assert.Contains(t, a.Err().Error(), "chat")
}

func TestProvideClientFailsOnAnInvalidName(t *testing.T) {
	t.Parallel()

	a := fx.New(
		app(&fakeModel{}, llmclient.ProvideClient("chat:v2", func() llmclient.Config { return config("local") })),
	)

	require.ErrorIs(t, a.Err(), llmclient.ErrInvalidName)
	assert.Contains(t, a.Err().Error(), `"chat:v2"`)
}

func TestProvideClientTakesAnnotations(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}

	c := inject(t, app(m,
		fx.Supply(fx.Annotate("m-3", fx.ResultTags(`name:"model"`))),
		llmclient.ProvideClient("chat",
			func(model string) llmclient.Config { return llmclient.Config{Provider: "local", Model: model} },
			fx.ParamTags(`name:"model"`),
		),
	))

	require.NotNil(t, c)
	assert.Equal(t, "m-3", m.cfg.Model)
}

func TestProvideStreamClientRefusesComplete(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}

	c := inject(t, app(m, llmclient.ProvideStreamClient("chat", func() llmclient.Config { return config("local") })))

	_, err := c.Complete(t.Context(), ask("hello"))

	require.ErrorIs(t, err, llmclient.ErrStreamOnly)
	assert.True(t, m.params.StreamOnly)
	assert.Empty(t, m.Requests())
}

func TestHTTPGoesThroughHTTPClientMiddleware(t *testing.T) {
	t.Parallel()

	mw := &served{body: func(*http.Request) io.ReadCloser { return io.NopCloser(strings.NewReader("hi")) }}
	m := &fakeModel{}
	m.complete = func(ctx context.Context, _ llmclient.Request) (llmclient.Response, error) {
		text, err := get(ctx, m.params.HTTPClient)

		return llmclient.Response{Text: text, Stop: llmclient.StopEnd}, err
	}

	c := inject(t, app(m,
		httpclient.ProvideMiddleware("chat", func() httpclient.Middleware { return mw }),
		llmclient.ProvideClient("chat", func() llmclient.Config { return config("local") }),
	))

	for range 2 {
		resp, err := c.Complete(t.Context(), ask("hello"))
		require.NoError(t, err)
		assert.Equal(t, "hi", resp.Text)
	}

	assert.Len(t, mw.Requests(), 2)
	assert.Zero(t, m.params.HTTPClient.Timeout)
}

func TestProvideClientRefusesAnHTTPTimeout(t *testing.T) {
	t.Parallel()

	a := fx.New(app(&fakeModel{},
		llmclient.ProvideClient("chat", func() llmclient.Config {
			cfg := config("local")
			cfg.HTTP.Timeout = time.Minute

			return cfg
		}),
		fx.Invoke(fx.Annotate(func(*llmclient.Client) {}, fx.ParamTags(llmclient.NameTag("chat")))),
	))

	require.ErrorIs(t, a.Err(), llmclient.ErrUnsupportedSetting)
	assert.Contains(t, a.Err().Error(), "http.timeout")
}

func TestLongStreamOutlivesTheHTTPDefaultTimeout(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		hc, err := httpclient.NewProvider(httpclient.ProviderParams{})(httpclient.Config{})
		require.NoError(t, err)
		require.Equal(t, httpclient.DefaultTimeout, hc.Timeout)

		const pieces = 6

		mw := &served{body: func(req *http.Request) io.ReadCloser {
			r, w := io.Pipe()
			done := make(chan struct{})

			go func() {
				defer close(done)

				for i := range pieces {
					time.Sleep(httpclient.DefaultTimeout / 3)

					if _, writeErr := fmt.Fprintf(w, "piece %d\n", i); writeErr != nil {
						return
					}
				}

				_ = w.Close()
			}()

			go func() {
				select {
				case <-req.Context().Done():
					_ = w.CloseWithError(req.Context().Err())
				case <-done:
				}
			}()

			return r
		}}

		hc.Transport = httpclient.Chain(hc.Transport, mw)

		m := &fakeModel{}
		m.stream = func(ctx context.Context, _ llmclient.Request, onDelta func(string) error) (llmclient.StreamResult, error) {
			return readLines(ctx, m.params.HTTPClient, onDelta)
		}

		c, err := llmclient.New(
			llmclient.Params{Name: "chat", Config: config("local"), Provider: m.provider(), HTTPClient: hc},
		)
		require.NoError(t, err)

		start := time.Now()

		var got []string

		result, err := c.Stream(t.Context(), ask("hello"), func(s string) error {
			got = append(got, s)

			return nil
		})
		require.NoError(t, err)

		assert.Equal(t, llmclient.StopEnd, result.Stop)
		assert.Len(t, got, pieces)
		assert.Greater(t, time.Since(start), httpclient.DefaultTimeout)
	})
}

func TestAPIKeyRotatesWithoutARestart(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "key")
		require.NoError(t, os.WriteFile(path, []byte("key-1\n"), 0o600))

		cfg := config("local")
		require.NoError(t, cfg.APIKey.UnmarshalText([]byte("file://"+path)))

		m := &fakeModel{}
		c := newClient(t, m, cfg, nil)

		_, err := c.Complete(t.Context(), ask("one"))
		require.NoError(t, err)

		require.NoError(t, os.WriteFile(path, []byte("key-2\n"), 0o600))

		_, err = c.Complete(t.Context(), ask("two"))
		require.NoError(t, err)

		time.Sleep(configvalue.DefaultInterval)

		_, err = c.Complete(t.Context(), ask("three"))
		require.NoError(t, err)

		assert.Equal(t, []string{"key-1", "key-1", "key-2"}, m.Keys())
	})
}

func TestAPIKeyReloaderLogsThroughTheClientLogger(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "key")
		require.NoError(t, os.WriteFile(path, []byte("key-1"), 0o600))

		cfg := config("local")
		require.NoError(t, cfg.APIKey.UnmarshalText([]byte("file://"+path)))

		logs := newCapture()
		m := &fakeModel{}

		c, err := llmclient.New(llmclient.Params{
			Name:     "chat",
			Config:   cfg,
			Provider: m.provider(),
			Logger:   slog.New(logs),
		})
		require.NoError(t, err)

		require.NoError(t, os.Remove(path))
		time.Sleep(configvalue.DefaultInterval)

		_, err = c.Complete(t.Context(), ask("hello"))
		require.NoError(t, err)

		assert.Equal(t, []string{"key-1"}, m.Keys())

		records := logs.Records()
		require.Len(t, records, 2)
		assert.Equal(t, "api key loaded", records[0].msg)
		assert.Equal(t, "reading api key failed, keeping the last good one", records[1].msg)
		assert.Equal(t, slog.LevelWarn, records[1].level)
		assert.Equal(t, "chat", records[1].attrs["client"])
	})
}

func TestCompleteReturnsTheAnswer(t *testing.T) {
	t.Parallel()

	usage := llmclient.Usage{InputTokens: 12, OutputTokens: 4, CacheReadTokens: 2}
	m := &fakeModel{complete: answers(usage, "Paris")}
	c := newClient(t, m, config("local"), nil)

	resp, err := c.Complete(t.Context(), ask("Capital of France?"))
	require.NoError(t, err)

	assert.Equal(t, llmclient.Response{Text: "Paris", Stop: llmclient.StopEnd, Usage: usage}, resp)
}

func TestCompleteIsBoundedByTheTimeout(t *testing.T) {
	t.Parallel()

	cases := map[string]time.Duration{"default": 0, "configured": time.Minute}

	for name, timeout := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				var deadline time.Time

				m := &fakeModel{complete: func(ctx context.Context, _ llmclient.Request) (llmclient.Response, error) {
					deadline, _ = ctx.Deadline()

					return llmclient.Response{}, nil
				}}

				cfg := config("local")
				cfg.Timeout = timeout

				_, err := newClient(t, m, cfg, nil).Complete(t.Context(), ask("hello"))
				require.NoError(t, err)

				want := timeout

				if want == 0 {
					want = llmclient.DefaultTimeout
				}

				assert.Equal(t, time.Now().Add(want), deadline)
			})
		})
	}
}

func TestCompleteRefusesAnEmptyFinalMessage(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}
	c := newClient(t, m, config("local"), nil)

	req := llmclient.Request{
		Messages: []llmclient.Message{llmclient.UserMessage("hello"), llmclient.UserMessage(" \n\t")},
	}

	_, err := c.Complete(t.Context(), req)
	require.ErrorIs(t, err, llmclient.ErrEmptyFinalMessage)

	_, err = c.Stream(t.Context(), req, func(string) error { return nil })
	require.ErrorIs(t, err, llmclient.ErrEmptyFinalMessage)

	assert.Empty(t, m.Requests())
}

func TestCompleteKeepsTheUsageOfARefusal(t *testing.T) {
	t.Parallel()

	m := &fakeModel{complete: func(context.Context, llmclient.Request) (llmclient.Response, error) {
		return llmclient.Response{
			Stop:  llmclient.StopContentFilter,
			Usage: llmclient.Usage{InputTokens: 120},
		}, llmclient.ErrContentFiltered
	}}

	resp, err := newClient(t, m, config("local"), nil).Complete(t.Context(), ask("hello"))

	require.ErrorIs(t, err, llmclient.ErrContentFiltered)
	assert.Equal(t, int64(120), resp.Usage.InputTokens)
}

func TestCompleteChecksCapabilities(t *testing.T) {
	t.Parallel()

	temperature := 0.2

	cases := map[string]llmclient.Request{
		"logprobs":    {Messages: ask("hi").Messages, Logprobs: true},
		"temperature": {Messages: ask("hi").Messages, Temperature: &temperature},
	}

	for field, req := range cases {
		t.Run(field, func(t *testing.T) {
			t.Parallel()

			m := &fakeModel{}
			c := newClient(t, m, config("local"), nil)

			assert.False(t, c.SupportsLogprobs())
			assert.False(t, c.SupportsTemperature())

			_, err := c.Complete(t.Context(), req)
			require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
			assert.Contains(t, err.Error(), field)
			assert.Empty(t, m.Requests())

			m.caps = llmclient.Capabilities{Logprobs: true, Temperature: true}

			assert.True(t, c.SupportsLogprobs())
			assert.True(t, c.SupportsTemperature())

			_, err = c.Complete(t.Context(), req)
			require.NoError(t, err)
		})
	}
}

func TestCompleteSendsTheWireSchema(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}
	c := newClient(t, m, config("local"), nil)

	full := jsontext.Value(`{"type":"object","properties":{"s":{"type":"string","maxLength":5}},` +
		`"required":["s"],"additionalProperties":false}`)

	req := ask("hello")
	req.Schema = &llmclient.Schema{Name: "short", Schema: full}

	_, err := c.Complete(t.Context(), req)
	require.NoError(t, err)

	sent := m.Requests()[0].Schema
	require.NotNil(t, sent)
	assert.Equal(t, "short", sent.Name)

	wire, ok := sent.Schema.(jsontext.Value)
	require.True(t, ok)
	assert.NotContains(t, string(wire), "maxLength")
	assert.Equal(t, full, req.Schema.Schema)
}

func TestStreamHandsPiecesInOrder(t *testing.T) {
	t.Parallel()

	var deadline bool

	m := &fakeModel{
		stream: func(ctx context.Context, _ llmclient.Request, onDelta func(string) error) (llmclient.StreamResult, error) {
			_, deadline = ctx.Deadline()

			for _, piece := range []string{"Hel", "lo"} {
				if err := onDelta(piece); err != nil {
					return llmclient.StreamResult{}, err
				}
			}

			return llmclient.StreamResult{
				Stop:          llmclient.StopEnd,
				Usage:         llmclient.Usage{OutputTokens: 2},
				UsageReported: true,
			}, nil
		},
	}

	var got []string

	result, err := newClient(t, m, config("local"), nil).Stream(t.Context(), ask("hi"), func(s string) error {
		got = append(got, s)

		return nil
	})
	require.NoError(t, err)

	assert.Equal(t, []string{"Hel", "lo"}, got)
	assert.Equal(t, llmclient.StreamResult{
		Stop:          llmclient.StopEnd,
		Usage:         llmclient.Usage{OutputTokens: 2},
		UsageReported: true,
	}, result)
	assert.False(t, deadline)
}

func TestStreamStopsOnACallbackError(t *testing.T) {
	t.Parallel()

	stop := errors.New("enough")

	var pieces int

	m := &fakeModel{
		stream: func(_ context.Context, _ llmclient.Request, onDelta func(string) error) (llmclient.StreamResult, error) {
			for _, piece := range []string{"Hel", "lo"} {
				pieces++

				if err := onDelta(piece); err != nil {
					return llmclient.StreamResult{}, err
				}
			}

			return llmclient.StreamResult{}, nil
		},
	}

	_, err := newClient(t, m, config("local"), nil).Stream(t.Context(), ask("hi"), func(string) error { return stop })

	require.ErrorIs(t, err, stop)
	assert.Equal(t, 1, pieces)
}

func TestStreamKeepsTheUsageOfARefusal(t *testing.T) {
	t.Parallel()

	m := &fakeModel{
		stream: func(_ context.Context, _ llmclient.Request, onDelta func(string) error) (llmclient.StreamResult, error) {
			if err := onDelta("I"); err != nil {
				return llmclient.StreamResult{}, err
			}

			return llmclient.StreamResult{
				Stop:          llmclient.StopContentFilter,
				Usage:         llmclient.Usage{InputTokens: 50, OutputTokens: 1},
				UsageReported: true,
			}, llmclient.ErrContentFiltered
		},
	}

	result, err := newClient(
		t,
		m,
		config("local"),
		nil,
	).Stream(t.Context(), ask("hi"), func(string) error { return nil })

	require.ErrorIs(t, err, llmclient.ErrContentFiltered)
	assert.Equal(t, llmclient.Usage{InputTokens: 50, OutputTokens: 1}, result.Usage)
	assert.True(t, result.UsageReported)
}

func TestRequestsArePaced(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var (
			mu    sync.Mutex
			times []time.Time
		)

		m := &fakeModel{complete: func(context.Context, llmclient.Request) (llmclient.Response, error) {
			mu.Lock()
			defer mu.Unlock()

			times = append(times, time.Now())

			return llmclient.Response{}, nil
		}}

		cfg := config("local")
		cfg.RequestsPerMinute = 60

		c := newClient(t, m, cfg, nil)
		start := time.Now()

		var wg sync.WaitGroup

		for range 3 {
			wg.Go(func() {
				_, err := c.Complete(t.Context(), ask("hi"))
				assert.NoError(t, err)
			})
		}

		wg.Wait()

		slices.SortFunc(times, func(a, b time.Time) int { return a.Compare(b) })
		assert.Equal(t, []time.Time{start, start.Add(time.Second), start.Add(2 * time.Second)}, times)
	})
}

func TestPacingWaitEndsWithTheContext(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		m := &fakeModel{}

		cfg := config("local")
		cfg.RequestsPerMinute = 1

		c := newClient(t, m, cfg, nil)

		_, err := c.Complete(t.Context(), ask("first"))
		require.NoError(t, err)

		ctx, cancel := context.WithCancel(t.Context())

		done := make(chan error)

		go func() {
			_, callErr := c.Complete(ctx, ask("second"))

			done <- callErr
		}()

		synctest.Wait()
		cancel()

		require.ErrorIs(t, <-done, context.Canceled)
		assert.Len(t, m.Requests(), 1)
	})
}

func TestUnpacedClientDoesNotWait(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		c := newClient(t, &fakeModel{}, config("local"), nil)
		start := time.Now()

		for range 5 {
			_, err := c.Complete(t.Context(), ask("hi"))
			require.NoError(t, err)
		}

		assert.Equal(t, start, time.Now())
	})
}

// get sends a GET through hc and returns the body.
func get(ctx context.Context, hc *http.Client) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://llm.invalid/v1/chat", nil)
	if err != nil {
		return "", err
	}

	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)

	return string(body), err
}

// readLines streams a GET's body through hc, handing each line to onDelta.
func readLines(ctx context.Context, hc *http.Client, onDelta func(string) error) (llmclient.StreamResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://llm.invalid/v1/stream", nil)
	if err != nil {
		return llmclient.StreamResult{}, err
	}

	resp, err := hc.Do(req)
	if err != nil {
		return llmclient.StreamResult{}, err
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)

	for scanner.Scan() {
		if err = onDelta(scanner.Text()); err != nil {
			return llmclient.StreamResult{}, err
		}
	}

	if err = scanner.Err(); err != nil {
		return llmclient.StreamResult{}, err
	}

	return llmclient.StreamResult{Stop: llmclient.StopEnd}, nil
}

func TestStreamRefusesFieldsItWouldDrop(t *testing.T) {
	t.Parallel()

	cases := map[string]llmclient.Request{
		"tools":    {Messages: ask("hi").Messages, Tools: []llmclient.Tool{{Name: "lookup"}}},
		"logprobs": {Messages: ask("hi").Messages, Logprobs: true},
	}

	for field, req := range cases {
		t.Run(field, func(t *testing.T) {
			t.Parallel()

			m := &fakeModel{caps: llmclient.Capabilities{Logprobs: true, Temperature: true}}

			_, err := newClient(t, m, config("local"), nil).Stream(t.Context(), req, func(string) error { return nil })

			require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
			assert.Contains(t, err.Error(), field)
			assert.Empty(t, m.Requests())
		})
	}
}

func TestImagesOnAnAssistantTurnAreRefused(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}
	c := newClient(t, m, config("local"), nil)

	req := llmclient.Request{Messages: []llmclient.Message{
		{
			Role:   llmclient.RoleAssistant,
			Text:   "here",
			Images: []llmclient.ImagePart{{Bytes: []byte("png"), MIME: "image/png"}},
		},
		llmclient.UserMessage("and?"),
	}}

	_, err := c.Complete(t.Context(), req)
	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
	assert.Contains(t, err.Error(), "images on an assistant turn")

	_, err = c.Stream(t.Context(), req, func(string) error { return nil })
	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)

	assert.Empty(t, m.Requests())
}

func TestPacingWaitPastTheDeadlineFailsAsDeadlineExceeded(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		m := &fakeModel{}

		cfg := config("local")
		cfg.RequestsPerMinute = 1

		c := newClient(t, m, cfg, nil)

		_, err := c.Complete(t.Context(), ask("first"))
		require.NoError(t, err)

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		_, err = c.Complete(ctx, ask("second"))

		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Len(t, m.Requests(), 1)
	})
}

func TestAnEmptyKeyFileKeepsTheLastGoodKey(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "key")
		require.NoError(t, os.WriteFile(path, []byte("key-1\n"), 0o600))

		cfg := config("local")
		require.NoError(t, cfg.APIKey.UnmarshalText([]byte("file://"+path)))

		logs := newCapture()
		m := &fakeModel{}

		c, err := llmclient.New(
			llmclient.Params{Name: "chat", Config: cfg, Provider: m.provider(), Logger: slog.New(logs)},
		)
		require.NoError(t, err)

		require.NoError(t, os.WriteFile(path, []byte("\n"), 0o600))
		time.Sleep(configvalue.DefaultInterval)

		_, err = c.Complete(t.Context(), ask("hello"))
		require.NoError(t, err)

		assert.Equal(t, []string{"key-1"}, m.Keys())

		records := logs.Records()
		require.Len(t, records, 2)
		assert.Equal(t, "rejecting api key, keeping the last good one", records[1].msg)
		assert.Equal(t, "chat", records[1].attrs["client"])
		assert.Contains(t, records[1].attrs["error"], llmclient.ErrEmptyAPIKey.Error())
	})
}

func TestAnEmptyKeyFileAtStartupFailsNew(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.WriteFile(path, []byte("\n"), 0o600))

	cfg := config("local")
	require.NoError(t, cfg.APIKey.UnmarshalText([]byte("file://"+path)))

	_, err := llmclient.New(llmclient.Params{Name: "chat", Config: cfg, Provider: (&fakeModel{}).provider()})

	require.ErrorIs(t, err, llmclient.ErrEmptyAPIKey)
	assert.Contains(t, err.Error(), `"chat"`)
}

func TestARequestWithNoMessagesIsRefused(t *testing.T) {
	t.Parallel()

	m := &fakeModel{}
	c := newClient(t, m, config("local"), nil)

	_, err := c.Complete(t.Context(), llmclient.Request{System: "be brief"})
	require.ErrorIs(t, err, llmclient.ErrEmptyFinalMessage)

	_, err = c.Stream(t.Context(), llmclient.Request{}, func(string) error { return nil })
	require.ErrorIs(t, err, llmclient.ErrEmptyFinalMessage)

	assert.Empty(t, m.Requests())
}

func TestASchemaNameOutsideOpenAIsPatternIsRefused(t *testing.T) {
	t.Parallel()

	full := jsontext.Value(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`)

	for _, name := range []string{"", "my schema", strings.Repeat("a", 65)} {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
			t.Parallel()

			m := &fakeModel{
				stream: func(context.Context, llmclient.Request, func(string) error) (llmclient.StreamResult, error) {
					return llmclient.StreamResult{}, nil
				},
			}
			c := newClient(t, m, config("local"), nil)

			req := ask("hi")
			req.Schema = &llmclient.Schema{Name: name, Schema: full}

			_, err := c.Complete(t.Context(), req)
			require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)

			_, err = c.Stream(t.Context(), req, func(string) error { return nil })
			require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)

			assert.Empty(t, m.Requests())
		})
	}
}

// The environment is process-wide, so the test can't run in parallel.
func TestNewBuildsItsHTTPClientFromTheConfig(t *testing.T) {
	var configured, environment atomic.Int32

	proxy := func(hits *atomic.Int32) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)

			_, _ = io.WriteString(w, "proxied")
		}))
		t.Cleanup(s.Close)

		return s
	}

	t.Setenv("HTTP_PROXY", proxy(&environment).URL)
	t.Setenv("HTTPS_PROXY", proxy(&environment).URL)

	cfg := config("local")
	require.NoError(t, cfg.HTTP.Proxy.URL.UnmarshalText([]byte(proxy(&configured).URL)))

	m := &fakeModel{}
	m.complete = func(ctx context.Context, _ llmclient.Request) (llmclient.Response, error) {
		text, err := get(ctx, m.params.HTTPClient)

		return llmclient.Response{Text: text}, err
	}

	resp, err := newClient(t, m, cfg, nil).Complete(t.Context(), ask("hi"))
	require.NoError(t, err)

	assert.Equal(t, "proxied", resp.Text)
	assert.Equal(t, int32(1), configured.Load())
	assert.Zero(t, environment.Load())
	assert.Zero(t, m.params.HTTPClient.Timeout)
}

func TestProvideClientValidatesTheConfigBeforeTheProviderLookup(t *testing.T) {
	t.Parallel()

	a := fx.New(app(&fakeModel{},
		llmclient.ProvideClient("chat", func() llmclient.Config { return llmclient.Config{Model: "m-1"} }),
		fx.Invoke(fx.Annotate(func(*llmclient.Client) {}, fx.ParamTags(llmclient.NameTag("chat")))),
	))

	require.Error(t, a.Err())
	require.NotErrorIs(t, a.Err(), llmclient.ErrUnknownProvider)

	violation, ok := errors.AsType[*configvalidator.Error](a.Err())
	require.True(t, ok)
	assert.Equal(t, "provider", violation.Key)
	assert.Contains(t, a.Err().Error(), `"chat"`)
}

func TestCallDurationIsTheProvidersTime(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		m := &fakeModel{complete: func(context.Context, llmclient.Request) (llmclient.Response, error) {
			time.Sleep(time.Second)

			return llmclient.Response{Text: `{}`, Stop: llmclient.StopEnd}, nil
		}}
		rec := &spyRecorder{}

		_, _, err := llmclient.Structured[struct {
			Summary string `json:"summary"`
		}](t.Context(), newClient(t, m, config("local"), rec), ask("hi"))
		require.ErrorIs(t, err, llmclient.ErrInvalidAnswer)

		for _, call := range rec.Calls() {
			assert.Equal(t, time.Second, call.Duration)
		}
	})
}

func TestNewWithoutAProviderFailsNamingTheClient(t *testing.T) {
	t.Parallel()

	_, err := llmclient.New(llmclient.Params{Name: "chat", Config: config("local")})

	require.ErrorIs(t, err, llmclient.ErrUnknownProvider)
	assert.Contains(t, err.Error(), `"chat"`)
}

func TestInvalidToolParametersAreRefusedBeforeSending(t *testing.T) {
	t.Parallel()

	for name, params := range map[string]any{"bad json": "{not json", "not an object": `["q"]`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			m := &fakeModel{}
			rec := &spyRecorder{}

			req := ask("hi")
			req.Tools = []llmclient.Tool{{Name: "lookup", Parameters: params}}

			_, err := newClient(t, m, config("local"), rec).Complete(t.Context(), req)

			require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
			assert.Contains(t, err.Error(), "lookup")
			assert.Empty(t, m.Requests())
			assert.Empty(t, rec.Calls())
		})
	}
}
