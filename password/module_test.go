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

	app := fxtest.New(t, password.Module, fx.Supply(small), fx.Populate(&h))

	app.RequireStart()
	defer app.RequireStop()

	s := hash(t, h, "correct horse")
	assert.Regexp(t, `^\$argon2id\$v=19\$m=64,t=1,p=1\$`, s)

	res, err := h.Verify(t.Context(), "correct horse", s)
	require.NoError(t, err)
	assert.True(t, res.Match)
}
