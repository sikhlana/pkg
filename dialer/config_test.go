package dialer_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/dialer"
)

func TestTwoDialersOverOneBackend(t *testing.T) {
	t.Parallel()

	got := make([]*dialer.Dialer, 2)

	startApp(t, dialer.Module, provideWire("wire", &journal{}),
		provideFile[wireSections](t, `
dialers:
  private:
    backend: wire
    wire: {server: "`+listen(t, "private")+`"}
  partner:
    backend: wire
    wire: {server: "`+listen(t, "partner")+`"}
`),
		useDialers(got, "private", "partner"))

	assert.Equal(t, "private", greetingThrough(t, got[0], "db.internal:5432", 7))
	assert.Equal(t, "partner", greetingThrough(t, got[1], "db.internal:5432", 7))
}

func TestEntryEmptyInTheFileIsFilledFromTheEnvironment(t *testing.T) {
	t.Setenv("APP_DIALERS_PRIVATE_BACKEND", "wire")
	t.Setenv("APP_DIALERS_PRIVATE_WIRE_SERVER", listen(t, "private"))

	var d *dialer.Dialer

	startApp(t, dialer.Module, provideWire("wire", &journal{}), dialer.ProvideNative(),
		provideFile[wireSections](t, "dialers:\n  private:\n"),
		useDialer(&d, "private"))

	assert.Equal(t, "private", greetingThrough(t, d, "db.internal:5432", 7))
}

func TestInvalidNamesFailStartup(t *testing.T) {
	t.Parallel()

	err := appErr(dialer.Module, dialer.ProvideNative(), provideNames("Private", "ok", "a.b", ""))

	require.ErrorIs(t, err, dialer.ErrInvalidName)
	require.ErrorContains(t, err, `invalid name: dialer: ""`)
	require.ErrorContains(t, err, `invalid name: dialer: "Private"`)
	require.ErrorContains(t, err, `invalid name: dialer: "a.b"`)
	assert.NotContains(t, err.Error(), `"ok"`)
}

func TestOnlyBackendListedNeedsNoChoice(t *testing.T) {
	t.Parallel()

	var d *dialer.Dialer

	startApp(t, dialer.Module, provideWire("wire", &journal{}),
		provideConfig(dialer.Config[wireSections]{
			"private": {Backends: wireSections{Wire: wireSection{Server: listen(t, "private")}}},
		}),
		useDialer(&d, "private"))

	assert.Equal(t, "private", greetingThrough(t, d, "db.internal:5432", 7))
}

func TestChoiceThatResolvesToNoBackendFailsStartup(t *testing.T) {
	t.Parallel()

	wire, native := provideWire("wire", &journal{}), dialer.ProvideNative()

	cases := map[string]struct {
		backends fx.Option
		backend  string
		err      error
		message  string
	}{
		"several and no backend": {
			fx.Options(wire, native), "", dialer.ErrChoiceRequired,
			"dialers.private.backend is unset, and more than one backend is declared; declared: native, wire",
		},
		"native, not listed": {
			wire, "native", dialer.ErrUndeclared,
			`dialers.private.backend "native" names no declared backend; declared: wire`,
		},
		"a mistyped backend": {
			fx.Options(wire, native), "wier", dialer.ErrUndeclared,
			`dialers.private.backend "wier" names no declared backend; declared: native, wire`,
		},
		"none listed": {
			fx.Options(), "native", dialer.ErrNothingDeclared,
			"no backend is declared for dialers.private.backend",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Nothing asks for the dialer, or even for the Dialers.
			err := appErr(dialer.Module, tc.backends,
				provideConfig(dialer.Config[noSections]{"private": {Backend: tc.backend}}))

			require.ErrorIs(t, err, tc.err)
			assert.ErrorContains(t, err, tc.message)
		})
	}
}

func TestEveryEntrysUnresolvedBackendIsReported(t *testing.T) {
	t.Parallel()

	err := appErr(dialer.Module, dialer.ProvideNative(),
		provideConfig(dialer.Config[noSections]{"b": {Backend: "x"}, "a": {Backend: "y"}, "c": {}}))

	assert.ErrorContains(t, err, `dialers.a.backend "y" names no declared backend; declared: native`+"\n"+
		`undeclared name: dialer: dialers.b.backend "x" names no declared backend; declared: native`)
}

func TestNoEntriesAndNoBackendsStarts(t *testing.T) {
	t.Parallel()

	startApp(t, dialer.Module)
	startApp(t, dialer.Module, provideNames())
}

func TestEnvironmentsDifferByBackendAlone(t *testing.T) {
	t.Parallel()

	far, direct := listen(t, "far side"), listen(t, "directly")

	for backend, want := range map[string]string{"wire": "far side", "native": "directly"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()

			var d *dialer.Dialer

			startApp(t, dialer.Module, provideWire("wire", &journal{}), dialer.ProvideNative(),
				provideFile[wireSections](t, `
dialers:
  private:
    backend: `+backend+`
    wire: {server: "`+far+`"}
`),
				useDialer(&d, "private"))

			assert.Equal(t, want, greetingThrough(t, d, direct, 8))
		})
	}
}

func TestIncompleteSectionInUseFailsUnderItsKey(t *testing.T) {
	t.Parallel()

	var d *dialer.Dialer

	err := appErr(dialer.Module, provideWire("wire", &journal{}),
		provideFile[wireSections](t, "dialers:\n  private:\n    backend: wire\n"),
		useDialer(&d, "private"))

	require.ErrorContains(t, err, "dialers.private.wire.server: fails required")

	rule, ok := errors.AsType[*configvalidator.RuleError](err)
	require.True(t, ok, "the backend's own error still matches")
	assert.Equal(t, "required", rule.Tag)
}

func TestFactorysOtherErrorsFailUnderTheSectionsKey(t *testing.T) {
	t.Parallel()

	errFactory := errors.New("no such server")

	var d *dialer.Dialer

	err := appErr(dialer.Module,
		dialer.ProvideBackend("wire", func() func(string, noSections) (dialer.Backend, error) {
			return func(string, noSections) (dialer.Backend, error) { return nil, errFactory }
		}),
		provideNames("private"),
		useDialer(&d, "private"))

	require.ErrorIs(t, err, errFactory)
	assert.ErrorContains(t, err, "dialers.private.wire: no such server")
}

func TestIncompleteSectionNobodyUsesStarts(t *testing.T) {
	t.Parallel()

	j := &journal{}

	startApp(t, dialer.Module, provideWire("wire", j),
		provideFile[wireSections](t, "dialers:\n  private:\n    backend: wire\n"))

	assert.Empty(t, j.all(), "nothing is built, opened or closed for it")
}

func TestSectionForNoRegisteredBackendFailsStartup(t *testing.T) {
	t.Parallel()

	err := appErr(dialer.Module, dialer.ProvideNative(), provideConfig(dialer.Config[wireSections]{}))

	require.ErrorIs(t, err, dialer.ErrUndeclared)
	assert.ErrorContains(t, err,
		"dialer: backend section wire, field Wire, names no registered backend; registered: native")
}

func TestSectionOfAnotherTypeFailsStartup(t *testing.T) {
	t.Parallel()

	type wrong struct {
		Wire noSections `mapstructure:"wire" validate:"-"`
	}

	err := appErr(dialer.Module, provideWire("wire", &journal{}), provideConfig(dialer.Config[wrong]{}))

	require.ErrorIs(t, err, dialer.ErrInvalidBuild)
	assert.ErrorContains(t, err, "dialer: backend section wire, field Wire, is dialer_test.noSections, but backend "+
		"wire takes dialer_test.wireSection")
}

func TestBackendWithNoSectionGetsAZeroOne(t *testing.T) {
	t.Parallel()

	var section *wireSection

	var d *dialer.Dialer

	startApp(t, dialer.Module,
		dialer.ProvideBackend("wire", func() func(string, wireSection) dialer.Backend {
			return func(name string, s wireSection) dialer.Backend {
				section = &s

				return &wire{name: name, journal: &journal{}}
			}
		}),
		provideNames("private"),
		useDialer(&d, "private"))

	assert.Equal(t, &wireSection{}, section)
}

func TestConfigConstructorOfAnotherShapeFailsStartup(t *testing.T) {
	t.Parallel()

	for name, constructor := range map[string]any{
		"nil":                           nil,
		"not a func":                    dialer.Config[noSections]{},
		"a map, not a Config":           func() map[string]dialer.EntryConfig[noSections] { return nil },
		"a pointer to a Config":         func() *dialer.Config[noSections] { return nil },
		"a Config and another":          func() (dialer.Config[noSections], int) { return nil, 0 },
		"sections that aren't a struct": func() dialer.Config[int] { return nil },
	} {
		err := appErr(dialer.Module, dialer.ProvideNative(), dialer.ProvideConfig(constructor))

		require.ErrorIs(t, err, dialer.ErrInvalidBuild, name)
		require.ErrorContains(t, err, "dialer: config constructor", name)

		if ct := reflect.TypeOf(constructor); ct != nil && ct.Kind() == reflect.Func {
			assert.ErrorContains(t, err, ct.Out(0).String(), name)
		}
	}
}

func TestConfigConstructorTakesItsAnnotatedInputs(t *testing.T) {
	t.Parallel()

	var d *dialer.Dialer

	startApp(t, dialer.Module, dialer.ProvideNative(),
		fx.Supply(fx.Annotate("private", fx.ResultTags(`name:"entry"`))),
		dialer.ProvideConfig(func(name string) (dialer.Config[noSections], error) {
			return dialer.Config[noSections]{name: {}}, nil
		}, fx.ParamTags(`name:"entry"`)),
		useDialer(&d, "private"))

	assert.NotNil(t, d)
}

func TestConfigGivenTwiceFailsStartup(t *testing.T) {
	t.Parallel()

	require.Error(t, appErr(dialer.Module, dialer.ProvideNative(), provideNames("a"), provideNames("b")))
}

func TestConfigWhoseInputIsMissingFailsStartup(t *testing.T) {
	t.Parallel()

	type appConfig struct{ Dialers dialer.Config[noSections] }

	// The Config is optional to Module, and fx takes an optional input whose constructor can't be called for one that
	// was never given, which would leave the app with no dialers and no word of it.
	err := appErr(dialer.Module, dialer.ProvideNative(),
		dialer.ProvideConfig(func(c appConfig) dialer.Config[noSections] { return c.Dialers }))

	require.Error(t, err)
	assert.ErrorContains(t, err, "missing type: dialer_test.appConfig")
}
