package httpnegotiation_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/sikhlana/pkg/http/httpnegotiation"
)

// codecsParams collects the codec group, as httprouter's and httprestclient's ProviderParams do.
type codecsParams struct {
	fx.In

	Codecs []httpnegotiation.Codec `group:"httpnegotiation:codec"`
}

func TestProvideCodec(t *testing.T) {
	var n *httpnegotiation.Negotiator

	app := fxtest.New(t,
		httpnegotiation.ProvideCodec(func() testCodec { return testCodec{} }),
		httpnegotiation.ProvideCodec(func() httpnegotiation.Codec { return nil }),
		httpnegotiation.ProvideCodec(func() *testCodecPtr { return nil }),
		fx.Invoke(func(p codecsParams) error {
			var err error

			n, err = httpnegotiation.NewNegotiator(p.Codecs...)

			return err
		}),
	)

	app.RequireStart().RequireStop()

	require.NotNil(t, n)
	assert.Equal(t, []httpnegotiation.Codec{testCodec{}}, n.Codecs())
}

func TestProvideCodecDuplicate(t *testing.T) {
	app := fx.New(
		fx.NopLogger,
		httpnegotiation.ProvideCodec(func() claimingCodec { return claimingCodec{"application/json"} }),
		fx.Invoke(func(p codecsParams) error {
			_, err := httpnegotiation.NewNegotiator(p.Codecs...)

			return err
		}),
	)

	require.ErrorIs(t, app.Err(), httpnegotiation.ErrDuplicateMediaType)
	assert.Contains(t, app.Err().Error(), `"application/json"`)
}
