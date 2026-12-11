package crypt_test

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/crypt"
)

func TestModuleProvidesKeyring(t *testing.T) {
	var k *crypt.Keyring

	app := fxtest.New(t,
		crypt.Module,
		fx.Supply(crypt.Config{Keys: literals(key("a"))}, slog.New(slog.DiscardHandler)),
		fx.Populate(&k),
	)

	app.RequireStart()
	defer app.RequireStop()

	require.NotNil(t, k)
	assert.True(t, readable(t, newKeyring(t, key("a")), encrypt(t, k, "secret")))
	assert.True(t, trusted(t, newKeyring(t, key("a")), sign(t, k, "payload")))
}

func TestModuleShortKeyFailsStartup(t *testing.T) {
	var k *crypt.Keyring

	app := fx.New(
		fx.NopLogger,
		crypt.Module,
		fx.Supply(crypt.Config{Keys: literals("sixteen-byte-key")}, slog.New(slog.DiscardHandler)),
		fx.Populate(&k),
	)

	require.ErrorIs(t, app.Err(), crypt.ErrShortKey)
}
