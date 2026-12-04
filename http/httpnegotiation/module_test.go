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

// negotiatorFrom runs an app of opts and returns the Negotiator built from its codec group.
func negotiatorFrom(t *testing.T, opts ...fx.Option) *httpnegotiation.Negotiator {
	t.Helper()

	var n *httpnegotiation.Negotiator

	app := fxtest.New(t, append(opts, fx.Invoke(func(p codecsParams) error {
		var err error

		n, err = httpnegotiation.NewNegotiator(p.Codecs...)

		return err
	}))...)

	app.RequireStart().RequireStop()
	require.NotNil(t, n)

	return n
}

func TestModule(t *testing.T) {
	n := negotiatorFrom(t, httpnegotiation.Module)

	assert.Equal(t, []httpnegotiation.Codec{httpnegotiation.JSON{}, httpnegotiation.Text{}}, n.Codecs())
}

func TestModuleNotListed(t *testing.T) {
	assert.Empty(t, negotiatorFrom(t).Codecs())
}

func TestProvideCodec(t *testing.T) {
	n := negotiatorFrom(t,
		httpnegotiation.ProvideCodec(func() testCodec { return testCodec{} }),
		httpnegotiation.ProvideCodec(func() httpnegotiation.Codec { return nil }),
		httpnegotiation.ProvideCodec(func() *testCodecPtr { return nil }),
		httpnegotiation.ProvideCodec(func() httpnegotiation.Codec {
			return httpnegotiation.Ordered(1, (*testCodecPtr)(nil))
		}),
	)

	assert.Equal(t, []httpnegotiation.Codec{testCodec{}}, n.Codecs())
}

func TestProvideCodecDuplicate(t *testing.T) {
	app := fx.New(
		fx.NopLogger,
		httpnegotiation.Module,
		httpnegotiation.ProvideCodec(func() httpnegotiation.Codec {
			return httpnegotiation.Ordered(100, claimingCodec{claims: []string{"application/json"}})
		}),
		fx.Invoke(func(p codecsParams) error {
			_, err := httpnegotiation.NewNegotiator(p.Codecs...)

			return err
		}),
	)

	require.ErrorIs(t, app.Err(), httpnegotiation.ErrDuplicateMediaType)
	assert.Contains(t, app.Err().Error(), `"application/json"`)
}
