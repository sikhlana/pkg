package publish_test

import (
	"context"
	"net/http"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httprestclient"
	"go.saifmahmud.name/pkg/testing/httpclienttest"

	"go.saifmahmud.name/pkg/tools/release/internal/publish"
)

// infoPattern matches every announcement to the fake proxy.
const infoPattern = "GET proxy.test/"

// newProxy returns a Proxy sending through fake to https://proxy.test, retrying twice with millisecond waits, since the
// fake's waits are real.
func newProxy(t *testing.T, fake *httpclienttest.Fake) publish.Proxy {
	t.Helper()

	c, err := httprestclient.NewProvider(httprestclient.ProviderParams{})(
		httprestclient.Spec{
			Config:           httprestclient.Config{BaseURL: "https://proxy.test/"},
			RetryCount:       2,
			RetryWaitTime:    time.Millisecond,
			RetryMaxWaitTime: time.Millisecond,
		},
		&http.Client{Transport: fake.Transport(nil)},
	)
	require.NoError(t, err)

	return publish.Proxy{Client: c}
}

func TestAnnounceEscapesThePath(t *testing.T) {
	fake := httpclienttest.New(t)
	fake.Handle(infoPattern, httpclienttest.Status(http.StatusOK))

	require.NoError(t, newProxy(t, fake).Announce(t.Context(), "github.com/Sikhlana/pkg/http/server", "v0.2.0"))

	records := fake.Matched(infoPattern)
	require.Len(t, records, 1)
	assert.Equal(t, "/github.com/!sikhlana/pkg/http/server/@v/v0.2.0.info", records[0].URL.Path)
}

func TestAnnounceReportsStatus(t *testing.T) {
	fake := httpclienttest.New(t)
	fake.Handle(infoPattern, httpclienttest.Body(http.StatusNotFound, "text/plain; charset=utf-8",
		[]byte("not found: unknown revision\n")))

	err := newProxy(t, fake).Announce(t.Context(), "example.com/m", "v0.1.0")
	require.ErrorIs(t, err, publish.ErrProxyStatus)
	require.ErrorContains(t, err, "404 Not Found: not found: unknown revision")

	assert.Len(t, fake.Matched(infoPattern), 1, "a 404 isn't retried")
}

func TestAnnounceTimesOut(t *testing.T) {
	fake := httpclienttest.New(t)
	fake.Handle(infoPattern, httpclienttest.Delay(time.Minute, httpclienttest.Status(http.StatusOK)))

	p := newProxy(t, fake)
	p.Timeout = 50 * time.Millisecond

	err := p.Announce(t.Context(), "example.com/m", "v0.1.0")
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestAnnounceRetriesAServerError(t *testing.T) {
	fake := httpclienttest.New(t)
	fake.Handle(infoPattern, httpclienttest.Sequence(
		httpclienttest.Status(http.StatusServiceUnavailable),
		httpclienttest.Status(http.StatusOK),
	))

	require.NoError(t, newProxy(t, fake).Announce(t.Context(), "example.com/m", "v0.1.0"))
	assert.Len(t, fake.Matched(infoPattern), 2)
}

func TestAnnounceRetriesARefusedConnection(t *testing.T) {
	fake := httpclienttest.New(t)
	fake.Handle(infoPattern, httpclienttest.FailedConnection())

	err := newProxy(t, fake).Announce(t.Context(), "example.com/m", "v0.1.0")
	require.ErrorIs(t, err, syscall.ECONNREFUSED)
	assert.Len(t, fake.Matched(infoPattern), 3, "the first attempt and both retries")
}

func TestAnnounceRejectsInvalidPath(t *testing.T) {
	err := newProxy(t, httpclienttest.New(t)).Announce(t.Context(), "bad path", "v0.1.0")
	require.ErrorContains(t, err, "escaping module path")
}
