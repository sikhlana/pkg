package fxwiring_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// spec is an instance's spec.
type spec struct{ value string }

// thing is an instance, recording what its build was given.
type thing struct {
	name  string
	spec  spec
	extra string
	dep   *dep
}

// named is the interface instances are provided as through As.
type named interface{ Name() string }

func (t *thing) Name() string { return t.name }

func (t *thing) String() string { return "thing " + t.name }

// thingParams is a build's own dependencies.
type thingParams struct {
	fx.In

	Dep *dep
}

func buildPlain(name string, s spec) *thing {
	return &thing{name: name, spec: s}
}

func buildFull(name string, s spec, extra string, p thingParams) (*thing, error) {
	return &thing{name: name, spec: s, extra: extra, dep: p.Dep}, nil
}

func specOf(value string) func() spec {
	return func() spec { return spec{value: value} }
}

func thingTag(name string) string {
	return wiring.NameTag("thing", name)
}

func TestInstancesAreBuiltFromTheirOwnSpecs(t *testing.T) {
	t.Parallel()

	var a, b *thing

	app := fxtest.New(t,
		wiring.Instance("a", specOf("spec-a"), buildPlain, fxwiring.ResultTags(thingTag("a"))),
		wiring.Instance("b", specOf("spec-b"), buildPlain, fxwiring.ResultTags(thingTag("b"))),
		fx.Invoke(fx.Annotate(func(ta, tb *thing) { a, b = ta, tb }, fx.ParamTags(thingTag("a"), thingTag("b")))),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, &thing{name: "a", spec: spec{value: "spec-a"}}, a)
	assert.Equal(t, &thing{name: "b", spec: spec{value: "spec-b"}}, b)
}

func TestInstanceTakesTaggedInputsBesideItsParams(t *testing.T) {
	t.Parallel()

	d := &dep{id: "shared"}
	extraTag := wiring.NameTag("extra", "a")

	var got *thing

	app := fxtest.New(t,
		fx.Supply(d, fx.Annotate("extra-a", fx.ResultTags(extraTag))),
		wiring.Instance("a", specOf("spec-a"), buildFull,
			fxwiring.ParamTags(extraTag),
			fxwiring.ResultTags(thingTag("a"))),
		fx.Invoke(fx.Annotate(func(ta *thing) { got = ta }, fx.ParamTags(thingTag("a")))),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, &thing{name: "a", spec: spec{value: "spec-a"}, extra: "extra-a", dep: d}, got)
}

func TestInstanceSpecTakesItsAnnotatedInputs(t *testing.T) {
	t.Parallel()

	sourceTag := wiring.NameTag("source", "a")

	var got *thing

	app := fxtest.New(t,
		fx.Supply(fx.Annotate("from-graph", fx.ResultTags(sourceTag))),
		wiring.Instance("a", func(v string) spec { return spec{value: v} }, buildPlain,
			fxwiring.SpecAnnotations(fx.ParamTags(sourceTag)),
			fxwiring.ResultTags(thingTag("a"))),
		fx.Invoke(fx.Annotate(func(ta *thing) { got = ta }, fx.ParamTags(thingTag("a")))),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, spec{value: "from-graph"}, got.spec)
}

func TestInstanceWithoutResultOptionsIsProvidedUntagged(t *testing.T) {
	t.Parallel()

	var got *thing

	app := fxtest.New(t,
		wiring.Instance("a", specOf("spec-a"), buildPlain),
		fx.Invoke(func(ta *thing) { got = ta }),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, "a", got.name)
}

func TestInstanceProvidedAsAnInterface(t *testing.T) {
	t.Parallel()

	var got named

	app := fxtest.New(t,
		wiring.Instance("a", specOf("spec-a"), buildPlain, fxwiring.As(new(named))),
		fx.Invoke(func(n named) { got = n }),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, "a", got.Name())
}

func TestInstanceSpecStaysPrivate(t *testing.T) {
	t.Parallel()

	app := failing(
		wiring.Instance("a", specOf("spec-a"), buildPlain, fxwiring.ResultTags(thingTag("a"))),
		fx.Invoke(fx.Annotate(func(spec) {}, fx.ParamTags(fxwiring.SpecTag(wiring, "a")))),
	)

	require.Error(t, app.Err())
	assert.ErrorContains(t, app.Err(), "missing type: fxwiring_test.spec[name=\"test:spec::provided:a\"]")
}

func TestInstanceBuildErrorFailsStartup(t *testing.T) {
	t.Parallel()

	errBuild := errors.New("build failed")

	app := failing(
		wiring.Instance("a", specOf("spec-a"), func(string, spec) (*thing, error) { return nil, errBuild }),
		fx.Invoke(func(*thing) {}),
	)

	require.ErrorIs(t, app.Err(), errBuild)
}

func TestRepeatedInstanceNameFailsStartup(t *testing.T) {
	t.Parallel()

	cases := map[string]struct{ first, second []fxwiring.InstanceOption }{
		"name tagged": {
			first:  []fxwiring.InstanceOption{fxwiring.ResultTags(thingTag("cache"))},
			second: []fxwiring.InstanceOption{fxwiring.ResultTags(thingTag("cache"))},
		},
		"as interface": {
			first:  []fxwiring.InstanceOption{fxwiring.As(new(named))},
			second: []fxwiring.InstanceOption{fxwiring.As(new(named))},
		},
		"grouped": {
			first:  []fxwiring.InstanceOption{fxwiring.ResultTags(`group:"test:things"`)},
			second: []fxwiring.InstanceOption{fxwiring.ResultTags(`group:"test:things"`)},
		},
		"two kinds": {
			first: []fxwiring.InstanceOption{fxwiring.ResultTags(thingTag("cache"))},
			second: []fxwiring.InstanceOption{
				fxwiring.Kind("queue"),
				fxwiring.ResultTags(wiring.NameTag("queue", "cache")),
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := failing(
				wiring.Instance("cache", specOf("one"), buildPlain, tc.first...),
				wiring.Instance("cache", specOf("two"), buildPlain, tc.second...),
			)

			require.Error(t, app.Err())
			assert.ErrorContains(t, app.Err(), `name="test:instance::wired:cache"`)
		})
	}
}

func TestSameInstanceNameInTwoModules(t *testing.T) {
	t.Parallel()

	other := fxwiring.For("other")

	app := fxtest.New(t,
		wiring.Instance("cache", specOf("one"), buildPlain, fxwiring.ResultTags(thingTag("cache"))),
		other.Instance("cache", specOf("two"), buildPlain, fxwiring.ResultTags(other.NameTag("thing", "cache"))),
	)
	app.RequireStart()
	app.RequireStop()
}

func TestInvalidInstanceNamesFailStartup(t *testing.T) {
	t.Parallel()

	var built bool

	app := failing(
		wiring.Instance("grpc server", specOf("one"), buildPlain),
		wiring.Instance("Orders", specOf("two"), buildPlain),
		wiring.Instance("api.v1", specOf("three"), buildPlain),
		fx.Invoke(func() { built = true }),
	)

	require.ErrorIs(t, app.Err(), fxwiring.ErrInvalidName)
	require.ErrorContains(t, app.Err(), `invalid name: test: "grpc server"`)
	require.ErrorContains(t, app.Err(), `invalid name: test: "Orders"`)
	require.ErrorContains(t, app.Err(), `invalid name: test: "api.v1"`)
	assert.False(t, built)
}

func TestValidInstanceNameIsWired(t *testing.T) {
	t.Parallel()

	var got *thing

	app := fxtest.New(t,
		wiring.Instance("orders-v1_2", specOf("one"), buildPlain),
		fx.Invoke(func(ta *thing) { got = ta }),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, "orders-v1_2", got.name)
}

func TestInstanceBuildOfTheWrongShapeFailsStartup(t *testing.T) {
	t.Parallel()

	builds := map[string]any{
		"nil":                nil,
		"not a func":         42,
		"no name first":      func(spec) *thing { return nil },
		"no spec":            func(string) *thing { return nil },
		"params as the spec": func(string, thingParams) *thing { return nil },
		"params not last":    func(string, thingParams, spec) *thing { return nil },
		"untagged extra":     func(string, spec, string) *thing { return nil },
		"no result":          func(string, spec) {},
		"only an error":      func(string, spec) error { return nil },
		"error first":        func(string, spec) (error, *thing) { return nil, nil }, //nolint:staticcheck // the wrong shape under test
		"two values":         func(string, spec) (*thing, *thing) { return nil, nil },
	}

	for name, build := range builds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := failing(wiring.Instance("a", specOf("spec-a"), build))

			require.ErrorIs(t, app.Err(), fxwiring.ErrInvalidBuild)
			assert.ErrorContains(t, app.Err(), `invalid build: test: instance "a": build is `)
		})
	}
}

func TestInstanceVariadicBuildFailsStartup(t *testing.T) {
	t.Parallel()

	extraTag := wiring.NameTag("extra", "a")

	app := failing(
		fx.Supply(fx.Annotate([]string{"x"}, fx.ResultTags(extraTag))),
		wiring.Instance(
			"a",
			specOf("spec-a"),
			func(name string, s spec, _ ...string) *thing { return buildPlain(name, s) },
			fxwiring.ParamTags(extraTag),
		),
		fx.Invoke(func(*thing) {}),
	)

	require.ErrorIs(t, app.Err(), fxwiring.ErrInvalidBuild)
	assert.ErrorContains(t, app.Err(), `invalid build: test: instance "a": build is func(string, fxwiring_test.spec, `+
		`...string) *fxwiring_test.thing`)
}

func TestInstanceSpecOfTheWrongShapeFailsStartup(t *testing.T) {
	t.Parallel()

	specs := map[string]struct {
		spec any
		got  string
	}{
		"nil":        {nil, "<nil>"},
		"not a func": {spec{value: "a"}, "fxwiring_test.spec"},
		"a pointer":  {func() *spec { return &spec{} }, "func() *fxwiring_test.spec"},
		"another":    {func() string { return "" }, "func() string"},
		"no result":  {func() {}, "func()"},
		"only error": {func() error { return nil }, "func() error"},
		"two values": {
			func() (spec, spec) { return spec{}, spec{} },
			"func() (fxwiring_test.spec, fxwiring_test.spec)",
		},
		"error first": {
			func() (error, spec) { return nil, spec{} }, //nolint:staticcheck // the wrong shape under test
			"func() (error, fxwiring_test.spec)",
		},
	}

	for name, tc := range specs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := failing(wiring.Instance("a", tc.spec, buildPlain), fx.Invoke(func(*thing) {}))

			require.ErrorIs(t, app.Err(), fxwiring.ErrInvalidBuild)
			assert.EqualError(t, app.Err(), `invalid build: test: instance "a": spec is `+tc.got+
				`, not a constructor returning fxwiring_test.spec, optionally followed by an error`)
		})
	}
}

func TestInstanceSpecMayReturnAnError(t *testing.T) {
	t.Parallel()

	errSpec := errors.New("reading spec")

	app := failing(
		wiring.Instance("a", func() (spec, error) { return spec{}, errSpec }, buildPlain),
		fx.Invoke(func(*thing) {}),
	)

	require.ErrorIs(t, app.Err(), errSpec)
	assert.NotErrorIs(t, app.Err(), fxwiring.ErrInvalidBuild)
}

func TestInstanceExtrasMustMatchParamTags(t *testing.T) {
	t.Parallel()

	app := failing(wiring.Instance("a", specOf("spec-a"), buildPlain, fxwiring.ParamTags(`name:"x"`)))

	require.ErrorIs(t, app.Err(), fxwiring.ErrInvalidBuild)
	assert.EqualError(t, app.Err(), `invalid build: test: instance "a": build is func(string, fxwiring_test.spec) `+
		`*fxwiring_test.thing, not a func taking the name, the spec, one input per ParamTags tag (1) and optionally `+
		`an fx.In struct, and returning one value, optionally followed by an error`)
}

func TestInstanceOptionsGivenTwiceBothApply(t *testing.T) {
	t.Parallel()

	sourceTag := wiring.NameTag("source", "a")
	extraTag := wiring.NameTag("extra", "a")

	var (
		got     *thing
		started bool
	)

	app := fxtest.New(
		t,
		fx.Supply(
			&dep{},
			fx.Annotate("from-graph", fx.ResultTags(sourceTag)),
			fx.Annotate("extra-a", fx.ResultTags(extraTag)),
		),
		wiring.Instance("a", func(v string) spec { return spec{value: v} },
			func(name string, s spec, first, second string, p thingParams) *thing {
				return &thing{name: name, spec: s, extra: first + "+" + second, dep: p.Dep}
			},
			fxwiring.SpecAnnotations(fx.ParamTags(sourceTag)),
			fxwiring.SpecAnnotations(fx.OnStart(func() { started = true })),
			fxwiring.ParamTags(extraTag),
			fxwiring.ParamTags(sourceTag),
			fxwiring.As(new(named)),
			fxwiring.As(new(fmt.Stringer))),
		fx.Invoke(func(n named, _ fmt.Stringer) { got = n.(*thing) }),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Equal(t, spec{value: "from-graph"}, got.spec)
	assert.Equal(t, "extra-a+from-graph", got.extra)
	assert.True(t, started)
}

func TestSpecAnnotationRepeatingTheResultTagFailsStartup(t *testing.T) {
	t.Parallel()

	app := failing(
		wiring.Instance("a", specOf("spec-a"), buildPlain,
			fxwiring.SpecAnnotations(fx.ResultTags(`name:"mine"`))),
		fx.Invoke(func(*thing) {}),
	)

	require.Error(t, app.Err())
	assert.ErrorContains(t, app.Err(), "cannot apply more than one line of ResultTags")
}

func TestInstancePanicsOnAnInvalidKind(t *testing.T) {
	t.Parallel()

	assert.PanicsWithValue(t, `fxwiring: Instance: invalid kind "Queue"`, func() {
		wiring.Instance("a", specOf("spec-a"), buildPlain, fxwiring.Kind("Queue"))
	})
}
