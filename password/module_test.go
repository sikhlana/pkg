package password_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/password"
)

func TestModuleProvidesHasher(t *testing.T) {
	t.Parallel()

	var h *password.Hasher

	app := fxtest.New(t, password.Module, fx.Supply(small), password.WithSettings(fast), fx.Populate(&h))

	app.RequireStart()
	defer app.RequireStop()

	s := hash(t, h, "correct horse")
	assert.Regexp(t, `^\$argon2id\$v=19\$m=64,t=1,p=1\$`, s)

	res, err := h.Verify(t.Context(), "correct horse", s)
	require.NoError(t, err)
	assert.True(t, res.Match)
}

func TestModuleWithoutSettingsUsesDefaults(t *testing.T) {
	t.Parallel()

	var h *password.Hasher

	app := fxtest.New(t, password.Module, fx.Supply(small), fx.Populate(&h))

	app.RequireStart()
	defer app.RequireStop()

	assert.Regexp(t, `^\$argon2id\$v=19\$m=64,t=3,p=4\$`, hash(t, h, "correct horse"))
}

func TestModuleTakesSettingsFromAConstructor(t *testing.T) {
	t.Parallel()

	var h *password.Hasher

	app := fxtest.New(
		t,
		password.Module,
		fx.Supply(small),
		fx.Provide(
			password.AsSettings(func() password.Settings { return password.Settings{Iterations: 2, Parallelism: 1} }),
		),
		fx.Populate(&h),
	)

	app.RequireStart()
	defer app.RequireStop()

	assert.Regexp(t, `^\$argon2id\$v=19\$m=64,t=2,p=1\$`, hash(t, h, "correct horse"))
}

func TestModuleRefusesInvalidSettings(t *testing.T) {
	t.Parallel()

	app := fx.New(
		password.Module,
		fx.Supply(small),
		password.WithSettings(password.Settings{Parallelism: 300}),
		fx.Invoke(func(*password.Hasher) {}),
		fx.NopLogger,
	)

	require.Error(t, app.Err())
	assert.Contains(t, app.Err().Error(), "Settings.Parallelism")
}
