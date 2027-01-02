package httpbroadcast

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"

	"google.golang.org/protobuf/proto"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/broadcast/framepb"
	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// subscription is the http backend's subscribe half: a server of its own, bound and serving from the moment the half
// opens, answering 503 until Serve hands it deliver.
type subscription struct {
	server  *httpserver.Server
	handler *handler
	cancel  context.CancelFunc

	// served is closed once the server has stopped, and err holds its result by then. reported is set once Serve has
	// returned err, so Close doesn't return it a second time.
	served   chan struct{}
	err      error
	reported atomic.Bool
}

// handler accepts frames from authenticated peers, answering before any subscriber runs.
type handler struct {
	deliver   atomic.Pointer[func(context.Context, []byte)]
	keys      []*configvalue.Reloader[string]
	bodyLimit configsize.Bytes

	// verified is set when the server requires and verifies client certificates, so a completed handshake's peer
	// certificate is a verified one, and peerName is the DNS name such a certificate must carry to authenticate.
	verified bool
	peerName string
}

// OpenSubscriber validates the Config, checks that peers must authenticate, opens the accepted keys, and builds, at
// httpserver's default settings, binds and starts the server, which answers 503 until Serve hands it deliver, so a peer
// posting while this replica starts is refused at once and retries. It fails with ErrNoAuthentication when the server
// neither requires and verifies client certificates nor accepts a key, and with ErrNoPeerName when it relies on client
// certificates alone and subscribe.peer_name is empty. Every frame arrives whatever its topic; the core discards those
// nothing subscribes to.
func (b *Backend) OpenSubscriber(ctx context.Context, _ []string) (broadcast.Subscription, error) {
	if err := b.cfg.validateSection(); err != nil {
		return nil, fmt.Errorf("validating config: %w", err)
	}

	cfg := b.cfg.Subscribe
	verified := verifiesClients(cfg.TLS)

	switch {
	case !verified && len(cfg.PreSharedKeys) == 0:
		return nil, ErrNoAuthentication
	case len(cfg.PreSharedKeys) == 0 && cfg.PeerName == "":
		return nil, ErrNoPeerName
	}

	keys, err := b.openKeys(cfg.PreSharedKeys, "subscribe")
	if err != nil {
		return nil, err
	}

	h := &handler{keys: keys, bodyLimit: b.settings.Subscribe.bodyLimit(), verified: verified, peerName: cfg.PeerName}

	server, err := b.servers(httpserver.Spec{Config: cfg.Config, Handler: h}, httpserver.WithName("broadcast"))
	if err != nil {
		return nil, fmt.Errorf("building server: %w", err)
	}

	if err = server.Listen(ctx); err != nil {
		return nil, fmt.Errorf("binding server: %w", err)
	}

	serveCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s := &subscription{server: server, handler: h, cancel: cancel, served: make(chan struct{})}

	go func() {
		s.err = server.Serve(serveCtx)
		close(s.served)
	}()

	return s, nil
}

// Serve hands frames to deliver until ctx ends, and returns nil then. From that moment the server answers 503 again,
// through its drain, so no frame is delivered once the receiver stops and a sender tries elsewhere or again. When the
// server stops on its own, its listener failed, and Serve returns httpserver's error as it is.
func (s *subscription) Serve(ctx context.Context, deliver func(context.Context, []byte)) error {
	s.handler.deliver.Store(&deliver)
	defer s.handler.deliver.Store(nil)

	select {
	case <-ctx.Done():
		return nil
	case <-s.served:
		s.reported.Store(true)

		return s.err
	}
}

// Close stops the server, draining requests in flight, and returns httpserver's result as it is, unless Serve already
// returned it, or ctx's error when ctx ends first.
func (s *subscription) Close(ctx context.Context) error {
	s.handler.deliver.Store(nil)
	s.cancel()

	select {
	case <-s.served:
		if s.reported.Load() {
			return nil
		}

		return s.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ServeHTTP answers 405 to anything but a POST, 503 whenever the subscription isn't serving, 401 to a peer that didn't
// authenticate, 415 to a body that isn't a frame's media type, 413 to one over the limit, 400 to one that doesn't
// decode as a frame, and 202 once the frame is queued for its subscribers, never with their result.
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		answer(w, http.StatusMethodNotAllowed)

		return
	}

	if h.deliver.Load() == nil {
		answer(w, http.StatusServiceUnavailable)

		return
	}

	if !h.authenticated(r) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		answer(w, http.StatusUnauthorized)

		return
	}

	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != frameType {
		answer(w, http.StatusUnsupportedMediaType)

		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(h.bodyLimit)))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			answer(w, http.StatusRequestEntityTooLarge)

			return
		}

		answer(w, http.StatusBadRequest)

		return
	}

	if err = proto.Unmarshal(body, &framepb.Frame{}); err != nil {
		answer(w, http.StatusBadRequest)

		return
	}

	// Loaded again, now the body is in: the receiver may have stopped while it arrived, and a frame queued then could
	// reach a later Serve.
	deliver := h.deliver.Load()

	if deliver == nil {
		answer(w, http.StatusServiceUnavailable)

		return
	}

	(*deliver)(r.Context(), body)
	w.WriteHeader(http.StatusAccepted)
}

// authenticated reports whether r came with a verified client certificate naming the peer name among its DNS names,
// compared without case as DNS names are, or
// a bearer key the server accepts, compared in constant time. tlsconfig verifies client certificates itself and leaves
// VerifiedChains empty, so under a policy that requires and verifies them, a handshake that completed with a peer
// certificate is a verified one. With no peer name, no certificate authenticates.
func (h *handler) authenticated(r *http.Request) bool {
	if h.verified && h.peerName != "" && r.TLS != nil && len(r.TLS.PeerCertificates) > 0 &&
		slices.ContainsFunc(r.TLS.PeerCertificates[0].DNSNames, func(n string) bool {
			return strings.EqualFold(n, h.peerName)
		}) {
		return true
	}

	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")

	if !ok || token == "" {
		return false
	}

	for _, k := range h.keys {
		if subtle.ConstantTimeCompare([]byte(token), []byte(k.Get(r.Context()))) == 1 {
			return true
		}
	}

	return false
}

// verifiesClients reports whether a server with cfg requires every client to present a certificate it verifies.
func verifiesClients(cfg tlsconfig.ServerConfig) bool {
	if !cfg.Enabled {
		return false
	}

	switch cfg.ClientAuth {
	case tlsconfig.ClientAuthRequireAndVerify:
		return true
	case "":
		return cfg.ClientCA.IsSet()
	case tlsconfig.ClientAuthNone, tlsconfig.ClientAuthRequest, tlsconfig.ClientAuthRequire,
		tlsconfig.ClientAuthVerifyIfGiven:
		return false
	default:
		return false
	}
}

// answer writes code with its status text and nothing else.
func answer(w http.ResponseWriter, code int) {
	http.Error(w, http.StatusText(code), code)
}
