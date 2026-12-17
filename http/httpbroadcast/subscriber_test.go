package httpbroadcast_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpbroadcast"
	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// inbox records the frames a subscription delivered.
type inbox struct {
	mu     sync.Mutex
	frames [][]byte
}

// deliver records frame.
func (i *inbox) deliver(_ context.Context, frame []byte) {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.frames = append(i.frames, frame)
}

// count returns how many frames were delivered.
func (i *inbox) count() int {
	i.mu.Lock()
	defer i.mu.Unlock()

	return len(i.frames)
}

// opened opens cfg's subscribe half with the default Settings and closes it when the test ends, returning it and its
// URL.
func opened(t *testing.T, cfg httpbroadcast.SubscribeConfig, scheme string) (broadcast.Subscription, string) {
	t.Helper()

	return openedWith(t, cfg, httpbroadcast.Settings{}, scheme)
}

// openedWith is opened with the Settings s.
func openedWith(
	t *testing.T,
	cfg httpbroadcast.SubscribeConfig,
	s httpbroadcast.Settings,
	scheme string,
) (broadcast.Subscription, string) {
	t.Helper()

	backend, err := httpbroadcast.New(s, httpbroadcast.Params{
		Config:         httpbroadcast.Config{Publish: publishTo(""), Subscribe: cfg},
		ServerProvider: servers(),
		ClientProvider: newNetwork().clients(),
	})
	require.NoError(t, err)

	sub, err := backend.OpenSubscriber(t.Context(), []string{"cache.evict"})
	require.NoError(t, err)

	t.Cleanup(func() { _ = sub.Close(context.WithoutCancel(t.Context())) })

	return sub, scheme + "://" + httpbroadcast.Addr(sub).String() + "/"
}

// serving opens cfg's subscribe half with the Settings s and serves it into in until the test ends, returning its URL.
func serving(t *testing.T, cfg httpbroadcast.SubscribeConfig, s httpbroadcast.Settings, in *inbox) string {
	t.Helper()

	sub, url := openedWith(t, cfg, s, "http")
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan error, 1)

	go func() { done <- sub.Serve(ctx, in.deliver) }()

	t.Cleanup(func() {
		cancel()
		<-done
	})

	require.Eventually(t, func() bool {
		return postStatus(t.Context(), http.DefaultClient, url, frame(t, "x")) == http.StatusUnauthorized
	}, 5*time.Second, time.Millisecond, "serving: unauthenticated posts get 401, not 503")

	return url
}

// postStatus posts body as a frame without a key and returns the status, or 0 when the request fails. It's safe to call
// from an Eventually condition.
func postStatus(ctx context.Context, client *http.Client, url string, body []byte) int {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0
	}

	req.Header.Set("Content-Type", "application/x-protobuf")

	resp, err := client.Do(req)
	if err != nil {
		return 0
	}

	_ = resp.Body.Close()

	return resp.StatusCode
}

// post posts body as a frame to url with key as a bearer token when it's set, returning the status.
func post(t *testing.T, client *http.Client, url, key string, body []byte) int {
	t.Helper()

	code, _ := postReading(t, client, url, key, "application/x-protobuf", body)

	return code
}

// postReading posts body as contentType and returns the status and the response body.
func postReading(t *testing.T, client *http.Client, url, key, contentType string, body []byte) (int, string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewReader(body))
	require.NoError(t, err)

	req.Header.Set("Content-Type", contentType)

	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := client.Do(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	text, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp.StatusCode, string(text)
}

func TestServerAnswers503UntilItServes(t *testing.T) {
	t.Parallel()

	_, url := opened(t, subscribeOn("key"), "http")
	start := time.Now()

	assert.Equal(t, http.StatusServiceUnavailable, post(t, http.DefaultClient, url, "key", frame(t, "x")),
		"bound and serving from the moment the half opens, before Serve")
	assert.Less(t, time.Since(start), time.Second, "refused at once, not held in the listener's backlog")
}

func TestServerAnswers503OnceItStops(t *testing.T) {
	t.Parallel()

	var in inbox

	sub, url := opened(t, subscribeOn("key"), "http")
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan error, 1)

	go func() { done <- sub.Serve(ctx, in.deliver) }()

	require.Eventually(t, func() bool {
		return postStatus(t.Context(), http.DefaultClient, url, frame(t, "x")) == http.StatusUnauthorized
	}, 5*time.Second, time.Millisecond)

	cancel()
	require.NoError(t, <-done)
	assert.Equal(t, http.StatusServiceUnavailable, post(t, http.DefaultClient, url, "key", frame(t, "x")),
		"the server answers until Close, refusing every frame")
	assert.Zero(t, in.count())
}

func TestFrameSizeLimitIsASize(t *testing.T) {
	t.Parallel()

	var in inbox

	url := serving(t, subscribeOn("key"),
		httpbroadcast.Settings{Subscribe: httpbroadcast.SubscribeSettings{BodyLimit: configsize.KiB}}, &in)

	code, _ := postReading(t, http.DefaultClient, url, "key", "application/x-protobuf", bytes.Repeat([]byte{0}, 1025))
	assert.Equal(t, http.StatusRequestEntityTooLarge, code)
	assert.Zero(t, in.count())
}

func TestFrameSizeLimitDefaultsToAMebibyte(t *testing.T) {
	t.Parallel()

	var in inbox

	url := serving(t, subscribeOn("key"), httpbroadcast.Settings{}, &in)
	body := bytes.Repeat([]byte{0}, int(httpbroadcast.DefaultBodyLimit)+1)

	code, _ := postReading(t, http.DefaultClient, url, "key", "application/x-protobuf", body)
	assert.Equal(t, http.StatusRequestEntityTooLarge, code)
	assert.Zero(t, in.count())
	assert.Equal(t, configsize.MiB, httpbroadcast.DefaultBodyLimit)
}

func TestServerAnswers(t *testing.T) {
	t.Parallel()

	var in inbox

	url := serving(t, subscribeOn("key"),
		httpbroadcast.Settings{Subscribe: httpbroadcast.SubscribeSettings{BodyLimit: 64}}, &in)
	before := in.count()

	tests := []struct {
		name        string
		key         string
		contentType string
		body        []byte
		want        int
	}{
		{name: "queued", key: "key", contentType: "application/x-protobuf", body: frame(t, "x"), want: 202},
		{name: "no key", contentType: "application/x-protobuf", body: frame(t, "x"), want: 401},
		{name: "wrong key", key: "nope", contentType: "application/x-protobuf", body: frame(t, "x"), want: 401},
		{name: "wrong type", key: "key", contentType: "application/json", body: frame(t, "x"), want: 415},
		{
			name:        "too large",
			key:         "key",
			contentType: "application/x-protobuf",
			body:        bytes.Repeat([]byte{0}, 65),
			want:        413,
		},
		{name: "not a frame", key: "key", contentType: "application/x-protobuf", body: []byte{0xff, 0xff}, want: 400},
	}

	for _, tt := range tests {
		code, _ := postReading(t, http.DefaultClient, url, tt.key, tt.contentType, tt.body)

		assert.Equal(t, tt.want, code, tt.name)
	}

	assert.Equal(t, before+1, in.count(), "only the queued frame was delivered")

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	require.NoError(t, err)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)

	_ = resp.Body.Close()

	assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode)
}

func TestKeyRotation(t *testing.T) {
	t.Parallel()

	var in inbox

	url := serving(t, subscribeOn("new", "old"), httpbroadcast.Settings{}, &in)

	assert.Equal(t, http.StatusAccepted, post(t, http.DefaultClient, url, "old", frame(t, "x")))
	assert.Equal(t, http.StatusAccepted, post(t, http.DefaultClient, url, "new", frame(t, "x")))
	assert.Equal(t, http.StatusUnauthorized, post(t, http.DefaultClient, url, "older", frame(t, "x")))
}

// mtls returns a subscribe Config serving TLS with ca's certificate, requiring and verifying client certificates from
// ca, accepting no key, and naming peerName as the peers' certificate name.
func mtls(t *testing.T, ca authority, peerName string) httpbroadcast.SubscribeConfig {
	t.Helper()

	certPEM, keyPEM := ca.issue(t)
	cfg := subscribeOn()
	cfg.PeerName = peerName
	cfg.TLS = tlsconfig.ServerConfig{
		Enabled:  true,
		Cert:     configvalue.Literal(certPEM),
		Key:      configvalue.Literal(keyPEM),
		ClientCA: configvalue.Literal(ca.certPEM),
	}

	return cfg
}

func TestClientCertificateNamingThePeerNameAuthenticates(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)

	var in inbox

	sub, url := opened(t, mtls(t, ca, "orders-broadcast"), "https")
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan error, 1)

	go func() { done <- sub.Serve(ctx, in.deliver) }()

	t.Cleanup(func() {
		cancel()
		<-done
	})

	peer := ca.client(t, true, "orders-broadcast")

	require.Eventually(t, func() bool {
		return in.count() > 0 || postStatus(t.Context(), peer, url, frame(t, "x")) == http.StatusAccepted
	}, 5*time.Second, 10*time.Millisecond)

	other := ca.client(t, true, "billing")

	assert.Equal(t, http.StatusUnauthorized, postStatus(t.Context(), other, url, frame(t, "x")),
		"another workload's certificate from the same CA")
	assert.Equal(t, http.StatusUnauthorized, postStatus(t.Context(), ca.client(t, true), url, frame(t, "x")),
		"a certificate naming no DNS name")

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewReader(frame(t, "x")))
	require.NoError(t, err)

	_, err = ca.client(t, false).Do(req)

	require.Error(t, err, "the server requires a certificate")
}

func TestClientCertificatesAloneNeedAPeerName(t *testing.T) {
	t.Parallel()

	backend, err := httpbroadcast.New(httpbroadcast.Settings{}, httpbroadcast.Params{
		Config: httpbroadcast.Config{
			Publish:   publishTo(""),
			Subscribe: mtls(t, newAuthority(t), ""),
		},
		ServerProvider: servers(),
		ClientProvider: newNetwork().clients(),
	})
	require.NoError(t, err)

	_, err = backend.OpenSubscriber(t.Context(), nil)

	require.ErrorIs(t, err, httpbroadcast.ErrNoPeerName)
}

func TestPortsMustMatch(t *testing.T) {
	t.Parallel()

	unset := subscribeOn("key")
	unset.Port = 0
	other := subscribeOn("key")
	other.Port = 9090

	for name, sub := range map[string]httpbroadcast.SubscribeConfig{"unset": unset, "different": other} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			backend, err := httpbroadcast.New(httpbroadcast.Settings{}, httpbroadcast.Params{
				Config:         httpbroadcast.Config{Publish: publishTo(""), Subscribe: sub},
				ServerProvider: servers(),
				ClientProvider: newNetwork().clients(),
			})
			require.NoError(t, err)

			_, err = backend.OpenSubscriber(t.Context(), nil)

			require.Error(t, err)
			assert.Contains(t, err.Error(), "http.subscribe.port")

			if name == "different" {
				require.ErrorIs(t, err, httpbroadcast.ErrPortMismatch)
			}

			_, err = backend.OpenPublisher(t.Context())

			assert.Contains(t, err.Error(), "http.subscribe.port", "either half checks the whole section")
		})
	}
}

func TestRefusesToOpenWithoutAuthentication(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)
	certPEM, keyPEM := ca.issue(t)
	tlsNoClientCerts := subscribeOn()
	tlsNoClientCerts.PeerName = "orders-broadcast"
	tlsNoClientCerts.TLS = tlsconfig.ServerConfig{
		Enabled: true,
		Cert:    configvalue.Literal(certPEM),
		Key:     configvalue.Literal(keyPEM),
	}

	for name, cfg := range map[string]httpbroadcast.SubscribeConfig{
		"plaintext, no keys":                subscribeOn(),
		"tls without client certs, no keys": tlsNoClientCerts,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			backend, err := httpbroadcast.New(httpbroadcast.Settings{}, httpbroadcast.Params{
				Config:         httpbroadcast.Config{Publish: publishTo(""), Subscribe: cfg},
				ServerProvider: servers(),
				ClientProvider: newNetwork().clients(),
			})
			require.NoError(t, err)

			_, err = backend.OpenSubscriber(t.Context(), nil)

			require.ErrorIs(t, err, httpbroadcast.ErrNoAuthentication)
		})
	}
}

func TestFailingSubscriberStillGets202(t *testing.T) {
	t.Parallel()

	errSecret := errors.New("secret detail")
	built := &capture{}
	backend, err := httpbroadcast.New(httpbroadcast.Settings{}, httpbroadcast.Params{
		Config:         httpbroadcast.Config{Publish: publishTo(""), Subscribe: subscribeOn("key")},
		ServerProvider: built.provider(servers()),
		ClientProvider: newNetwork().clients(),
	})
	require.NoError(t, err)

	called := make(chan struct{}, 1)
	receiver, err := broadcast.NewReceiver(broadcast.Settings{}, broadcast.ReceiverParams{
		Config:  broadcast.Config{Mode: "http"},
		Backend: backend,
		Subscribers: []broadcast.Subscriber{broadcast.NewSubscriber("cache.evict",
			func(context.Context, string) error {
				called <- struct{}{}

				return errSecret
			})},
	})
	require.NoError(t, err)

	lc := fxtest.NewLifecycle(t)

	_, err = broadcast.NewBroadcaster(broadcast.BroadcasterParams{
		Lifecycle: lc,
		Config:    broadcast.Config{Mode: "http"},
		Backend:   broadcast.Local{},
		Receiver:  receiver,
	})
	require.NoError(t, err)

	require.NoError(t, receiver.Start(t.Context()))

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan error, 1)

	go func() { done <- receiver.Serve(ctx) }()

	t.Cleanup(func() {
		cancel()
		<-done

		_ = receiver.Stop(context.WithoutCancel(t.Context()))
	})

	check := receiver.Check()

	require.Eventually(t, func() bool { return check(t.Context()) == nil }, 5*time.Second, time.Millisecond)

	url := "http://" + built.addrs()[0].String() + "/"
	code, body := postReading(t, http.DefaultClient, url, "key", "application/x-protobuf", frame(t, "cache.evict"))

	assert.Equal(t, http.StatusAccepted, code)
	<-called
	assert.NotContains(t, body, "secret", "no subscriber's error text reaches the sender")
}

func TestReceiverStoppingMidRequestQueuesNothing(t *testing.T) {
	t.Parallel()

	var in inbox

	sub, url := opened(t, subscribeOn("key"), "http")
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan error, 1)

	go func() { done <- sub.Serve(ctx, in.deliver) }()

	require.Eventually(t, func() bool {
		return postStatus(t.Context(), http.DefaultClient, url, frame(t, "x")) == http.StatusUnauthorized
	}, 5*time.Second, time.Millisecond)

	body, write := io.Pipe()
	f := frame(t, "x")
	answered := make(chan int, 1)

	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, body)
		if err != nil {
			answered <- 0

			return
		}

		req.Header.Set("Content-Type", "application/x-protobuf")
		req.Header.Set("Authorization", "Bearer key")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			answered <- 0

			return
		}

		_ = resp.Body.Close()

		answered <- resp.StatusCode
	}()

	// Half the frame is in, so the handler has passed its first check and waits for the rest; then the receiver stops.
	_, err := write.Write(f[:len(f)/2])
	require.NoError(t, err)

	time.Sleep(50 * time.Millisecond)
	cancel()
	require.NoError(t, <-done)

	_, err = write.Write(f[len(f)/2:])
	require.NoError(t, err)
	require.NoError(t, write.Close())

	assert.Equal(t, http.StatusServiceUnavailable, <-answered)
	assert.Zero(t, in.count(), "nothing queued once the receiver stopped")
}

func TestPeerNameIgnoresCase(t *testing.T) {
	t.Parallel()

	ca := newAuthority(t)

	var in inbox

	sub, url := opened(t, mtls(t, ca, "orders-broadcast"), "https")
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan error, 1)

	go func() { done <- sub.Serve(ctx, in.deliver) }()

	t.Cleanup(func() {
		cancel()
		<-done
	})

	peer := ca.client(t, true, "Orders-Broadcast")

	require.Eventually(t, func() bool {
		return in.count() > 0 || postStatus(t.Context(), peer, url, frame(t, "x")) == http.StatusAccepted
	}, 5*time.Second, 10*time.Millisecond)
}

func TestListenerFailureIsReturnedOnce(t *testing.T) {
	t.Parallel()

	errListener := errors.New("listener failed")
	sub := httpbroadcast.Failed(errListener)

	require.ErrorIs(t, sub.Serve(t.Context(), func(context.Context, []byte) {}), errListener)
	require.NoError(t, sub.Close(t.Context()), "Serve already returned it")
	require.ErrorIs(t, httpbroadcast.Failed(errListener).Close(t.Context()), errListener,
		"never served, Close is the one to return it")
}

func TestEveryProblemIsReportedAtOnce(t *testing.T) {
	t.Parallel()

	// The subscribe host fails a validate tag in httpserver's Config, which stops the walk reaching Config.Validate, so
	// the backend's own problems are added beside it.
	sub := subscribeOn("key")
	sub.Host = "not a host"
	cfg := httpbroadcast.Config{
		Publish: httpbroadcast.PublishConfig{
			Config: httpclient.Config{
				TLS: tlsconfig.ClientConfig{Enabled: true, CA: configvalue.Literal(newAuthority(t).certPEM)},
			},
		},
		Subscribe: sub,
	}
	backend, err := httpbroadcast.New(httpbroadcast.Settings{}, httpbroadcast.Params{
		Config:         cfg,
		ServerProvider: servers(),
		ClientProvider: newNetwork().clients(),
	})
	require.NoError(t, err)

	_, err = backend.OpenPublisher(t.Context())

	require.Error(t, err)

	for _, key := range []string{
		"http.subscribe.host",
		"http.publish.service",
		"http.publish.port",
		"http.publish.tls.server_name",
		"http.subscribe.port",
	} {
		assert.Contains(t, err.Error(), key)
	}

	assert.Equal(t, 1, strings.Count(err.Error(), "http.publish.service"), "each problem once")
}
