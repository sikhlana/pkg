package protobuf_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/sikhlana/pkg/http/httpvalidation"
	"github.com/sikhlana/pkg/http/httpvalidation/protobuf"
)

func TestModule(t *testing.T) {
	var got []httpvalidation.Validator

	app := fxtest.New(t,
		protobuf.Module,
		fx.Invoke(func(p struct {
			fx.In

			Validators []httpvalidation.Validator `group:"httpvalidation:validator"`
		},
		) {
			got = p.Validators
		}),
	)

	app.RequireStart().RequireStop()

	require.Len(t, got, 1)
	assert.IsType(t, &protobuf.Validator{}, got[0])
}
