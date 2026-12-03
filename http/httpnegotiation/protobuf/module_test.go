package protobuf_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/sikhlana/pkg/http/httpnegotiation"
	"github.com/sikhlana/pkg/http/httpnegotiation/protobuf"
)

func TestModule(t *testing.T) {
	var got []httpnegotiation.Codec

	app := fxtest.New(t,
		protobuf.Module,
		fx.Invoke(func(p struct {
			fx.In

			Codecs []httpnegotiation.Codec `group:"httpnegotiation:codec"`
		},
		) {
			got = p.Codecs
		}),
	)

	app.RequireStart().RequireStop()

	assert.Equal(t, []httpnegotiation.Codec{protobuf.Codec{}}, got)
}
