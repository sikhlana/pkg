package dialer_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/dialer"
)

var _ dialer.Backend = (*wire)(nil)

func TestBackendOfTheAppsOwn(t *testing.T) {
	t.Parallel()

	type sections struct {
		Wireguard wireSection `mapstructure:"wireguard" validate:"-"`
	}

	j, got := &journal{}, make([]*dialer.Dialer, 2)

	startApp(t, dialer.Module, provideWire("wireguard", j), dialer.ProvideNative(),
		provideFile[sections](t, `
dialers:
  home:
    backend: wireguard
    wireguard: {server: "`+listen(t, "home")+`"}
`),
		useDialers(got, "home", "home"))

	assert.Equal(t, "home", greetingThrough(t, got[0], "nas.home:445", 4))
	assert.Equal(t, "home", greetingThrough(t, got[1], "nas.home:445", 4))
	assert.Equal(t, []string{"build home", "open home", "dial home nas.home:445", "dial home nas.home:445"}, j.all(),
		"it's built once, from the entry's name, for everything that uses it")
}

func TestBackendRegisteredTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(dialer.Module, provideWire("ssh", &journal{}), provideWire("ssh", &journal{}))

	require.ErrorIs(t, err, dialer.ErrDuplicateBackend)
	assert.ErrorContains(t, err, `duplicate backend name: "ssh"`)
}

func TestBackendWithAnInvalidNameFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(dialer.Module, provideWire("SSH", &journal{}))

	require.ErrorIs(t, err, dialer.ErrInvalidName)
	assert.ErrorContains(t, err, `invalid name: dialer: "SSH"`)
}

func TestBackendConstructorOfAnotherShapeFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(dialer.Module, dialer.ProvideBackend("wire", func() dialer.Backend { return &wire{} }))

	require.ErrorIs(t, err, dialer.ErrInvalidBuild)
	assert.ErrorContains(t, err, `dialer: backend "wire": constructor is func() dialer.Backend, not a func returning `+
		"a factory")
}

func TestBackendConstructorTakesItsAnnotatedInputs(t *testing.T) {
	t.Parallel()

	var d *dialer.Dialer

	j := &journal{}

	startApp(t, dialer.Module,
		fx.Supply(fx.Annotate(j, fx.ResultTags(`name:"journal"`))),
		dialer.ProvideBackend("wire", func(j *journal) func(string, noSections) *wire {
			return func(name string, _ noSections) *wire { return &wire{name: name, journal: j} }
		}, fx.ParamTags(`name:"journal"`)),
		provideNames("private"),
		useDialer(&d, "private"))

	assert.Equal(t, []string{"open private"}, j.all())
}
