package httpratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	mathrand "math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/cache"
)

const (
	// maxUpdates bounds the cache updates one decision makes, each retrying a lost swap itself, before it refuses the
	// request as contended.
	maxUpdates = 8

	// minJitter and maxJitter bound the random wait between two cache updates that lost to concurrent writes.
	minJitter = time.Millisecond
	maxJitter = 4 * time.Millisecond

	// keyPrefix starts every bucket's cache key, followed by the limiter's name, a colon and the hashed key.
	keyPrefix = "ratelimit:"

	// hashedKeyLength is the hex characters of the key's SHA-256 a bucket's cache key keeps.
	hashedKeyLength = 32
)

// limiterKind is the kind limiters are declared under, which [Config.Limiters] is checked against.
const limiterKind = "limiter"

// declaredLimiter is the group of limiter names [DeclareLimiter] declares, which [Params.Declared] takes.
const declaredLimiter = `group:"httpratelimit:limiter::supplied"`

// DeclareLimiter declares the limiter name, so [Config.Limiters] may hold an entry for it and handlers may ask
// [Limiters] for it. An empty name, or one holding anything but lowercase letters, digits, "-" and "_", fails startup
// with [ErrInvalidName]. A name declared twice counts once.
func DeclareLimiter(name string) fx.Option {
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	return wiring.Module(
		wiring.Declare(limiterKind, name),
		fx.Supply(fx.Annotate(name, fx.ResultTags(declaredLimiter))),
	)
}

// Params is [New]'s input.
type Params struct {
	fx.In

	// Lifecycle runs the check, when the app starts, for limiters the config sets that no handler asked for.
	Lifecycle fx.Lifecycle

	// Config is the operator's limits.
	Config Config

	// Declared are the limiters handlers may ask for: under fx, those [DeclareLimiter] declares. A name given twice
	// counts once.
	Declared []string `group:"httpratelimit:limiter::supplied"`

	// Caches hands out the cache over the instance [Settings.Store] names. Required when it's set.
	Caches *cache.Caches

	// Cache is the app's default cache, which the buckets live in when [Settings.Store] is empty: under fx, the one
	// cache.Module provides, so a test double replacing it is honoured; without fx, caches.Cache(name) for the
	// instance meant. Required when Settings.Store is empty.
	Cache *cache.Cache

	// Logger logs, at info, each limiter a handler asks for that has no entry, at warn, each entry no handler asked
	// for, and a cache failure, once per run of failures. Nil logs nothing.
	Logger *slog.Logger `optional:"true"`

	// MeterProvider counts decisions by limiter and outcome. Nil counts nothing, never OpenTelemetry's global.
	MeterProvider metric.MeterProvider `optional:"true"`
}

// Limiters hands out a [*Limiter] per declared name, with the limit the operator set for it. It's safe for concurrent
// use.
type Limiters struct {
	declared []string
	limits   map[string]LimitConfig
	fallback LimitConfig
	store    string
	caches   *cache.Caches
	cache    *cache.Cache
	logger   *slog.Logger
	instr    *instruments

	mu       sync.Mutex
	limiters map[string]*Limiter
}

// New returns the [Limiters] of p.Declared over p.Config, keeping their buckets in the cache instance s.Store names,
// or in p.Cache when it's empty. When the app starts it logs, at warn, each entry of p.Config.Limiters no handler
// asked for.
func New(s Settings, p Params) (*Limiters, error) {
	instr, err := newInstruments(p.MeterProvider)
	if err != nil {
		return nil, err
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	l := &Limiters{
		declared: slices.Compact(slices.Sorted(slices.Values(p.Declared))),
		limits:   maps.Clone(p.Config.Limiters),
		fallback: p.Config.Default,
		store:    s.Store,
		caches:   p.Caches,
		cache:    p.Cache,
		logger:   logger,
		instr:    instr,
		limiters: map[string]*Limiter{},
	}

	p.Lifecycle.Append(fx.Hook{OnStart: l.warnUnused})

	return l, nil
}

// Limiter returns the limiter declared as name, matched exactly, the same one for every call with the name. Ask for it
// in a handler's constructor, while the graph is built, so the cache instance opens when the app starts. A name with no
// entry in [Config.Limiters] uses [Config.Default], logged at info the first time it's asked for. It checks the name's
// form first, failing with [ErrInvalidName] for a name that is empty or holds a character other than a lowercase
// letter, a digit, "-" or "_"; then it fails with [ErrUndeclared] for a name no limiter was declared under, naming the
// declared ones, and with the cache's errors for the instance [Settings.Store] names: ErrUndeclared when no instance
// is declared under it, and cache.ErrStarted for a limiter first asked for while the app runs over an instance no
// cache was asked for before.
func (l *Limiters) Limiter(name string) (*Limiter, error) {
	if err := wiring.CheckName(name); err != nil {
		return nil, err //nolint:wrapcheck // fxwiring's error names httpratelimit and the name.
	}

	if _, found := slices.BinarySearch(l.declared, name); !found {
		return nil, l.undeclared(name)
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if limiter, ok := l.limiters[name]; ok {
		return limiter, nil
	}

	c := l.cache

	if l.store != "" {
		var err error

		if c, err = l.caches.Cache(l.store); err != nil {
			return nil, fmt.Errorf("getting the cache Settings.Store names for limiter %s: %w", name, err)
		}
	}

	limit, ok := l.limits[name]

	if !ok {
		limit = l.fallback

		l.logger.Info("rate limiter has no entry, using the default", slog.String("limiter", name))
	}

	limiter := &Limiter{
		name:    name,
		every:   limit.every(),
		burst:   limit.burst(),
		prefix:  keyPrefix + name + ":",
		cache:   c,
		logger:  l.logger,
		counter: l.instr.forLimiter(name),
	}

	l.limiters[name] = limiter

	return limiter, nil
}

// undeclared returns the [ErrUndeclared] error of a limiter asked for under name, naming the declared limiters.
func (l *Limiters) undeclared(name string) error {
	declared := "none declared"

	if len(l.declared) > 0 {
		declared = "declared: " + strings.Join(l.declared, ", ")
	}

	return fmt.Errorf("%w: httpratelimit: no limiter %q is declared; %s", ErrUndeclared, name, declared)
}

// warnUnused logs, at warn, each limiter the config sets that no handler asked for, so a misspelt entry is caught.
func (l *Limiters) warnUnused(context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	names := make([]string, 0, len(l.limits))

	for name := range l.limits {
		if _, asked := l.limiters[name]; !asked {
			names = append(names, name)
		}
	}

	slices.Sort(names)

	for _, name := range names {
		l.logger.Warn("rate limiter set in config but asked for by no handler", slog.String("limiter", name))
	}

	return nil
}

// Limiter is one named token bucket per key, kept in a cache instance. It's safe for concurrent use.
type Limiter struct {
	name    string
	every   time.Duration
	burst   int
	prefix  string
	cache   *cache.Cache
	logger  *slog.Logger
	counter counter

	// failing is set while the cache keeps failing, so the failure is logged once per run.
	failing atomic.Bool
}

// Decision is how a [Limiter] decided a request.
type Decision struct {
	// Allowed reports whether the request may go ahead.
	Allowed bool

	// Limit is the bucket's size, the limiter's burst, or 0 for a request no bucket decided (an empty key).
	Limit int

	// Remaining is the whole tokens left after the request, 0 on a refusal.
	Remaining int

	// RetryAfter is how long until a refused request would be allowed, and 0 for an allowed one.
	RetryAfter time.Duration
}

// Allow takes a token from key's bucket, deciding and writing in one atomic cache update on the store's clock, and
// reports the decision. An empty key is allowed without touching the cache, with a Limit of 0. When updating the bucket
// keeps losing to concurrent requests on the key, it tries again after a short random wait, a bounded number of times,
// then refuses the request with a RetryAfter of the limiter's interval. It fails, counting the failure, when ctx ends,
// returning ctx's error, and when the cache fails, logging the failure at warn once per run of failures; the caller
// decides whether to let the request through.
func (l *Limiter) Allow(ctx context.Context, key string) (Decision, error) {
	if key == "" {
		l.counter.count(ctx, outcomeUnlimited)

		return Decision{Allowed: true}, nil
	}

	sum := sha256.Sum256([]byte(key))
	cacheKey := l.prefix + hex.EncodeToString(sum[:hashedKeyLength/2])

	for attempt := range maxUpdates {
		if attempt > 0 {
			if err := wait(ctx); err != nil {
				l.counter.count(ctx, outcomeError)

				return Decision{}, err
			}
		}

		var d decision

		_, err := cache.Update(ctx, l.cache, cacheKey, func(_ uint64, ttl time.Duration, _ bool) (uint64, time.Duration,
			bool,
		) {
			d = decide(ttl, l.every, l.burst)

			// A fresh random value per write makes every concurrent swap on the key fail, even one that only moved the
			// lifetime, and even across the key expiring and being recreated.
			return mathrand.Uint64(), d.next, d.allowed //nolint:gosec // Telling writes apart needs no unpredictability.
		})

		switch {
		case errors.Is(err, cache.ErrContended):
			continue
		case err != nil:
			return Decision{}, l.failed(ctx, err)
		}

		l.failing.Store(false)

		if !d.allowed {
			l.counter.count(ctx, outcomeLimited)

			return Decision{Limit: l.burst, RetryAfter: d.retryAfter}, nil
		}

		l.counter.count(ctx, outcomeAllowed)

		return Decision{Allowed: true, Limit: l.burst, Remaining: d.remaining}, nil
	}

	l.counter.count(ctx, outcomeContended)

	return Decision{Limit: l.burst, RetryAfter: l.every}, nil
}

// failed counts a failed decision and returns its error, logging a cache failure at warn once per run of failures
// rather than an ended context.
func (l *Limiter) failed(ctx context.Context, err error) error {
	l.counter.count(ctx, outcomeError)

	if ctx.Err() != nil {
		return ctx.Err()
	}

	if !l.failing.Swap(true) {
		l.logger.WarnContext(ctx, "rate limiter cache failing, letting requests through",
			slog.String("limiter", l.name), slog.String("error", err.Error()))
	}

	return fmt.Errorf("deciding rate limit %s: %w", l.name, err)
}

// wait waits a random time between minJitter and maxJitter, or until ctx ends, returning its error.
func wait(ctx context.Context) error {
	//nolint:gosec // Spreading retries needs no unpredictability.
	timer := time.NewTimer(minJitter + mathrand.N(maxJitter-minJitter+1))
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
