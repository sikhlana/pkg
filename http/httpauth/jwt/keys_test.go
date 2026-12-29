package jwt_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/http/httpauth"
	"go.saifmahmud.name/pkg/http/httpauth/jwt"
	"go.saifmahmud.name/pkg/http/httpproblem"
)

const iss = "https://auth.example.com"

func TestIssuerUnavailableUntilItsKeysAreFirstFetched(t *testing.T) {
	t.Parallel()

	p := newDownProvider(t)
	key := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, key.key)

	transport := &counting{}
	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, fast(),
		&http.Client{Transport: transport, Timeout: time.Second})
	s := newServer(httpauth.Required(jwt.Claims[principal](a.verifier(t, "auth"))).Middleware())

	started := time.Now()

	a.start(t)

	assert.Less(t, time.Since(started), time.Second, "startup doesn't wait for the JWKS")

	err := a.verifiers.Ready(t.Context())
	require.ErrorIs(t, err, jwt.ErrUnavailable)
	require.ErrorContains(t, err, "auth")

	token := key.sign(t, claims(iss, "sites-api", time.Hour))
	rec := s.get(t, token)

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.GreaterOrEqual(t, retryAfter(t, rec), 1)
	assert.Empty(t, rec.Header().Values("WWW-Authenticate"), "a token that can't be checked isn't refused")

	var problem httpproblem.Details

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
	assert.NotContains(t, problem.Detail, "auth", "the problem names nothing internal")
	assert.NotContains(t, problem.Detail, p.url)

	require.Eventually(t, func() bool { return transport.requests.Load() >= 3 }, 5*time.Second, time.Millisecond,
		"the first fetch is retried")

	p.up(t)
	a.ready(t)

	require.Equal(t, http.StatusNoContent, s.get(t, token).Code)
	assert.Equal(t, &principal{Subject: "user-42"}, s.seen.Load())
	assert.Equal(t, 1, a.logs.count("level=WARN", "jwks fetch failing"), "a run of failures is logged once")
	assert.Equal(t, 1, a.logs.count("level=INFO", "jwks fetch recovered"))
}

func TestFetchedIssuerSurvivesFailedRefreshes(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	cached := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, cached.key)

	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, fast(), nil)
	s := newServer(httpauth.Required(jwt.Claims[principal](a.verifier(t, "auth"))).Middleware())

	a.start(t)
	a.ready(t)

	p.fail(http.StatusInternalServerError)

	unknown := newKey(t, jwa.ES256(), "k2", true)
	rec := s.get(t, unknown.sign(t, claims(iss, "sites-api", time.Hour)))

	require.Equal(t, http.StatusServiceUnavailable, rec.Code, "the refresh for an unknown key ID failed")

	assert.Equal(t, http.StatusNoContent, s.get(t, cached.sign(t, claims(iss, "sites-api", time.Hour))).Code,
		"a cached key still verifies")
	require.NoError(t, a.verifiers.Ready(t.Context()), "the issuer stays ready")
	assert.Equal(t, 1, a.logs.count("level=WARN", "jwks fetch failing"))
}

func TestFailedScheduledRefreshKeepsTheKeys(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	p.setCacheControl("max-age=3600")

	cached := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, cached.key)

	ti := fast()
	ti.MinInterval = time.Second
	ti.MaxInterval = time.Second

	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, ti, nil)
	s := newServer(httpauth.Required(jwt.Claims[principal](a.verifier(t, "auth"))).Middleware())

	a.start(t)
	a.ready(t)

	p.fail(http.StatusServiceUnavailable)

	require.Eventually(t, func() bool { return a.logs.count("level=WARN", "jwks fetch failing") == 1 },
		10*time.Second, 10*time.Millisecond, "the scheduled refresh's failure is logged")

	assert.Equal(t, http.StatusNoContent, s.get(t, cached.sign(t, claims(iss, "sites-api", time.Hour))).Code)
	require.NoError(t, a.verifiers.Ready(t.Context()))

	p.fail(0)

	require.Eventually(t, func() bool { return a.logs.count("level=INFO", "jwks fetch recovered") == 1 },
		10*time.Second, 10*time.Millisecond)
	assert.Equal(t, 1, a.logs.count("level=WARN", "jwks fetch failing"), "a run of failures is logged once")
}

func TestRemovedKeyStopsVerifyingAtTheNextScheduledRefresh(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	p.setCacheControl("max-age=3600")

	removed, kept := newKey(t, jwa.ES256(), "k1", true), newKey(t, jwa.ES256(), "k2", true)
	p.publish(t, removed.key)
	p.publish(t, kept.key)

	ti := fast()
	ti.MinInterval = time.Second
	ti.MaxInterval = 2 * time.Second

	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, ti, nil)
	s := newServer(httpauth.Required(jwt.Claims[principal](a.verifier(t, "auth"))).Middleware())

	a.start(t)
	a.ready(t)

	token := removed.sign(t, claims(iss, "sites-api", time.Hour))
	require.Equal(t, http.StatusNoContent, s.get(t, token).Code)

	p.remove("k1")

	require.Eventually(t, func() bool { return s.get(t, token).Code == http.StatusUnauthorized }, 10*time.Second,
		50*time.Millisecond, "the maximum interval caps the cache headers' 3600s")
	assert.Equal(t, http.StatusNoContent, s.get(t, kept.sign(t, claims(iss, "sites-api", time.Hour))).Code)
}

func TestRotatedKeyIsFetchedOnce(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	old := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, old.key)

	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, fast(), nil)
	s := newServer(httpauth.Required(jwt.Claims[principal](a.verifier(t, "auth"))).Middleware())

	a.start(t)
	a.ready(t)

	before := p.fetches.Load()
	rotated := newKey(t, jwa.ES256(), "k2", true)
	p.publish(t, rotated.key)

	require.Equal(t, http.StatusNoContent, s.get(t, rotated.sign(t, claims(iss, "sites-api", time.Hour))).Code)
	assert.Equal(t, before+1, p.fetches.Load(), "the JWKS is fetched again")

	for _, kid := range []string{"made-up-1", "made-up-2", "made-up-3"} {
		rec := s.get(t, old.signWithKeyID(t, claims(iss, "sites-api", time.Hour), kid))

		assert.Equal(t, http.StatusUnauthorized, rec.Code, kid)
		assert.Equal(t, []string{`Bearer error="invalid_token"`}, rec.Header().Values("WWW-Authenticate"), kid)
	}

	assert.Equal(t, before+1, p.fetches.Load(), "made-up key IDs within the window fetch nothing")
}

func TestFailedRefreshAnswers503ForTheRestOfTheWindow(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	key := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, key.key)

	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, fast(), nil)
	s := newServer(httpauth.Required(jwt.Claims[principal](a.verifier(t, "auth"))).Middleware())

	a.start(t)
	a.ready(t)

	p.fail(http.StatusBadGateway)

	before := p.fetches.Load()
	rec := s.get(t, key.signWithKeyID(t, claims(iss, "sites-api", time.Hour), "unknown-1"))

	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, before+1, p.fetches.Load())
	assert.Equal(t, 60, retryAfter(t, rec), "the window's end, rounded up")

	rec = s.get(t, key.signWithKeyID(t, claims(iss, "sites-api", time.Hour), "unknown-2"))

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Positive(t, retryAfter(t, rec))
	assert.Equal(t, before+1, p.fetches.Load(), "the JWKS isn't fetched again within the window")
	assert.Equal(t, 1, a.logs.count("level=WARN", "jwks fetch failing"), "the failed refresh is logged")
}

func TestCancelledRequestDoesNotRecordAFailure(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	old := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, old.key)

	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, fast(), nil)
	auth := jwt.Claims[principal](a.verifier(t, "auth"))
	s := newServer(httpauth.Required(auth).Middleware())

	a.start(t)
	a.ready(t)

	rotated := newKey(t, jwa.ES256(), "k2", true)
	p.publish(t, rotated.key)

	token := rotated.sign(t, claims(iss, "sites-api", time.Hour))
	before := p.fetches.Load()
	release := p.holdFetches()

	t.Cleanup(release)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() {
		_, err := auth.Authenticate(ctx, token)

		done <- err
	}()

	require.Eventually(t, func() bool { return p.fetches.Load() == before+1 }, 5*time.Second, time.Millisecond,
		"the refresh is in flight")

	cancel()

	require.ErrorIs(t, <-done, context.Canceled, "the request stops waiting when its context ends")

	release()

	require.Eventually(t, func() bool { return s.get(t, token).Code == http.StatusNoContent }, 5*time.Second,
		time.Millisecond, "the refresh finished for the next request")

	rec := s.get(t, old.signWithKeyID(t, claims(iss, "sites-api", time.Hour), "made-up"))

	assert.Equal(t, http.StatusUnauthorized, rec.Code, "the refresh's own success is kept, not the cancellation")
	assert.Equal(t, before+1, p.fetches.Load())
	assert.Zero(t, a.logs.count("level=WARN"), "nothing failed")
}

// hanging is a transport serving keys as a JWKS, except that a fetch it's told to hang never gets an answer: it ends
// with the request's context.
type hanging struct {
	keys atomic.Pointer[jwk.Set]
	hang atomic.Bool
}

// serve makes every later fetch answer the public keys of keys.
func (h *hanging) serve(t *testing.T, keys ...signer) {
	t.Helper()

	set := jwk.NewSet()

	for _, k := range keys {
		pub, err := k.key.PublicKey()
		require.NoError(t, err)
		require.NoError(t, set.AddKey(pub))
	}

	h.keys.Store(&set)
}

// RoundTrip answers req, or hangs once after hang is set.
func (h *hanging) RoundTrip(req *http.Request) (*http.Response, error) {
	if h.hang.Swap(false) {
		<-req.Context().Done()

		return nil, req.Context().Err()
	}

	body, err := json.Marshal(*h.keys.Load())
	if err != nil {
		return nil, err
	}

	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(body)),
		Request:    req,
	}, nil
}

func TestHungFetchDoesNotStopTheRefreshes(t *testing.T) {
	t.Parallel()

	issuers := map[string]jwt.IssuerConfig{
		"auth": {JWKSURL: "https://auth.example.com/jwks", Issuer: iss, Audiences: []string{"sites-api"}},
	}
	removed, kept := newKey(t, jwa.ES256(), "k1", true), newKey(t, jwa.ES256(), "k2", true)

	t.Run("the first", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			h := &hanging{}
			h.serve(t, kept)
			h.hang.Store(true)

			a := newApp(t, issuers, jwt.DefaultTimings(), &http.Client{Transport: h})
			a.verifier(t, "auth")
			a.start(t)

			time.Sleep(time.Minute)

			require.NoError(t, a.verifiers.Ready(t.Context()), "the first fetch is retried")
			assert.Equal(t, 1, a.logs.count("level=WARN", "jwks fetch failing"))
		})
	})

	t.Run("a scheduled one", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			h := &hanging{}
			h.serve(t, removed, kept)

			a := newApp(t, issuers, jwt.DefaultTimings(), &http.Client{Transport: h})
			auth := jwt.Claims[principal](a.verifier(t, "auth"))
			a.start(t)
			synctest.Wait()

			token := removed.sign(t, claims(iss, "sites-api", 48*time.Hour))
			_, err := auth.Authenticate(t.Context(), token)
			require.NoError(t, err)

			h.serve(t, kept)
			h.hang.Store(true)
			time.Sleep(time.Hour + time.Minute)

			_, err = auth.Authenticate(t.Context(), token)

			require.ErrorIs(t, err, httpauth.ErrInvalidToken, "the removed key stopped verifying")
			assert.Equal(t, 1, a.logs.count("level=WARN", "jwks fetch failing"))
		})
	})

	// The forced refresh a token with an unknown key ID waits for ends when the client's timeout does.
	for name, timeouts := range map[string]struct{ client, want time.Duration }{
		"a forced one":                          {client: 0, want: 10 * time.Second},
		"a forced one, with a client's timeout": {client: 15 * time.Second, want: 15 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				h := &hanging{}
				h.serve(t, kept)

				client := &http.Client{Transport: h, Timeout: timeouts.client}
				a := newApp(t, issuers, jwt.DefaultTimings(), client)
				auth := jwt.Claims[principal](a.verifier(t, "auth"))
				a.start(t)
				synctest.Wait()

				h.hang.Store(true)

				rotated := newKey(t, jwa.ES256(), "k3", true)
				token := rotated.sign(t, claims(iss, "sites-api", time.Hour))
				started := time.Now()

				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()

				_, err := auth.Authenticate(ctx, token)

				require.ErrorIs(t, err, jwt.ErrUnavailable)
				assert.Equal(t, timeouts.want, time.Since(started))
				assert.Equal(t, timeouts.client, client.Timeout, "the supplied client is left as it was")

				h.serve(t, kept, rotated)
				time.Sleep(time.Minute)

				_, err = auth.Authenticate(t.Context(), token)
				require.NoError(t, err, "a later token forces another refresh")
			})
		})
	}
}

func TestConcurrentUnknownKeyIDsShareOneFetch(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	old := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, old.key)

	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, fast(), nil)
	s := newServer(httpauth.Required(jwt.Claims[principal](a.verifier(t, "auth"))).Middleware())

	a.start(t)
	a.ready(t)

	rotated := newKey(t, jwa.ES256(), "k2", true)
	p.publish(t, rotated.key)

	token := rotated.sign(t, claims(iss, "sites-api", time.Hour))
	before := p.fetches.Load()
	release := p.holdFetches()

	t.Cleanup(release)

	const requests = 20

	codes := make(chan int, requests)

	var wg sync.WaitGroup

	for range requests {
		wg.Go(func() { codes <- s.get(t, token).Code })
	}

	require.Eventually(t, func() bool { return p.fetches.Load() == before+1 }, 5*time.Second, time.Millisecond)

	release()
	wg.Wait()
	close(codes)

	for code := range codes {
		assert.Equal(t, http.StatusNoContent, code)
	}

	assert.Equal(t, before+1, p.fetches.Load(), "every miss shared one fetch")
}

func TestIssuersSharingAJWKSFetchItOnce(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	key := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, key.key)

	a := newApp(t, map[string]jwt.IssuerConfig{
		"google":        issuer(p, "accounts.google.com"),
		"google-legacy": issuer(p, "https://accounts.google.com"),
	}, fast(), nil)
	s := newServer(httpauth.Required(
		jwt.Claims[principal](a.verifier(t, "google")),
		jwt.Claims[principal](a.verifier(t, "google-legacy")),
	).Middleware())

	a.start(t)
	a.ready(t)

	for _, spelling := range []string{"accounts.google.com", "https://accounts.google.com"} {
		assert.Equal(t, http.StatusNoContent, s.get(t, key.sign(t, claims(spelling, "sites-api", time.Hour))).Code,
			spelling)
	}

	assert.Equal(t, int32(1), p.fetches.Load(), "the shared JWKS is fetched once")
}

func TestStoppedVerifiersFetchNothing(t *testing.T) {
	t.Parallel()

	p := newProvider(t)
	key := newKey(t, jwa.ES256(), "k1", true)
	p.publish(t, key.key)

	a := newApp(t, map[string]jwt.IssuerConfig{"auth": issuer(p, iss)}, fast(), nil)
	auth := jwt.Claims[principal](a.verifier(t, "auth"))

	a.lc.RequireStart()
	a.ready(t)
	a.lc.RequireStop()

	before := p.fetches.Load()

	_, err := auth.Authenticate(t.Context(), key.signWithKeyID(t, claims(iss, "sites-api", time.Hour), "unknown"))

	require.ErrorIs(t, err, jwt.ErrUnavailable, "an unknown key ID can't be checked once stopped")
	assert.Equal(t, before, p.fetches.Load())

	_, err = auth.Authenticate(t.Context(), key.sign(t, claims(iss, "sites-api", time.Hour)))

	require.NoError(t, err, "the keys fetched still verify")
}
