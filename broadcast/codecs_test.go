package broadcast_test

import (
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/typepb"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/broadcast/framepb"
	"go.saifmahmud.name/pkg/codec"
	"go.saifmahmud.name/pkg/codec/protobuf"
)

// acme is a JSON codec for application/vnd.acme+json, writing what it claims unless writes is set.
type acme struct {
	writes string
}

// MediaTypes returns application/vnd.acme+json.
func (acme) MediaTypes() []string {
	return []string{"application/vnd.acme+json"}
}

// ContentType returns what the codec writes.
func (a acme) ContentType() string {
	if a.writes != "" {
		return a.writes
	}

	return "application/vnd.acme+json"
}

// CanDecode reports true.
func (acme) CanDecode(any) bool {
	return true
}

// CanEncode reports false, so it never encodes ahead of JSON.
func (acme) CanEncode(any) bool {
	return false
}

// Decode decodes JSON.
func (acme) Decode(r io.Reader, target any) error {
	return json.NewDecoder(r).Decode(target)
}

// Encode encodes JSON.
func (acme) Encode(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}

// rawBytes is a decode-only codec for application/x-protobuf that takes the body as it is into a *[]byte, and declines
// every other target.
type rawBytes struct{}

// MediaTypes returns application/x-protobuf.
func (rawBytes) MediaTypes() []string {
	return []string{"application/x-protobuf"}
}

// ContentType returns nothing: the codec only decodes.
func (rawBytes) ContentType() string {
	return ""
}

// CanDecode reports whether target is a *[]byte.
func (rawBytes) CanDecode(target any) bool {
	_, ok := target.(*[]byte)

	return ok
}

// CanEncode reports false.
func (rawBytes) CanEncode(any) bool {
	return false
}

// Decode reads the body into target.
func (rawBytes) Decode(r io.Reader, target any) error {
	b, err := io.ReadAll(r)

	if p, ok := target.(*[]byte); ok {
		*p = b
	}

	return err
}

// Encode never runs.
func (rawBytes) Encode(io.Writer, any) error {
	return nil
}

// key is a plain struct payload.
type key struct {
	Key string `json:"key"`
}

func TestProtoMessageWithProtobufAdded(t *testing.T) {
	t.Parallel()

	var got collector[*typepb.Field]

	h := &hub{}
	codecs := fx.Options(
		broadcast.ProvideCodec(func() codec.Codec { return protobuf.Codec{} }),
		broadcast.ProvideCodec(func() codec.Codec { return protobuf.JSONCodec{} }),
	)
	sender := start(t, on(h, broadcast.Config{}, codecs, ignoring("fields")))

	start(t, receiving(h, broadcast.Config{}, codecs, got.subscribe("fields")))

	require.NoError(t, sender.Sender.Broadcast(t.Context(), "fields", &typepb.Field{Name: "a", Number: 3}))

	frames := h.published(t)

	require.Len(t, frames, 1)
	assert.Equal(t, "application/x-protobuf", frames[0].GetContentType())

	v := got.waitFor(t, 1)

	assert.True(t, proto.Equal(&typepb.Field{Name: "a", Number: 3}, v[0]))
}

func TestPlainStructIsEncodedAsJSON(t *testing.T) {
	t.Parallel()

	var got collector[key]

	h := &hub{}
	sender := start(t, on(h, broadcast.Config{}, ignoring("cache.evict")))

	start(t, receiving(h, broadcast.Config{}, got.subscribe("cache.evict")))

	require.NoError(t, sender.Sender.Broadcast(t.Context(), "cache.evict", key{Key: "a"}))

	frames := h.published(t)

	require.Len(t, frames, 1)
	assert.Equal(t, "application/json; charset=utf-8", frames[0].GetContentType())
	assert.Equal(t, []key{{Key: "a"}}, got.waitFor(t, 1))
}

func TestTrailingDataFailsEverySubscriber(t *testing.T) {
	t.Parallel()

	var first, second collector[key]

	h := &hub{}
	m := newMeter(t)

	start(
		t,
		receiving(h, broadcast.Config{}, first.subscribe("cache.evict"), second.subscribe("cache.evict"), m.option()),
	)

	h.inject(t.Context(), "cache.evict", rawFrame(t, "cache.evict", "application/json", `{"key":"a"}{"key":"b"}`))

	require.Eventually(t, func() bool { return m.invalidJSON(t, "cache.evict") == 2 }, 5*time.Second, time.Millisecond)
	assert.Empty(t, first.values())
	assert.Empty(t, second.values())
}

func TestStreamingPlusJSONCodecDecidesTrailingData(t *testing.T) {
	t.Parallel()

	var first, second collector[key]

	h := &hub{}

	start(t, receiving(h, broadcast.Config{},
		broadcast.ProvideCodec(func() codec.Codec { return acme{} }),
		first.subscribe("cache.evict"),
		second.subscribe("cache.evict"),
	))

	h.inject(t.Context(), "cache.evict",
		rawFrame(t, "cache.evict", "application/vnd.acme+json", `{"key":"a"}{"key":"b"}`))

	assert.Equal(t, []key{{Key: "a"}}, first.waitFor(t, 1))
	assert.Equal(t, []key{{Key: "a"}}, second.waitFor(t, 1))
}

func TestBrokenJSONFailsAsInvalidJSON(t *testing.T) {
	t.Parallel()

	var got collector[key]

	h := &hub{}
	m := newMeter(t)

	start(t, receiving(h, broadcast.Config{}, got.subscribe("cache.evict"), m.option()))

	h.inject(t.Context(), "cache.evict", rawFrame(t, "cache.evict", "application/json", `{"key":`))

	require.Eventually(t, func() bool { return m.invalidJSON(t, "cache.evict") == 1 }, 5*time.Second, time.Millisecond)
	assert.Empty(t, got.values())
}

func TestTrailingDataIntoProtoTargetFailsAsInvalidJSON(t *testing.T) {
	t.Parallel()

	var got collector[*typepb.Field]

	h := &hub{}
	m := newMeter(t)

	start(t, receiving(h, broadcast.Config{},
		broadcast.ProvideCodec(func() codec.Codec { return protobuf.JSONCodec{} }),
		got.subscribe("fields"),
		m.option(),
	))

	h.inject(t.Context(), "fields", rawFrame(t, "fields", "application/json", `{"name":"a"} 2`))

	require.Eventually(t, func() bool { return m.invalidJSON(t, "fields") == 1 }, 5*time.Second, time.Millisecond)
	assert.Empty(t, got.values())
}

func TestCodecWritingAnUnclaimedTypeFailsStartup(t *testing.T) {
	t.Parallel()

	err := buildErr(t, on(&hub{}, broadcast.Config{},
		broadcast.ProvideCodec(func() codec.Codec { return acme{writes: "application/json-seq"} }),
	))

	require.ErrorIs(t, err, broadcast.ErrUnreadableCodec)
	assert.Contains(t, err.Error(), "broadcast_test.acme")
	assert.Contains(t, err.Error(), "application/json-seq")
}

func TestUnreadableOrderedCodecIsNamedAsWritten(t *testing.T) {
	t.Parallel()

	err := buildErr(t, on(&hub{}, broadcast.Config{},
		broadcast.ProvideCodec(func() codec.Codec { return codec.Ordered(5, acme{writes: "application/json-seq"}) }),
	))

	require.ErrorIs(t, err, broadcast.ErrUnreadableCodec)
	assert.Contains(t, err.Error(), "broadcast_test.acme")
	assert.NotContains(t, err.Error(), "codec.ordered")
}

// rawFrame returns a frame on topic carrying body as contentType, from a sender other than the test's apps.
func rawFrame(t *testing.T, topic, contentType, body string) []byte {
	t.Helper()

	b, err := proto.Marshal(&framepb.Frame{
		Topic:       topic,
		Origin:      "elsewhere",
		ContentType: contentType,
		Body:        []byte(body),
	})
	require.NoError(t, err)

	return b
}
