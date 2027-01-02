package jwt

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lestrrat-go/httprc/v3"
	"github.com/lestrrat-go/httprc/v3/errsink"
	"github.com/lestrrat-go/jwx/v3/jws"
	jwxjwt "github.com/lestrrat-go/jwx/v3/jwt"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpauth"
)

// defaultTimeout bounds a JWKS fetch when no HTTP client with a timeout of its own is supplied.
const defaultTimeout = 10 * time.Second

// schemePrefix starts the name of a verifier's security scheme, followed by its issuer's declared name.
const schemePrefix = "jwt."

// scheme is a verifier's OpenAPI Security Scheme Object: an HTTP bearer token in the JWT format.
const scheme = `{"type":"http","scheme":"bearer","bearerFormat":"JWT"}`

// Params is [New]'s input.
type Params struct {
	fx.In

	// Lifecycle starts the JWKS fetches when the app starts, and stops them when it stops.
	Lifecycle fx.Lifecycle

	// Config holds each issuer's entry.
	Config Config

	// Declared holds the settings of each issuer declared, by its name: under fx, those [DeclareIssuer] declares.
	// [Verifiers.Verifier] hands out a verifier only for a declared issuer.
	Declared map[string]IssuerSettings `name:"httpauth/jwt:issuers::declared"`

	// Logger logs, at warn, each entry no handler asked for, the first failure of each run of failed fetches and a
	// JWKS holding no asymmetric key, and at info each recovery. Nil logs nothing.
	Logger *slog.Logger `optional:"true"`

	// HTTPClient fetches the JWKS, such as httpclient's instrumented client or one trusting a private CA. Nil means a
	// client with a 10-second timeout, and a client without a timeout is copied and given the same one.
	HTTPClient *http.Client `name:"httpauth/jwt:http_client" optional:"true"`
}

// Verifiers hands out a [Verifier] per declared issuer, and keeps the JWKS of every issuer asked for current. It's safe
// for concurrent use.
type Verifiers struct {
	issuers  map[string]IssuerConfig
	declared map[string]IssuerSettings
	client   *http.Client
	logger   *slog.Logger
	timings  timings

	mu        sync.Mutex
	started   bool
	verifiers map[string]*Verifier
	sources   map[string]*keySource

	cancel context.CancelFunc
	ctrl   httprc.Controller
	wg     sync.WaitGroup
}

// New returns the Verifiers of p.Declared's issuers, over their entries in p.Config. When the app starts, it logs, at
// warn, each issuer no handler asked for, when at least one was asked for, and starts fetching the JWKS of each one
// asked for without waiting for it. When the app stops, it stops fetching. An app that asks for no verifier fetches
// nothing.
func New(p Params) *Verifiers {
	return newVerifiers(p, defaultTimings())
}

// newVerifiers returns the Verifiers of p.Declared's issuers, keeping t.
func newVerifiers(p Params, t timings) *Verifiers {
	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	var client http.Client

	if p.HTTPClient != nil {
		client = *p.HTTPClient
	}

	// Without a deadline, a fetch that never gets an answer would stop the scheduled refreshes of its JWKS.
	client.Timeout = cmp.Or(client.Timeout, defaultTimeout)

	v := &Verifiers{
		issuers:   maps.Clone(p.Config.Issuers),
		declared:  maps.Clone(p.Declared),
		client:    &client,
		logger:    logger,
		timings:   t,
		verifiers: map[string]*Verifier{},
		sources:   map[string]*keySource{},
	}

	p.Lifecycle.Append(fx.StartStopHook(v.start, v.stop))

	return v
}

// Verifier returns the verifier of the issuer declared as name, matched exactly, the same one for every call with the
// name. Ask for it in a handler's constructor, while the graph is built, so its JWKS is fetched when the app starts.
// It checks the name's form first, failing with [ErrInvalidName] for a name that is empty or holds a character other
// than a lowercase letter, a digit, "-" or "_"; then it fails with [ErrStarted] once the app has started, with
// [ErrUndeclared] for a name no issuer was declared under, naming the declared ones, with [ErrUnconfiguredIssuer] for
// a declared issuer with no entry in [Config.Issuers], and with an error naming IssuerSettings.Leeway for a negative
// leeway.
func (v *Verifiers) Verifier(name string) (*Verifier, error) {
	if err := wiring.CheckName(name); err != nil {
		return nil, err
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if v.started {
		return nil, ErrStarted
	}

	if verifier, ok := v.verifiers[name]; ok {
		return verifier, nil
	}

	settings, ok := v.declared[name]

	if !ok {
		return nil, v.undeclared(name)
	}

	if err := settings.check(); err != nil {
		return nil, fmt.Errorf("validating settings of issuer %q: %w", name, err)
	}

	issuer, ok := v.issuers[name]

	if !ok {
		return nil, unconfigured(name)
	}

	source, ok := v.sources[issuer.JWKSURL]

	if !ok {
		var err error

		if source, err = newKeySource(issuer.JWKSURL, v.client, v.logger, v.timings); err != nil {
			return nil, err
		}

		v.sources[issuer.JWKSURL] = source
	}

	source.issuers = append(source.issuers, name)

	verifier := &Verifier{
		name:      name,
		issuer:    issuer.Issuer,
		audiences: slices.Clone(issuer.Audiences),
		leeway:    settings.Leeway,
		keys:      source,
	}

	v.verifiers[name] = verifier

	return verifier, nil
}

// undeclared returns the [ErrUndeclared] error of a verifier asked for under name, naming the declared issuers.
func (v *Verifiers) undeclared(name string) error {
	declared := "none declared"

	if len(v.declared) > 0 {
		declared = "declared: " + strings.Join(slices.Sorted(maps.Keys(v.declared)), ", ")
	}

	return fmt.Errorf("%w: httpauth/jwt: verifier %q names no declared issuer; %s", ErrUndeclared, name, declared)
}

// Ready reports whether the JWKS of every issuer asked for has been fetched, failing with [ErrUnavailable], naming
// each issuer whose JWKS never has. It passes when none was asked for, and once an issuer's JWKS has been fetched it
// stays ready through failed refreshes, which keep the last keys fetched. It has httphealth's CheckFunc shape: wire it
// as a readiness check, never a liveness one, since a restart doesn't bring an identity provider back.
func (v *Verifiers) Ready(context.Context) error {
	v.mu.Lock()

	var names []string

	for name, verifier := range v.verifiers {
		if verifier.keys.current.Load() == nil {
			names = append(names, name)
		}
	}

	v.mu.Unlock()

	if len(names) == 0 {
		return nil
	}

	slices.Sort(names)

	return fmt.Errorf("%w: %s", ErrUnavailable, strings.Join(names, ", "))
}

// start warns about the entries no handler asked for, then starts fetching the JWKS of each issuer asked for, under a
// context of the verifiers' own that lasts until stop.
func (v *Verifiers) start(ctx context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.started = true

	if len(v.verifiers) == 0 {
		return nil
	}

	v.warnUnused(ctx)

	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))

	ctrl, err := httprc.NewClient(httprc.WithErrorSink(errsink.NewFunc(v.sink))).Start(runCtx)
	if err != nil {
		cancel()

		return fmt.Errorf("starting jwks client: %w", err)
	}

	v.cancel, v.ctrl = cancel, ctrl

	for _, url := range slices.Sorted(maps.Keys(v.sources)) {
		if err = v.sources[url].start(runCtx, ctrl, &v.wg); err != nil {
			return errors.Join(err, v.shutdown(ctx))
		}
	}

	return nil
}

// stop stops fetching.
func (v *Verifiers) stop(ctx context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.cancel == nil {
		return nil
	}

	return v.shutdown(ctx)
}

// shutdown cancels the verifiers' context, waits for their refreshes to end and stops the httprc client.
func (v *Verifiers) shutdown(ctx context.Context) error {
	v.cancel()

	for _, source := range v.sources {
		source.stop()
	}

	v.wg.Wait()

	if err := v.ctrl.ShutdownContext(ctx); err != nil {
		return fmt.Errorf("stopping jwks client: %w", err)
	}

	return nil
}

// warnUnused logs, at warn, each issuer with an entry that no handler asked for, so a leftover issuer is noticed.
func (v *Verifiers) warnUnused(ctx context.Context) {
	var names []string

	for name := range v.issuers {
		if _, asked := v.verifiers[name]; !asked {
			names = append(names, name)
		}
	}

	slices.Sort(names)

	for _, name := range names {
		v.logger.WarnContext(ctx, "jwt issuer set in config but asked for by no handler", slog.String("issuer", name))
	}
}

// sink records a scheduled fetch's failure, which httprc reports here, against its source.
func (v *Verifiers) sink(ctx context.Context, err error) {
	if fe, ok := errors.AsType[*fetchError](err); ok && ctx.Err() == nil {
		fe.keys.failed(ctx, err)
	}
}

// Verifier verifies the JWTs of one declared issuer, against the asymmetric keys of its JWKS. Turn it into
// an httpauth.Authenticator with [Verifier.Claims] or [Verifier.Resolve]. It's safe for concurrent use.
type Verifier struct {
	name      string
	issuer    string
	audiences []string
	leeway    time.Duration
	keys      *keySource
}

// Claims returns an authenticator of v's tokens that decodes each verified token's claims straight into T, ignoring
// unknown members and leaving missing ones zero, so T names the claims it wants with json tags.
func (v *Verifier) Claims[T any]() httpauth.Authenticator[T] {
	return v.Resolve(func(_ context.Context, claims T) (T, error) { return claims, nil })
}

// Resolve returns an authenticator of v's tokens that decodes each verified token's claims into C, ignoring unknown
// members and leaving missing ones zero, and returns what resolve makes of them, such as the account its subject
// names. Go infers C and T from resolve, so a method value needs no type arguments. resolve refuses a token with an
// error matching httpauth.ErrInvalidToken; any other error fails the request unchanged, so a suspended account can
// get its own 403 and a database outage a 500.
//
// The authenticator matches a compact JWS whose payload, read before verifying, has an iss equal to the issuer's, so
// one guard takes several issuers. It then requires a kid naming an RSA, EC or OKP key in the issuer's JWKS, an alg
// that suits the key's type and matches the key's own alg when it states one, and a signature that key made; none and
// symmetric keys never verify. It then requires the issuer's iss, an aud holding one of its audiences, an exp, and exp,
// nbf and iat holding within its leeway, all before C is decoded or resolve runs. A kid the keys don't hold forces one
// refresh of the JWKS, at most once a minute; while the JWKS has never been fetched, or after that refresh failed for
// the rest of the minute, it fails with an [*UnavailableError]. Every other failure is a refusal. Its security scheme
// is jwt.<name>, after the issuer's declared name, an HTTP bearer scheme in the JWT format.
func (v *Verifier) Resolve[C, T any](resolve func(ctx context.Context, claims C) (T, error)) httpauth.Authenticator[T] {
	return &authenticator[C, T]{verifier: v, resolve: resolve}
}

// authenticator is the Authenticator Claims and Resolve return.
type authenticator[C, T any] struct {
	verifier *Verifier
	resolve  func(ctx context.Context, claims C) (T, error)
}

func (a *authenticator[C, T]) Matches(token string) bool {
	return a.verifier.matches(token)
}

func (a *authenticator[C, T]) Authenticate(ctx context.Context, token string) (T, error) {
	var zero T

	payload, err := a.verifier.verify(ctx, token)
	if err != nil {
		return zero, err
	}

	var claims C

	if err = json.Unmarshal(payload, &claims); err != nil {
		return zero, fmt.Errorf("%w: decoding claims: %w", httpauth.ErrInvalidToken, err)
	}

	return a.resolve(ctx, claims)
}

func (a *authenticator[C, T]) SecurityScheme() (string, json.RawMessage) {
	return schemePrefix + a.verifier.name, json.RawMessage(scheme)
}

// matches reports whether token is a compact JWS whose payload, unverified, has the issuer's iss.
func (v *Verifier) matches(token string) bool {
	if !isCompact(token) {
		return false
	}

	_, rest, _ := strings.Cut(token, ".")
	encoded, _, _ := strings.Cut(rest, ".")

	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return false
	}

	var claims struct {
		Issuer string `json:"iss"`
	}

	return json.Unmarshal(payload, &claims) == nil && claims.Issuer == v.issuer
}

// verify returns token's payload once its signature and registered claims check out.
func (v *Verifier) verify(ctx context.Context, token string) ([]byte, error) {
	keys := v.keys.current.Load()

	if keys == nil {
		return nil, &UnavailableError{Issuer: v.name, RetryAfter: v.keys.untilNextTry()}
	}

	payload, unknown, err := keys.verifySignature(token)

	if unknown {
		windowEnd, refreshErr := v.keys.refreshUnknown(ctx)

		switch {
		case refreshErr != nil && ctx.Err() != nil:
			return nil, ctx.Err()
		case refreshErr != nil:
			return nil, &UnavailableError{Issuer: v.name, RetryAfter: time.Until(windowEnd)}
		}

		payload, _, err = v.keys.current.Load().verifySignature(token)
	}

	if err != nil {
		return nil, fmt.Errorf("%w: verifying signature: %w", httpauth.ErrInvalidToken, err)
	}

	if err = v.validate(payload); err != nil {
		return nil, fmt.Errorf("%w: %w", httpauth.ErrInvalidToken, err)
	}

	return payload, nil
}

// validate checks a verified payload's registered claims: the issuer's iss, an aud holding one of its audiences, a
// present exp, and exp, nbf and iat holding within the leeway.
func (v *Verifier) validate(payload []byte) error {
	// The signature is verified, so the claims are decoded without jwt.Parse, which would parse and verify again.
	tok := jwxjwt.New()

	if err := json.Unmarshal(payload, tok); err != nil {
		return fmt.Errorf("decoding registered claims: %w", err)
	}

	err := jwxjwt.Validate(tok,
		jwxjwt.WithIssuer(v.issuer),
		jwxjwt.WithValidator(jwxjwt.ValidatorFunc(v.validateAudience)),
		jwxjwt.WithRequiredClaim(jwxjwt.ExpirationKey),
		jwxjwt.WithAcceptableSkew(v.leeway),
	)
	if err != nil {
		return fmt.Errorf("validating registered claims: %w", err)
	}

	return nil
}

// validateAudience refuses a token whose aud holds none of the issuer's audiences.
func (v *Verifier) validateAudience(_ context.Context, tok jwxjwt.Token) error {
	aud, _ := tok.Audience()

	for _, a := range aud {
		if slices.Contains(v.audiences, a) {
			return nil
		}
	}

	return jwxjwt.InvalidAudienceError()
}

// verifySignature returns token's payload once a key in ks verifies its signature, or why none does, reporting whether
// that's because ks holds no key with the token's kid.
func (ks *keySet) verifySignature(token string) ([]byte, bool, error) {
	kp := &keyProvider{keys: ks}

	payload, err := jws.Verify([]byte(token), jws.WithCompact(), jws.WithKeyProvider(kp))

	switch {
	case err == nil:
		return payload, false, nil
	case kp.err != nil:
		return nil, kp.unknown, kp.err
	default:
		return nil, false, err
	}
}

// keyProvider hands jws.Verify the usable keys with a token's kid that suit its alg, recording why it handed over
// none, and whether that's because the JWKS holds no key with the kid. A token without a kid gets no key.
type keyProvider struct {
	keys    *keySet
	unknown bool
	err     error
}

// FetchKeys sends sink each key sig's kid names whose type, and own alg, suit sig's alg.
func (p *keyProvider) FetchKeys(_ context.Context, sink jws.KeySink, sig *jws.Signature, _ *jws.Message) error {
	h := sig.ProtectedHeaders()

	kid, _ := h.KeyID()

	if kid == "" {
		p.err = errors.New("the token has no key ID")

		return p.err
	}

	if !p.keys.ids[kid] {
		p.unknown = true
		p.err = errors.New("the jwks has no key with its key ID")

		return p.err
	}

	alg, _ := h.Algorithm()
	suited := false

	for _, key := range p.keys.byKeyID[kid] {
		if suits(alg, key) {
			sink.Key(alg, key)

			suited = true
		}
	}

	if !suited {
		p.err = errors.New("no usable key with its key ID suits its alg")
	}

	return p.err
}

// isCompact reports whether token is a compact JWS: three base64url segments, with only that alphabet and the two dots
// between them, so no JSON serialisation gets through.
func isCompact(token string) bool {
	dots := 0

	for i := range len(token) {
		switch c := token[i]; {
		case c == '.':
			dots++
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}

	return dots == 2
}
