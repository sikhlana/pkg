package jwt

import (
	"context"
	"fmt"
	"log/slog"
	mathrand "math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lestrrat-go/httprc/v3"
	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
)

// timings are the waits the verifiers keep, shortened in tests.
type timings struct {
	// minBackoff and maxBackoff bound the wait between two tries of a JWKS's first fetch.
	minBackoff time.Duration
	maxBackoff time.Duration

	// minInterval and maxInterval clamp the interval a JWKS response's caching headers ask for between scheduled
	// refreshes.
	minInterval time.Duration
	maxInterval time.Duration

	// unknownKeyWindow is how long the outcome of a refresh for an unknown key ID stands before another is fetched.
	unknownKeyWindow time.Duration
}

// defaultTimings returns the timings outside tests.
func defaultTimings() timings {
	return timings{
		minBackoff:       time.Second,
		maxBackoff:       30 * time.Second,
		minInterval:      5 * time.Minute,
		maxInterval:      time.Hour,
		unknownKeyWindow: time.Minute,
	}
}

// keySet is one fetched JWKS: its usable keys, the asymmetric signing keys, by key ID, and every key ID it holds.
type keySet struct {
	byKeyID map[string][]jwk.Key
	ids     map[string]bool
}

// keySource is one JWKS URL's keys: an httprc resource the verifiers' httprc client keeps current, the usable keys of
// its last good fetch, the forced refreshes for unknown key IDs, and its run of failures. Every issuer sharing the URL
// shares it.
type keySource struct {
	url      string
	issuers  []string
	timings  timings
	logger   *slog.Logger
	resource *httprc.ResourceBase[jwk.Set]

	// ctx and ctrl are the verifiers' own context and httprc controller, set when the app starts, before any fetch.
	// The refreshes run under ctx rather than a request's, since they outlive the requests that ask for them.
	ctx  context.Context
	ctrl httprc.Controller
	wg   *sync.WaitGroup

	// current is the usable keys of the last good fetch, nil until the first.
	current atomic.Pointer[keySet]

	// failing is set while fetches keep failing, so a run of failures is logged once.
	failing atomic.Bool

	mu      sync.Mutex
	nextTry time.Time
	forced  *refresh

	// stopped is set once the verifiers stop, so no refresh starts while they wait for the running ones to end.
	stopped bool
}

// refresh is one forced refresh for an unknown key ID.
type refresh struct {
	started time.Time
	done    chan struct{}

	// err is the refresh's outcome, set before done is closed.
	err error
}

// newKeySource returns the keys of the JWKS at url, fetched through client.
func newKeySource(url string, client *http.Client, logger *slog.Logger, t timings) (*keySource, error) {
	s := &keySource{url: url, timings: t, logger: logger}

	r, err := httprc.NewResource[jwk.Set](url, httprc.TransformFunc[jwk.Set](s.transform),
		httprc.WithHTTPClient(&sourceClient{keys: s, client: client}),
		httprc.WithMinInterval(t.minInterval),
		httprc.WithMaxInterval(t.maxInterval),
	)
	if err != nil {
		return nil, fmt.Errorf("creating jwks resource %s: %w", url, err)
	}

	// httprc fetches a resource as soon as it's added; the first fetch is fetchFirst's instead.
	r.SetNext(time.Now().Add(t.maxInterval))

	s.resource = r

	return s, nil
}

// start adds the source to ctrl without waiting for a fetch, then fetches it in the background until the first
// success. Nothing the source starts outlives ctx.
func (s *keySource) start(ctx context.Context, ctrl httprc.Controller, wg *sync.WaitGroup) error {
	s.ctx, s.ctrl, s.wg = ctx, ctrl, wg

	slices.Sort(s.issuers)

	if err := ctrl.Add(ctx, s.resource, httprc.WithWaitReady(false)); err != nil {
		return fmt.Errorf("adding jwks %s: %w", s.url, err)
	}

	wg.Go(s.fetchFirst)

	return nil
}

// fetchFirst forces a refresh until the first succeeds, waiting a jittered backoff from minBackoff, doubling up to
// maxBackoff, between tries. After that httprc's schedule keeps the keys current.
func (s *keySource) fetchFirst() {
	backoff := s.timings.minBackoff

	s.setNextTry(time.Now())

	for s.current.Load() == nil {
		err := s.ctrl.Refresh(s.ctx, s.url)

		if s.ctx.Err() != nil {
			return
		}

		if err == nil {
			continue
		}

		s.failed(s.ctx, err)

		//nolint:gosec // Spreading retries needs no unpredictability.
		wait := backoff/2 + mathrand.N(backoff/2+1)

		s.setNextTry(time.Now().Add(wait))

		timer := time.NewTimer(wait)

		select {
		case <-s.ctx.Done():
			timer.Stop()

			return
		case <-timer.C:
		}

		backoff = min(2*backoff, s.timings.maxBackoff)
	}
}

// setNextTry records when fetchFirst next tries.
func (s *keySource) setNextTry(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.nextTry = t
}

// untilNextTry returns how long until fetchFirst next tries.
func (s *keySource) untilNextTry() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()

	return time.Until(s.nextTry)
}

// refreshUnknown forces a refresh of the keys for a token whose key ID they don't hold and returns its outcome, with
// the end of the window it stands for. A refresh started less than unknownKeyWindow ago, or still in flight, is
// shared rather than repeated, so made-up key IDs can't make the issuer's keys be fetched more than once per window.
// The refresh runs under the verifiers' own context, so it finishes, and its outcome counts, whether or not the
// request waits: once ctx ends first, refreshUnknown returns ctx's error.
func (s *keySource) refreshUnknown(ctx context.Context) (time.Time, error) {
	s.mu.Lock()

	if s.stopped {
		s.mu.Unlock()

		return time.Now(), s.ctx.Err()
	}

	r := s.forced

	if r == nil || !r.inFlight() && time.Since(r.started) >= s.timings.unknownKeyWindow {
		r = &refresh{started: time.Now(), done: make(chan struct{})}
		s.forced = r

		s.wg.Go(func() { s.runRefresh(r) })
	}

	s.mu.Unlock()

	windowEnd := r.started.Add(s.timings.unknownKeyWindow)

	select {
	case <-ctx.Done():
		return windowEnd, ctx.Err()
	case <-r.done:
		return windowEnd, r.err
	}
}

// stop keeps refreshUnknown from starting another refresh.
func (s *keySource) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.stopped = true
}

// runRefresh forces r's refresh and records its outcome.
func (s *keySource) runRefresh(r *refresh) {
	err := s.ctrl.Refresh(s.ctx, s.url)

	if err != nil && s.ctx.Err() == nil {
		s.failed(s.ctx, err)
	}

	r.err = err

	close(r.done)
}

// inFlight reports whether the refresh hasn't finished.
func (r *refresh) inFlight() bool {
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

// transform parses a fetched JWKS as jwk.Transformer does, keeps its usable keys and records the success.
func (s *keySource) transform(ctx context.Context, res *http.Response) (jwk.Set, error) {
	set, err := jwk.Transformer{}.Transform(ctx, res)
	if err != nil {
		return nil, &fetchError{keys: s, err: err}
	}

	keys, asymmetric := usable(set)

	if asymmetric == 0 {
		s.logger.WarnContext(ctx, "jwks holds no asymmetric key, so no token of its issuers verifies",
			slog.String("url", s.url), slog.String("issuers", strings.Join(s.issuers, ",")))
	}

	s.current.Store(keys)

	if s.failing.Swap(false) {
		s.logger.InfoContext(ctx, "jwks fetch recovered",
			slog.String("url", s.url), slog.String("issuers", strings.Join(s.issuers, ",")))
	}

	return set, nil
}

// failed records a failed fetch, logging it at warn when it starts a run of failures.
func (s *keySource) failed(ctx context.Context, err error) {
	if !s.failing.Swap(true) {
		s.logger.WarnContext(ctx, "jwks fetch failing, keeping the last keys fetched",
			slog.String("url", s.url), slog.String("issuers", strings.Join(s.issuers, ",")),
			slog.String("error", err.Error()))
	}
}

// sourceClient fetches one source's JWKS through an HTTP client, failing a response other than 200 OK, and marks each
// failure as the source's, so the verifiers' error sink can tell which URL failed.
type sourceClient struct {
	keys   *keySource
	client *http.Client
}

// Do sends req.
func (c *sourceClient) Do(req *http.Request) (*http.Response, error) {
	res, err := c.client.Do(req) //nolint:gosec // httprc builds req for the operator's configured JWKS URL.
	if err != nil {
		return nil, &fetchError{keys: c.keys, err: err}
	}

	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()

		return nil, &fetchError{
			keys: c.keys,
			err:  fmt.Errorf("%w: %d", httprc.ErrUnexpectedStatusCode(), res.StatusCode),
		}
	}

	return res, nil
}

// usable returns set's key IDs and usable keys, asymmetric keys with a key ID meant for signatures, and how many
// asymmetric keys it holds. Symmetric keys are never used: a JWKS is public.
func usable(set jwk.Set) (*keySet, int) {
	keys := &keySet{byKeyID: map[string][]jwk.Key{}, ids: map[string]bool{}}
	asymmetric := 0

	for i := range set.Len() {
		key, _ := set.Key(i)
		kid, _ := key.KeyID()

		if kid != "" {
			keys.ids[kid] = true
		}

		if !isAsymmetric(key.KeyType()) {
			continue
		}

		asymmetric++

		if use, _ := key.KeyUsage(); kid == "" || use != "" && use != jwk.ForSignature.String() {
			continue
		}

		keys.byKeyID[kid] = append(keys.byKeyID[kid], key)
	}

	return keys, asymmetric
}

// isAsymmetric reports whether kty is a key type a JWKS's keys verify signatures with: RSA, EC or OKP.
func isAsymmetric(kty jwa.KeyType) bool {
	return kty == jwa.RSA() || kty == jwa.EC() || kty == jwa.OKP()
}

// suits reports whether a token's alg suits key: one of the algorithms of the key's type, and the key's own alg when
// it states one. none and the HMAC algorithms suit no key.
func suits(alg jwa.SignatureAlgorithm, key jwk.Key) bool {
	var algs []jwa.SignatureAlgorithm

	switch key.KeyType() {
	case jwa.RSA():
		algs = []jwa.SignatureAlgorithm{jwa.RS256(), jwa.RS384(), jwa.RS512(), jwa.PS256(), jwa.PS384(), jwa.PS512()}
	case jwa.EC():
		algs = []jwa.SignatureAlgorithm{jwa.ES256(), jwa.ES384(), jwa.ES512()}
	case jwa.OKP():
		algs = []jwa.SignatureAlgorithm{jwa.EdDSA(), jwa.EdDSAEd25519()}
	}

	if !slices.Contains(algs, alg) {
		return false
	}

	own, ok := key.Algorithm()

	return !ok || own.String() == alg.String()
}
