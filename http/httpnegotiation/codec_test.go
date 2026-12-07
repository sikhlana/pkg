package httpnegotiation_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"go.saifmahmud.name/pkg/codec"
	codecprotobuf "go.saifmahmud.name/pkg/codec/protobuf"
	"go.saifmahmud.name/pkg/http/httpnegotiation"
)

func TestCodecFromCodecModule(t *testing.T) {
	n := negotiatorFrom(t,
		httpnegotiation.Module,
		httpnegotiation.ProvideCodec(func() codec.Codec { return testCodec{} }),
	)

	var got message

	claimed, err := n.Bind(newRequest(t, "application/x-test", "test:a"), &got)

	require.NoError(t, err)
	assert.True(t, claimed)
	assert.Equal(t, "a", got.Name)

	rec, err := respond(t, n, "application/x-test", http.StatusOK, &message{Name: "b"})

	require.NoError(t, err)
	assert.Equal(t, "application/x-test", rec.Header().Get("Content-Type"))
	assert.Equal(t, "test:b", rec.Body.String())
}

func TestCodecDuplicateMatchesEitherName(t *testing.T) {
	app := fx.New(
		fx.NopLogger,
		httpnegotiation.ProvideCodec(func() codec.Codec { return codec.Ordered(5, codec.JSON{}) }),
		httpnegotiation.ProvideCodec(func() httpnegotiation.Codec {
			return httpnegotiation.Ordered(5, claimingCodec{claims: []string{"application/json"}})
		}),
		fx.Invoke(func(p codecsParams) error {
			_, err := httpnegotiation.NewNegotiator(p.Codecs...)

			return err
		}),
	)

	require.ErrorIs(t, app.Err(), httpnegotiation.ErrDuplicateMediaType)
	require.ErrorIs(t, app.Err(), codec.ErrDuplicateMediaType)
}

func TestCodecOrderedEitherName(t *testing.T) {
	assert.Equal(t, codec.Ordered(5, testCodec{}), httpnegotiation.Ordered(5, testCodec{}))
	assert.Equal(t, codec.Ordered(7, testCodec{}), httpnegotiation.Ordered(7, codec.Ordered(5, testCodec{})))
}

func TestCodecProtobufFromCodecModule(t *testing.T) {
	n := newNegotiator(t, httpnegotiation.JSON{}, codecprotobuf.Codec{})

	rec, err := respond(t, n, "application/x-protobuf", http.StatusOK, wrapperspb.String("a"))

	require.NoError(t, err)
	assert.Equal(t, "application/x-protobuf", rec.Header().Get("Content-Type"))

	var got wrapperspb.StringValue

	require.NoError(t, proto.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, "a", got.GetValue())
}
