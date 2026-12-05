package httppagination_test

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httppagination"
)

func TestModuleProvidesSigner(t *testing.T) {
	var s *httppagination.Signer

	app := fxtest.New(t,
		httppagination.Module,
		fx.Supply(httppagination.Config{Keys: literals(key("a"))}, slog.New(slog.DiscardHandler)),
		fx.Populate(&s),
	)

	app.RequireStart()
	defer app.RequireStop()

	require.NotNil(t, s)
	assert.True(t, accepts(t, newSigner(t, key("a")), encode(t, s, 1)))
}

func TestModuleShortKeyFailsStartup(t *testing.T) {
	var s *httppagination.Signer

	app := fx.New(
		fx.NopLogger,
		httppagination.Module,
		fx.Supply(httppagination.Config{Keys: literals("sixteen-byte-key")}, slog.New(slog.DiscardHandler)),
		fx.Populate(&s),
	)

	require.ErrorIs(t, app.Err(), httppagination.ErrShortKey)
}
