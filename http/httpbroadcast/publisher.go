package httpbroadcast

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpclient"
)

// frameType is the media type a frame travels as.
const frameType = "application/x-protobuf"

// firstRetryDelay is the wait before a peer's second attempt, before jitter; each later wait grows, up to the cap.
const firstRetryDelay = 50 * time.Millisecond

// publisher is the http backend's publish half.
type publisher struct {
	backend  *Backend
	cfg      PublishConfig
	settings PublishSettings
	client   *http.Client
	scheme   string
	key      *configvalue.Reloader[string]
	self     map[netip.Addr]bool

	// failing holds each peer whose last post failed, so only the first failure of an episode logs.
	mu      sync.Mutex
	failing map[string]bool
}

// result is one peer's outcome for a frame.
type result struct {
	addr string
	self bool
	err  error
}

// OpenPublisher validates the Config, builds the HTTP client at httpclient's default settings and opens the first
// pre-shared key.
func (b *Backend) OpenPublisher(context.Context) (broadcast.Publisher, error) {
	if err := b.cfg.validateSection(); err != nil {
		return nil, fmt.Errorf("validating config: %w", err)
	}

	self, err := localAddrs()
	if err != nil {
		return nil, err
	}

	keys, err := b.openKeys(b.cfg.Publish.PreSharedKeys[:min(1, len(b.cfg.Publish.PreSharedKeys))], "publish")
	if err != nil {
		return nil, err
	}

	client, err := b.clients(httpclient.Spec{Config: b.cfg.Publish.Config}, httpclient.WithName("broadcast"))
	if err != nil {
		return nil, fmt.Errorf("building client: %w", err)
	}

	p := &publisher{
		backend:  b,
		cfg:      b.cfg.Publish,
		settings: b.settings.Publish,
		client:   client,
		scheme:   "http",
		self:     self,
		failing:  map[string]bool{},
	}

	if b.cfg.Publish.TLS.Enabled {
		p.scheme = "https"
	}

	if len(keys) > 0 {
		p.key = keys[0]
	}

	return p, nil
}

// Publish resolves the service name and posts frame to every address it finds, concurrently. It succeeds when a peer
// other than this replica accepts the frame, or there's no other peer; otherwise it fails naming each peer that didn't.
// The replica's own address is posted to as well, so its heartbeat's echo comes back, but never counts towards
// success. When the name resolves to IPv4 addresses, only those are posted to, and otherwise its IPv6 ones, so a pod
// with an address of each family in a dual-stack cluster gets each frame once. A name that resolves to nothing fails
// with ErrNoPeers. It returns once every post has, and each post ends with ctx. A broadcast ctx cuts short is judged by
// the answers that arrived, and its failure matches ctx's error too.
func (p *publisher) Publish(ctx context.Context, _ string, frame []byte) error {
	addrs, err := p.backend.resolver.LookupHost(ctx, p.cfg.Service)

	if dnsErr, ok := errors.AsType[*net.DNSError](err); ok && dnsErr.IsNotFound {
		return fmt.Errorf("%w: %q", ErrNoPeers, p.cfg.Service)
	}

	if err != nil {
		return fmt.Errorf("resolving %q: %w", p.cfg.Service, err)
	}

	addrs = oneFamily(addrs)

	if len(addrs) == 0 {
		return fmt.Errorf("%w: %q", ErrNoPeers, p.cfg.Service)
	}

	p.forget(addrs)

	results := make([]result, len(addrs))

	var wg sync.WaitGroup

	for i, addr := range addrs {
		wg.Go(func() {
			results[i] = result{addr: addr, self: p.isSelf(addr), err: p.send(ctx, addr, frame)}
		})
	}

	wg.Wait()

	return p.outcome(ctx, results, ctx.Err())
}

// Close closes the client's idle connections.
func (p *publisher) Close(context.Context) error {
	p.client.CloseIdleConnections()

	return nil
}

// outcome counts every other peer that didn't accept, logging only the first failure of each peer's episode, which its
// next 202 ends, and returns nil when another peer accepted or none exists, or every such peer's failure joined. ctxErr
// is the broadcast's context's error once every post had returned: when it's set, the failure returned wraps it alone
// and carries the peers' as text. A cancellation, as when a replica stops, counts and logs no peer, since the sender
// gave up on it; a deadline does, since the peer had until then to answer.
func (p *publisher) outcome(ctx context.Context, results []result, ctxErr error) error {
	var (
		errs      []error
		accepted  bool
		others    int
		cancelled = errors.Is(ctxErr, context.Canceled)
	)

	for _, r := range results {
		if r.self {
			continue
		}

		others++

		if r.err == nil {
			accepted = true

			p.recovered(r.addr)

			continue
		}

		errs = append(errs, fmt.Errorf("peer %s: %w", r.addr, r.err))

		if cancelled {
			continue
		}

		if p.failed(r.addr) {
			p.backend.logger.WarnContext(ctx, "broadcast peer not accepting frames",
				slog.String("peer", r.addr),
				slog.String("error", r.err.Error()),
			)
		}

		p.backend.failures.Add(ctx, 1, metric.WithAttributes(peerErrorType(r.err)))
	}

	if accepted || others == 0 {
		return nil
	}

	if ctxErr != nil {
		return fmt.Errorf("%w: %s", ctxErr, errors.Join(errs...).Error())
	}

	return errors.Join(errs...)
}

// failed marks addr as failing and reports whether this starts its episode.
func (p *publisher) failed(addr string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	first := !p.failing[addr]
	p.failing[addr] = true

	return first
}

// forget ends the failure episodes of every peer not in addrs, the service's current answer, so a gone pod's address
// doesn't stay marked, and a pod that later reuses it has its first failure logged.
func (p *publisher) forget(addrs []string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	for addr := range p.failing {
		if !slices.Contains(addrs, addr) {
			delete(p.failing, addr)
		}
	}
}

// recovered ends addr's failure episode, if one is running.
func (p *publisher) recovered(addr string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	delete(p.failing, addr)
}

// send posts frame to addr, retrying with capped, jittered backoff only when the connection never opened or the peer
// answered 503 because it isn't serving, as while it starts: anything else may have delivered the frame, and a retry could deliver it
// twice. It returns the last attempt's failure, even when ctx ends before the next.
func (p *publisher) send(ctx context.Context, addr string, frame []byte) error {
	url := p.scheme + "://" + net.JoinHostPort(addr, strconv.Itoa(p.cfg.Port)) + "/"
	b := &backoff.ExponentialBackOff{
		InitialInterval:     firstRetryDelay,
		RandomizationFactor: backoff.DefaultRandomizationFactor,
		Multiplier:          2,
		MaxInterval:         p.settings.retryMaxDelay(),
	}

	var last error

	_, err := backoff.Retry(ctx, func() (struct{}, error) {
		last = p.post(ctx, url, frame)

		return struct{}{}, last
	},
		backoff.WithBackOff(b),
		backoff.WithMaxTries(uint(p.settings.retryAttempts())),
		backoff.WithMaxElapsedTime(0),
	)

	// Once ctx has ended, Retry returns ctx's error in place of a failure it would have retried, which hides why the
	// peer didn't accept.
	if _, permanent := errors.AsType[*backoff.PermanentError](last); err != nil && !permanent {
		return last
	}

	return err
}

// post makes one attempt at posting frame to url, marking every failure but a refused connection and a 503 as
// permanent.
func (p *publisher) post(ctx context.Context, url string, frame []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(frame))
	if err != nil {
		return backoff.Permanent(fmt.Errorf("building request: %w", err))
	}

	req.Header.Set("Content-Type", frameType)

	if p.key != nil {
		req.Header.Set("Authorization", "Bearer "+p.key.Get(ctx))
	}

	resp, err := p.client.Do(req)
	if err != nil {
		if opErr, ok := errors.AsType[*net.OpError](err); ok && opErr.Op == "dial" {
			return err
		}

		return backoff.Permanent(err)
	}

	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusAccepted:
		return nil
	case http.StatusServiceUnavailable:
		return &statusError{code: resp.StatusCode, status: resp.Status}
	default:
		return backoff.Permanent(&statusError{code: resp.StatusCode, status: resp.Status})
	}
}

// peerErrorType returns a peer failure's error.type, the same whatever the retries did: unavailable for a peer that
// kept answering 503, refused for any other answer, dial_failed for a connection that never opened, timeout for a
// request that ran out of time, and semconv.ErrorType's reading for anything else.
func peerErrorType(err error) attribute.KeyValue {
	if se, ok := errors.AsType[*statusError](err); ok {
		if se.code == http.StatusServiceUnavailable {
			return semconv.ErrorTypeKey.String("unavailable")
		}

		return semconv.ErrorTypeKey.String("refused")
	}

	if opErr, ok := errors.AsType[*net.OpError](err); ok && opErr.Op == "dial" {
		return semconv.ErrorTypeKey.String("dial_failed")
	}

	if netErr, ok := errors.AsType[net.Error](
		err,
	); (ok && netErr.Timeout()) ||
		errors.Is(err, context.DeadlineExceeded) {
		return semconv.ErrorTypeKey.String("timeout")
	}

	return semconv.ErrorType(err)
}

// oneFamily returns addrs' IPv4 addresses when it has any, and otherwise all of them: a pod in a dual-stack cluster
// has an address of each family, and posting to both would deliver the frame to it twice.
func oneFamily(addrs []string) []string {
	v4 := slices.DeleteFunc(slices.Clone(addrs), func(a string) bool {
		ip, err := netip.ParseAddr(a)

		return err != nil || !ip.Unmap().Is4()
	})

	if len(v4) > 0 {
		return v4
	}

	return addrs
}

// isSelf reports whether addr is one of this replica's own addresses.
func (p *publisher) isSelf(addr string) bool {
	a, err := netip.ParseAddr(addr)

	return err == nil && p.self[a.Unmap()]
}

// localAddrs returns this replica's interface addresses.
func localAddrs() (map[netip.Addr]bool, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, fmt.Errorf("listing interface addresses: %w", err)
	}

	self := make(map[netip.Addr]bool, len(addrs))

	for _, a := range addrs {
		ipnet, isNet := a.(*net.IPNet)

		if !isNet {
			continue
		}

		if ip, ok := netip.AddrFromSlice(ipnet.IP); ok {
			self[ip.Unmap()] = true
		}
	}

	return self, nil
}
